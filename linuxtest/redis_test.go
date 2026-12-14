package linuxtest

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/tmc/fuzztape"
	linux "github.com/tmc/go-linux/fuzztapelinux"
	"github.com/tmc/go-linux/fuzztapelinux/oci"
)

// The redis tests pull redis:7-alpine from Docker Hub; they run only
// with LINUXTEST_REDIS=1.
func redisFixture(t TB) *Fixture {
	if os.Getenv("LINUXTEST_REDIS") != "1" {
		if tt, ok := t.(*testing.T); ok {
			tt.Skip("set LINUXTEST_REDIS=1 to pull and run redis:7-alpine")
		}
	}
	redisOnce.Do(func() { redisFix, redisErr = newRedisFixture() })
	if redisErr != nil {
		t.Fatalf("%v", redisErr)
	}
	return redisFix
}

var (
	redisOnce sync.Once
	redisFix  *Fixture
	redisErr  error
)

// redisImage opens redis:7-alpine from go-linux's image cache, pulling
// it only if the cache has none: Docker Hub limits how often a client
// may ask for a manifest.
func redisImage(ctx context.Context) (*oci.Image, error) {
	const ref = "redis:7-alpine"
	img, err := oci.Open(ref, oci.Options{})
	if errors.Is(err, oci.ErrNotCached) {
		img, err = oci.Pull(ctx, ref, oci.Options{})
	}
	return img, err
}

