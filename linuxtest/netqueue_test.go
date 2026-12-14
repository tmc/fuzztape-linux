package linuxtest

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	stdnet "net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmc/fuzztape"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func TestNetQueueUnit(t *testing.T) {
	var q NetQueue
	var (
		deliveredMu sync.Mutex
		delivered   []string
	)
	fakeDial := func(ctx context.Context) (stdnet.Conn, error) {
		client, server := tcpPair(t)
		go func() {
			defer server.Close()
			b, _ := io.ReadAll(server)
			deliveredMu.Lock()
			delivered = append(delivered, string(b))
			deliveredMu.Unlock()
			_, _ = io.WriteString(server, "ack:"+string(b))
		}()
		return client, nil
	}

	send := func(msg string) {
		c, err := q.Intercept(context.Background(), linux.NetworkDial{
			From: "client", To: "server", Network: "tcp", Addr: "server:7000",
		}, fakeDial)
		if err != nil {
			t.Fatal(err)
		}
		if addr, ok := c.RemoteAddr().(*stdnet.TCPAddr); !ok || addr.Port != 7000 {
			t.Fatalf("RemoteAddr() = %v, want TCP port 7000", c.RemoteAddr())
		}
		if _, err := io.WriteString(c, msg); err != nil {
			t.Fatal(err)
		}
		if err := c.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(c)
		if err != nil || len(b) != 0 {
			t.Fatalf("client read = %q, %v; want empty EOF", b, err)
		}
		_ = c.Close()
	}

	send("M1")
	send("M2")
	send("M3")
	if got := q.Len(); got != 3 {
		t.Fatalf("Len() = %d, want 3", got)
	}

	// A caller editing its snapshot must not change a pending delivery.
	q.Messages()[0].Payload[0] = 'X'

	// Drop M3, then deliver M2 before M1.
	if err := q.Drop(2); err != nil {
		t.Fatal(err)
	}
	r2, err := q.Deliver(context.Background(), 1)
	if err != nil || string(r2) != "ack:M2" {
		t.Fatalf("Deliver(1) = %q, %v; want ack:M2", r2, err)
	}
	r1, err := q.Deliver(context.Background(), 0)
	if err != nil || string(r1) != "ack:M1" {
		t.Fatalf("Deliver(0) = %q, %v; want ack:M1", r1, err)
	}
	if q.Len() != 0 {
		t.Fatalf("Len() = %d, want 0", q.Len())
	}
	deliveredMu.Lock()
	got := strings.Join(delivered, ",")
	deliveredMu.Unlock()
	if got != "M2,M1" {
		t.Fatalf("delivered order = %q, want M2,M1", got)
	}
}

// serverScriptBuggy handles INIT and ADD messages over TCP. It assumes
// INIT always arrives before ADD: if ADD arrives first, INIT clobbers
// the state and loses the ADD delta.
const serverScriptBuggy = `#!/bin/sh
read op val
cur=0
[ -f /tmp/state ] && cur=$(cat /tmp/state)
case "$op" in
  INIT)
    echo "$val" > /tmp/state
    ;;
  ADD)
    echo $((cur + val)) > /tmp/state
    ;;
esac
echo ok
`

// serverScriptFixed tracks base (INIT) and delta (ADD) independently so
// delivery order does not affect the resulting state.
const serverScriptFixed = `#!/bin/sh
read op val
case "$op" in
  INIT)
    echo "$val" > /tmp/base
    ;;
  ADD)
    cur=0
    [ -f /tmp/delta ] && cur=$(cat /tmp/delta)
    echo $((cur + val)) > /tmp/delta
    ;;
esac
base=0
delta=0
[ -f /tmp/base ] && base=$(cat /tmp/base)
[ -f /tmp/delta ] && delta=$(cat /tmp/delta)
echo $((base + delta)) > /tmp/state
echo ok
`

var (
	netOrderFixturesMu sync.Mutex
	netOrderServerFix  = map[bool]*Fixture{}
	netOrderClientFix  *Fixture
)

