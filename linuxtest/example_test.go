package linuxtest_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	stdnet "net"
	"net/http"
	"syscall"

	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
	"github.com/tmc/go-linux/fuzztapelinux/net"
)

// Each machine restored from a Fixture starts from the saved state, not
// from what an earlier one did.
func Example() {
	ctx := context.Background()
	fix, err := linuxtest.NewFixture(ctx, linux.Config{}, func(ctx context.Context, vm *linux.Machine) error {
		_, err := vm.Exec(ctx, "sh", "-c", "echo saved > /tmp/state")
		return err
	})
	if err != nil {
		log.Fatal(err)
	}
	defer fix.Close()
	for i := range 2 {
		vm, err := fix.Restore(linux.Config{})
		if err != nil {
			log.Fatal(err)
		}
		res, err := vm.Exec(ctx, "sh", "-c", fmt.Sprintf("cat /tmp/state; echo case%d >> /tmp/state", i))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Print(res.Stdout)
		vm.Close()
	}
	// Output:
	// saved
	// saved
}

func ExampleFS_Fail() {
	fsys := linuxtest.NewFS()
	fsys.Fail(linuxtest.OpWrite, "wal/", syscall.ENOSPC)
	fmt.Println(fsys.WriteFile("other", []byte("x"), 0o644))
	fsys.Mkdir("wal", 0o755)
	err := fsys.WriteFile("wal/1", []byte("x"), 0o644)
	fmt.Println(errors.Is(err, syscall.ENOSPC))
	for _, ev := range fsys.Events() {
		fmt.Println(ev.Op, ev.Name, ev.Err)
	}
	// Output:
	// <nil>
	// true
	// write other <nil>
	// mkdir wal <nil>
	// write wal/1 no space left on device
}

func ExampleFS_Tear() {
	fsys := linuxtest.NewFS()
	fsys.WriteFile("log", []byte("a=1\n"), 0o644)
	fsys.WriteFile("log", []byte("a=1\nb=2\n"), 0o644)
	fsys.Tear("log", 1)
	data, _ := fsys.ReadFile("log")
	fmt.Printf("%q\n", data)
	// Output:
	// "a=1\nb="
}

func ExampleFS_mount() {
	ctx := context.Background()
	fsys := linuxtest.NewFS()
	vm, err := linux.New(linux.Config{Mounts: []linux.Mount{{Path: "/data", FS: fsys}}})
	if err != nil {
		log.Fatal(err)
	}
	defer vm.Close()
	fsys.Fail(linuxtest.OpWrite, "", syscall.EIO)
	res, err := vm.Exec(ctx, "sh", "-c", "echo x > /data/f")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.ExitCode, res.Stderr)
	// Output:
	// 1 sh: can't create /data/f: I/O error
}

// A Dialer carries the guest's connections to a server of the test's
// own process, where they can be faulted.
func ExampleDialer() {
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	defer ln.Close()
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "hello from the host")
	}))

	d := &linuxtest.Dialer{Dial: func(ctx context.Context, _ net.Destination) (stdnet.Conn, error) {
		var nd stdnet.Dialer
		return nd.DialContext(ctx, "tcp", ln.Addr().String())
	}}
	vm, err := linux.New(linux.Config{Network: linux.NetworkConfig{
		Allow:   []*net.AllowPolicy{net.Allow("203.0.113.7").Port(80).AllowPrivateIP()},
		Connect: d.Connect,
	}})
	if err != nil {
		log.Fatal(err)
	}
	defer vm.Close()
	ctx := context.Background()
	res, _ := vm.Exec(ctx, "wget", "-qO-", "http://203.0.113.7/")
	fmt.Print(res.Stdout)

	d.Arm(func(c *linuxtest.Conn) { c.FailRead(syscall.ECONNRESET) })
	res, _ = vm.Exec(ctx, "wget", "-qO-", "http://203.0.113.7/")
	fmt.Println(res.ExitCode)
	// Output:
	// hello from the host
	// 1
}

func ExampleNewSnapshotFixture() {
	cfg := linuxtest.Config{}
	original, err := linuxtest.NewFixture(context.Background(), cfg, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer original.Close()
	var saved bytes.Buffer
	if _, err := original.Snapshot().WriteTo(&saved); err != nil {
		log.Fatal(err)
	}

	snap, err := linux.ReadSnapshot(&saved)
	if err != nil {
		log.Fatal(err)
	}
	f, err := linuxtest.NewSnapshotFixture(cfg, [32]byte{}, snap)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	fmt.Println(f.Snapshot() == snap)
	// Output: true
}

func ExampleFixture_RestoreSnapshot() {
	ctx := context.Background()
	cfg := linuxtest.Config{}
	f, err := linuxtest.NewFixture(ctx, cfg, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	m, err := f.Restore(cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer m.Close()
	if r, err := m.Exec(ctx, "sh", "-c", "echo ready >/tmp/state"); err != nil || r.ExitCode != 0 {
		log.Fatal(r, err)
	}
	checkpoint, err := m.Snapshot(ctx)
	if err != nil {
		log.Fatal(err)
	}
	next, err := f.RestoreSnapshot(checkpoint, cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer next.Close()
	r, err := next.Exec(ctx, "cat", "/tmp/state")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(r.Stdout)
	// Output: ready
}