// newRedisFixture starts redis detached, with its append-only file off
// and its directory in /tmp, and waits until it answers PING, which it
// does only once it has loaded its data.
//
// The fixture has no mount. Redis takes connections before it loads its
// dump file, and with its directory on a mount, a snapshot taken then
// could catch the load's open of dump.rdb in flight: the mount is gone
// on restore, the open fails ("can't open the RDB file dump.rdb for
// reading: Connection reset by peer" in redis's log), and redis exits.
// Each case mounts its own FS and points redis at it instead.
func newRedisFixture() (*Fixture, error) {
	ctx := context.Background()
	img, err := redisImage(ctx)
	if err != nil {
		return nil, err
	}
	var net linux.Network
	config := linux.Config{
		Image:   img,
		Network: linux.NetworkConfig{Join: &net, Name: "redis"},
	}
	return NewFixture(ctx, config, func(ctx context.Context, vm *linux.Machine) error {
		res, err := vm.Exec(ctx, "redis-server", "--daemonize", "yes", "--dir", "/tmp",
			"--appendonly", "no", "--appendfsync", "everysec", "--save", "",
			"--enable-protected-configs", "yes", "--logfile", "/tmp/redis.log")
		if err != nil {
			return err
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("redis-server: exit %d: %s", res.ExitCode, res.Stderr)
		}
		// PING answers PONG only once redis has loaded its data.
		for deadline := time.Now().Add(30 * time.Second); ; {
			res, err := vm.Exec(ctx, "redis-cli", "ping")
			if err != nil {
				return err
			}
			if res.Stdout == "PONG\n" {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("redis never ready: %q %q", res.Stdout, res.Stderr)
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}

type redisState struct {
	vm    *linux.Machine
	fs    *FS
	c     *redisConn
	model map[string]string
}

// startRedis restores redis on a fresh data FS, points it at the mount
// and turns its append-only file on.
func startRedis(t TB, fix *Fixture) *redisState {
	var net linux.Network
	s := &redisState{fs: NewFS(), model: map[string]string{}}
	s.vm = fix.Init(t, linux.Config{
		Mounts:  []linux.Mount{{Path: "/data", FS: s.fs}},
		Network: linux.NetworkConfig{Join: &net, Name: "redis"},
	})
	conn, err := net.Dial(context.Background(), "tcp", "redis:6379")
	if err != nil {
		t.Fatalf("dial redis: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	s.c = &redisConn{c: conn, r: bufio.NewReader(conn)}
	for _, cmd := range [][]string{{"CONFIG", "SET", "dir", "/data"}, {"CONFIG", "SET", "appendonly", "yes"}} {
		if r := s.c.do(t, cmd...); r != "+OK" {
			t.Fatalf("%q: %s", cmd, r)
		}
	}
	for deadline := time.Now().Add(30 * time.Second); ; {
		info := s.c.do(t, "INFO", "persistence")
		if infoField(info, "aof_enabled") == "1" && infoField(info, "aof_rewrite_in_progress") == "0" && infoField(info, "aof_rewrite_scheduled") == "0" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("append-only file never on: %s", info)
		}
		time.Sleep(2 * time.Millisecond)
	}
	return s
}

func redisMachine(fix *Fixture, faults bool) fuzztape.Machine[*redisState] {
	write := func(t *fuzztape.T, s *redisState, args ...string) string {
		r := s.c.do(t, args...)
		if strings.HasPrefix(r, "-") {
			t.Fatalf("redis refused %s: %s", args[0], r)
		}
		return r
	}
	ops := []fuzztape.Op[*redisState]{
		fuzztape.NewOp("set", putGen, func(t *fuzztape.T, s *redisState, p putArg) {
			write(t, s, "SET", p.key, strconv.Itoa(p.val))
			s.model[p.key] = strconv.Itoa(p.val)
		}),
		fuzztape.NewOp("incr", keyGen, func(t *fuzztape.T, s *redisState, k string) {
			s.model[k] = strings.TrimPrefix(write(t, s, "INCR", k), ":")
		}),
		fuzztape.NewOp("get", keyGen, func(t *fuzztape.T, s *redisState, k string) {
			want := s.model[k]
			if want == "" {
				want = "(nil)"
			}
			if got := s.c.do(t, "GET", k); got != want {
				t.Fatalf("GET %s = %q, want %q", k, got, want)
			}
		}),
	}
	if faults {
		// fault makes redis's writes to its append-only file fail.
		ops = append(ops,
			fuzztape.NewOp("fault", fuzztape.IntRange(0, 1), func(t *fuzztape.T, s *redisState, e int) {
				s.fs.Fail(OpWrite, "appendonlydir/", []error{syscall.EIO, syscall.ENOSPC}[e])
			}),
			fuzztape.NewOp("heal", fuzztape.Const(0), func(t *fuzztape.T, s *redisState, _ int) {
				s.fs.Fail(0, "", nil)
			}),
		)
	}
	return fuzztape.Machine[*redisState]{
		Name:   "FuzzRedis",
		Init:   func(t *fuzztape.T) *redisState { return startRedis(t, fix) },
		Ops:    ops,
		MaxOps: 16,
	}
}

// TestRedisAOFFaults checks that a fault on the append-only file
// reaches redis: with everysec, redis refuses writes with MISCONF until
// the disk recovers; with always, it exits.
func TestRedisAOFFaults(t *testing.T) {
	fix := redisFixture(t)
	for _, tt := range []struct {
		fsync string
		err   error
		want  string
	}{
		{"everysec", syscall.EIO, "-MISCONF Errors writing to the AOF file: I/O error"},
		{"everysec", syscall.ENOSPC, "-MISCONF Errors writing to the AOF file: No space left on device"},
		{"always", syscall.EIO, "exit"},
	} {
		t.Run(fmt.Sprintf("%s/%v", tt.fsync, tt.err), func(t *testing.T) {
			s := startRedis(t, fix)
			s.c.do(t, "CONFIG", "SET", "appendfsync", tt.fsync)
			s.fs.Fail(OpWrite, "appendonlydir/", tt.err)
			var replies []string
			for i := 0; i < 3; i++ {
				r, err := s.c.try("SET", "k", strconv.Itoa(i))
				if err != nil {
					r = "exit"
				}
				replies = append(replies, r)
			}
			if replies[2] != tt.want {
				t.Fatalf("SET replies %q, want the third %q", replies, tt.want)
			}
			if tt.want == "exit" {
				res, _ := s.vm.Exec(context.Background(), "sh", "-c", "pidof redis-server || echo gone")
				if strings.TrimSpace(res.Stdout) != "gone" {
					t.Fatalf("redis-server still runs: %s", res.Stdout)
				}
				return
			}
			s.fs.Fail(0, "", nil)
			for i := 0; ; i++ {
				if r := s.c.do(t, "SET", "k", "healed"); r == "+OK" {
					break
				}
				if i == 50 {
					t.Fatal("redis never accepted writes after the disk recovered")
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
}

func TestRedis(t *testing.T) {
	redisMachine(redisFixture(t), false).Run(t, iters(30))
}

func TestRedisFindsAOFFault(t *testing.T) {
	fix := redisFixture(t)
	// fault, set, set: the second write after the fault is refused.
	checkFinds(t, "TestRedisFaults", redisMachine(fix, true), ops(3))
}

func TestRedisFaults(t *testing.T) {
	if !isChild("TestRedisFaults") {
		t.Skip("run by TestRedisFindsAOFFault")
	}
	redisMachine(redisFixture(t), true).Run(t, 100)
}

// redisConn is a minimal RESP2 client.
type redisConn struct {
	c stdnet.Conn
	r *bufio.Reader
}

// do sends a command and returns its reply as text, an error reply as
// "-..."; it fails t if the connection fails.
func (c *redisConn) do(t TB, args ...string) string {
	r, err := c.try(args...)
	if err != nil {
		t.Fatalf("%q: %v", args, err)
	}
	return r
}

func (c *redisConn) try(args ...string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
	}
	c.c.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.WriteString(c.c, b.String()); err != nil {
		return "", err
	}
	return c.read()
}

func (c *redisConn) read() (string, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSuffix(line, "\r\n")
	if line == "" {
		return "", fmt.Errorf("empty reply")
	}
	switch line[0] {
	case '+', '-', ':':
		return line, nil
	case '$':
		n, _ := strconv.Atoi(line[1:])
		if n < 0 {
			return "(nil)", nil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(c.r, buf); err != nil {
			return "", err
		}
		return string(buf[:n]), nil
	case '*':
		n, _ := strconv.Atoi(line[1:])
		parts := make([]string, n)
		for i := range parts {
			if parts[i], err = c.read(); err != nil {
				return "", err
			}
		}
		return strings.Join(parts, " "), nil
	}
	return "", fmt.Errorf("bad reply %q", line)
}

func infoField(info, key string) string {
	for _, l := range strings.Split(info, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), key+":"); ok {
			return v
		}
	}
	return ""
}