func netOrderFixtures(t TB, buggy bool) (serverFix, clientFix *Fixture) {
	netOrderFixturesMu.Lock()
	defer netOrderFixturesMu.Unlock()

	if netOrderClientFix == nil {
		var net linux.Network
		f, err := NewFixture(context.Background(), linux.Config{
			Network: linux.NetworkConfig{Join: &net, Name: "client"},
		}, nil)
		if err != nil {
			t.Fatalf("client fixture: %v", err)
		}
		netOrderClientFix = f
	}
	if netOrderServerFix[buggy] == nil {
		script := serverScriptFixed
		if buggy {
			script = serverScriptBuggy
		}
		var net linux.Network
		f, err := NewFixture(context.Background(), linux.Config{
			Network: linux.NetworkConfig{Join: &net, Name: "server"},
		}, func(ctx context.Context, vm *linux.Machine) error {
			fsys, err := vm.FS(ctx)
			if err != nil {
				return err
			}
			if err := fsys.WriteFile("usr/bin/handle", []byte(script), 0o755); err != nil {
				_ = fsys.Close()
				return err
			}
			if err := fsys.Close(); err != nil {
				return err
			}
			cmd := vm.Command("sh", "-c", `nc -lk -p 7000 -e /usr/bin/handle >/dev/null 2>&1 </dev/null &
				for i in $(seq 1 100); do
					nc -z 127.0.0.1 7000 2>/dev/null && exit 0
					sleep 0.05
				done
				exit 1`)
			cmd.User = "root"
			return cmd.Run(ctx)
		})
		if err != nil {
			t.Fatalf("server fixture (buggy=%v): %v", buggy, err)
		}
		netOrderServerFix[buggy] = f
	}
	return netOrderServerFix[buggy], netOrderClientFix
}

type netOrderState struct {
	server        *linux.Machine
	client        *linux.Machine
	q             *NetQueue
	sentInit      bool
	sentAdd       bool
	deliveredInit bool
	deliveredAdd  bool
}

func netOrderMachine(name string, buggy bool) fuzztape.Machine[*netOrderState] {
	return fuzztape.Machine[*netOrderState]{
		Name:   name,
		MaxOps: 8,
		Init: func(t *fuzztape.T) *netOrderState {
			serverFix, clientFix := netOrderFixtures(t, buggy)
			var net linux.Network
			q := NewNetQueue(&net)
			server := serverFix.Init(t, linux.Config{
				Network: linux.NetworkConfig{Join: &net, Name: "server"},
			})
			client := clientFix.Init(t, linux.Config{
				Network: linux.NetworkConfig{Join: &net, Name: "client"},
			})
			return &netOrderState{server: server, client: client, q: q}
		},
		Ops: []fuzztape.Op[*netOrderState]{
			{
				Name: "send-init",
				When: func(s *netOrderState) bool { return !s.sentInit },
				Apply: func(t *fuzztape.T, s *netOrderState) {
					mustExec(t, s.client, "sh", "-c", "printf 'INIT 10\\n' | nc -w 5 server 7000")
					s.sentInit = true
				},
			},
			{
				// Client always sends ADD strictly after INIT, so the
				// only way ADD reaches server before INIT is network
				// reordering through NetQueue.
				Name: "send-add",
				When: func(s *netOrderState) bool { return s.sentInit && !s.sentAdd },
				Apply: func(t *fuzztape.T, s *netOrderState) {
					mustExec(t, s.client, "sh", "-c", "printf 'ADD 5\\n' | nc -w 5 server 7000")
					s.sentAdd = true
				},
			},
			{
				Name: "deliver",
				When: func(s *netOrderState) bool { return s.q.Len() > 0 },
				Apply: func(t *fuzztape.T, s *netOrderState) {
					msgs := s.q.Messages()
					idx := fuzztape.IntRange(0, len(msgs)-1)(t.Tape)
					payload := strings.TrimSpace(string(msgs[idx].Payload))
					t.RecordArgs(payload)
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					reply, err := s.q.Deliver(ctx, idx)
					if err != nil {
						t.Fatalf("deliver %q: %v", payload, err)
					}
					if got := strings.TrimSpace(string(reply)); got != "ok" {
						t.Fatalf("deliver %q: reply %q, want ok", payload, got)
					}
					switch {
					case strings.HasPrefix(payload, "INIT"):
						s.deliveredInit = true
					case strings.HasPrefix(payload, "ADD"):
						s.deliveredAdd = true
					}
				},
			},
		},
		Check: func(t *fuzztape.T, s *netOrderState) {
			if !s.deliveredInit || !s.deliveredAdd {
				return
			}
			got := strings.TrimSpace(mustExec(t, s.server, "cat", "/tmp/state"))
			if got != "15" {
				t.Fatalf("order-dependent state mismatch: /tmp/state = %q, want 15", got)
			}
		},
	}
}

// TestNetQueueTwoGuestReordering checks message ordering between two
// real go-linux guests on a shared linux.Network:
//   - 20/20 seeds detect the planted order-dependent bug
//   - 0/20 false positives on the fixed server
//   - 5/5 exact replay on the shrunk failing input
func TestNetQueueTwoGuestReordering(t *testing.T) {
	if testing.Short() {
		t.Skip("boots two machines")
	}

	// 1. 20/20 detection on the buggy server (run in a single child
	// process so the two-guest fixtures are booted once and all 20
	// seeds save their shrunk inputs in a temp dir).
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestNetQueueBuggy20Seeds$", "-test.v", "-test.count=1")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), childEnv+"=TestNetQueueBuggy20Seeds")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("buggy child unexpectedly passed; output:\n%s", out)
	}
	var savedSeeds [][]byte
	for seed := 1; seed <= 20; seed++ {
		target := fmt.Sprintf("FuzzNetOrderSeed%d", seed)
		files, _ := filepath.Glob(filepath.Join(dir, "testdata", "fuzz", target, "*"))
		if len(files) != 1 {
			t.Fatalf("seed %d: found %d saved failing inputs, want 1; child output:\n%s", seed, len(files), out)
		}
		savedSeeds = append(savedSeeds, readSeed(t, files[0]))
	}
	t.Logf("buggy detection: %d/20 seeds detected and shrunk", len(savedSeeds))

	// 2. 5/5 exact replay of the shrunk failing input.
	mBuggy := netOrderMachine("FuzzNetOrderReplay", true)
	for i, data := range savedSeeds {
		r := mBuggy.Exec(data)
		if r.Failure == nil || !strings.Contains(r.Failure.Error(), "order-dependent state mismatch: /tmp/state = \"10\", want 15") {
			t.Fatalf("seed %d: got %v, want the lost ADD", i+1, r.Failure)
		}
	}
	first := mBuggy.Exec(savedSeeds[0])
	if first.Failure == nil {
		t.Fatalf("shrunk input %x passed on replay", savedSeeds[0])
	}
	wantErr := first.Failure.Error()
	wantOps := fmt.Sprint(first.Records)
	for i := 1; i < 5; i++ {
		r := mBuggy.Exec(savedSeeds[0])
		if r.Failure == nil || r.Failure.Error() != wantErr || fmt.Sprint(r.Records) != wantOps {
			t.Fatalf("replay %d: failure=%v records=%v, want failure=%q records=%s", i+1, r.Failure, r.Records, wantErr, wantOps)
		}
	}
	t.Logf("exact replay: 5/5 matched (%d ops %v: %s)", len(first.Records), first.Records, wantErr)

	// 3. 0/20 false positives on the fixed server.
	old := flag.Lookup("fuzztape.seed").Value.String()
	if old == "" {
		old = "random" // The unset flag draws a fresh seed for each run.
	}
	t.Cleanup(func() {
		if err := flag.Set("fuzztape.seed", old); err != nil {
			t.Error(err)
		}
	})
	mFixed := netOrderMachine("FuzzNetOrderFixed", false)
	for seed := 1; seed <= 20; seed++ {
		t.Run(fmt.Sprintf("fixed-seed-%d", seed), func(t *testing.T) {
			if err := flag.Set("fuzztape.seed", fmt.Sprint(seed)); err != nil {
				t.Fatal(err)
			}
			mFixed.Run(t, 40)
		})
	}
	t.Logf("fixed false positives: 0/20 seeds failed")
}

func TestNetQueueBuggy20Seeds(t *testing.T) {
	if !isChild("TestNetQueueBuggy20Seeds") {
		t.Skip("run by TestNetQueueTwoGuestReordering")
	}
	for seed := 1; seed <= 20; seed++ {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			if err := flag.Set("fuzztape.seed", fmt.Sprint(seed)); err != nil {
				t.Fatal(err)
			}
			netOrderMachine(fmt.Sprintf("FuzzNetOrderSeed%d", seed), true).Run(t, 40)
		})
	}
}

func TestNetQueueCancel(t *testing.T) {
	client, server := stdnet.Pipe()
	defer server.Close()
	var q NetQueue
	q.enqueue(QueuedMessage{
		Payload: []byte("x"),
		dial:    func(context.Context) (stdnet.Conn, error) { return client, nil },
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := q.Deliver(ctx, 0)
		done <- err
	}()
	if _, err := io.ReadFull(server, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Deliver: %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Deliver blocked after cancellation")
	}
}

func TestNetQueueDeadline(t *testing.T) {
	var q NetQueue
	c, err := q.Intercept(t.Context(), linux.NetworkDial{From: "a", Network: "tcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	read := make(chan error, 1)
	go func() { _, err := c.Read(make([]byte, 1)); read <- err }()
	if err := c.SetReadDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-read:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("read did not time out")
	}
	if _, err := c.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWriteDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("b")); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	if err := c.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("c")); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal(err)
	}
	if got := string(q.Messages()[0].Payload); got != "ac" {
		t.Fatalf("payload %q", got)
	}
}
