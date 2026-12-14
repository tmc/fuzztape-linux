package linuxtest

import (
	"context"
	"fmt"
	"io"
	stdnet "net"
	"sync"
	"testing"
	"time"

	"github.com/tmc/fuzztape/faults"
	linux "github.com/tmc/go-linux/fuzztapelinux"
	"github.com/tmc/go-linux/fuzztapelinux/net"
)

// tcpPair returns the two ends of a loopback TCP connection.
func tcpPair(t *testing.T) (client, server stdnet.Conn) {
	t.Helper()
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	acc := make(chan stdnet.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		acc <- c
	}()
	client, err = stdnet.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server = <-acc
	t.Cleanup(func() { client.Close(); server.Close() })
	return client, server
}

func TestConnCloseWrite(t *testing.T) {
	client, server := tcpPair(t)
	c := newConn(client)
	c.Write([]byte("hi"))
	if err := c.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(server)
	if err != nil || string(got) != "hi" {
		t.Fatalf("server read %q, %v; want hi then EOF", got, err)
	}
	a, _ := stdnet.Pipe()
	defer a.Close()
	if err := newConn(a).CloseWrite(); err == nil {
		t.Fatal("CloseWrite on a net.Pipe end succeeded")
	}
}

func TestConnStall(t *testing.T) {
	client, server := tcpPair(t)
	c := newConn(client)
	server.Write([]byte("x"))
	c.Stall()
	done := make(chan error, 1)
	go func() {
		b := make([]byte, 1)
		_, err := c.Read(b)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("Read returned during a stall: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	c.Resume()
	if err := <-done; err != nil {
		t.Fatalf("Read after Resume: %v", err)
	}

	c.Stall()
	go func() {
		_, err := c.Write([]byte("y"))
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	c.Close()
	if err := <-done; err == nil {
		t.Fatal("Write after Close succeeded")
	}
}

func TestDialerArm(t *testing.T) {
	_, server := tcpPair(t)
	var d Dialer
	d.Dial = func(context.Context, net.Destination) (stdnet.Conn, error) { return server, nil }
	d.Arm(func(c *Conn) { c.FailWrite(io.ErrClosedPipe) })
	c, err := d.Connect(context.Background(), net.Destination{Network: "tcp"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("x")); err != io.ErrClosedPipe {
		t.Fatalf("Write = %v, want the armed error", err)
	}
	if n := len(d.Conns()); n != 1 {
		t.Fatalf("Conns() has %d, want 1", n)
	}
}

func TestDialerArmReenters(t *testing.T) {
	_, server := tcpPair(t)
	var d Dialer
	d.Dial = func(context.Context, net.Destination) (stdnet.Conn, error) { return server, nil }
	var seen int
	d.Arm(func(c *Conn) {
		seen = len(d.Conns())
		d.Arm(nil)
	})
	done := make(chan error, 1)
	go func() {
		_, err := d.Connect(context.Background(), net.Destination{Network: "tcp"})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Connect deadlocked: the arm function called back into the Dialer")
	}
	if seen != 0 {
		t.Errorf("arm saw %d connections, want 0: a connection is listed only once armed", seen)
	}
	if n := len(d.Conns()); n != 1 {
		t.Errorf("Conns() has %d, want 1", n)
	}
}

// guestAddr is the address the guest connects to; its connections are
// carried to servers of the test by Connect.
const guestAddr = "203.0.113.7"

var (
	netFixtureOnce sync.Once
	netFixture     *Fixture
	netFixtureErr  error
)

func networkFixture(t *testing.T) *Fixture {
	t.Helper()
	if testing.Short() {
		t.Skip("boots a machine")
	}
	netFixtureOnce.Do(func() {
		netFixture, netFixtureErr = NewFixture(context.Background(), linux.Config{Network: guestNetwork(nil)}, nil)
	})
	if netFixtureErr != nil {
		t.Fatal(netFixtureErr)
	}
	return netFixture
}

func guestNetwork(connect func(context.Context, net.Destination) (stdnet.Conn, error)) linux.NetworkConfig {
	return linux.NetworkConfig{
		Allow:   []*net.AllowPolicy{net.Allow(guestAddr).Port(80).AllowPrivateIP()},
		Connect: connect,
	}
}

// serve answers each connection with handle, on a loopback listener.
func serve(t *testing.T, handle func(stdnet.Conn)) func(context.Context, net.Destination) (stdnet.Conn, error) {
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				handle(c)
			}()
		}
	}()
	return func(ctx context.Context, _ net.Destination) (stdnet.Conn, error) {
		var d stdnet.Dialer
		return d.DialContext(ctx, "tcp", ln.Addr().String())
	}
}

// exitCode runs a shell command in vm and returns its exit status.
func exitCode(t *testing.T, vm *linux.Machine, script string) (int, linux.Result) {
	t.Helper()
	res, err := vm.Exec(context.Background(), "sh", "-c", script)
	if err != nil {
		t.Fatalf("exec %q: %v", script, err)
	}
	return res.ExitCode, res
}

// TestGuestHalfClose checks that a guest's half-close reaches the host
// peer through a Conn, and does not through a bare faults.Conn: the
// server answers only after it reads to end of input.
func TestGuestHalfClose(t *testing.T) {
	fix := networkFixture(t)
	dial := serve(t, func(c stdnet.Conn) {
		b, _ := io.ReadAll(c)
		fmt.Fprintf(c, "got %d\n", len(b))
	})
	for _, tt := range []struct {
		name string
		wrap func(stdnet.Conn) stdnet.Conn
		want int
	}{
		{"Conn", func(c stdnet.Conn) stdnet.Conn { return newConn(c) }, 0},
		{"faults.Conn", func(c stdnet.Conn) stdnet.Conn { return faults.NewConn(c) }, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			connect := func(ctx context.Context, to net.Destination) (stdnet.Conn, error) {
				c, err := dial(ctx, to)
				if err != nil {
					return nil, err
				}
				return tt.wrap(c), nil
			}
			vm := fix.Init(t, linux.Config{Network: guestNetwork(connect)})
			code, res := exitCode(t, vm, "printf hello | timeout 3 nc "+guestAddr+" 80 | grep -qx 'got 5'")
			if (code == 0) != (tt.want == 0) {
				t.Fatalf("exit %d (stdout %q stderr %q), want success=%v", code, res.Stdout, res.Stderr, tt.want == 0)
			}
		})
	}
}

// TestGuestStall checks that a stalled Conn delays the guest's read and
// then delivers, where faults.Conn's TimeoutRead resets the connection.
func TestGuestStall(t *testing.T) {
	fix := networkFixture(t)
	dial := serve(t, func(c stdnet.Conn) {
		buf := make([]byte, 4096)
		c.Read(buf)
		io.WriteString(c, "HTTP/1.0 200 OK\r\nContent-Length: 3\r\n\r\nok\n")
	})
	for _, tt := range []struct {
		name string
		arm  func(*Conn)
		ok   bool
	}{
		{"none", func(*Conn) {}, true},
		{"stall", func(c *Conn) {
			c.Stall()
			time.AfterFunc(200*time.Millisecond, c.Resume)
		}, true},
		{"timeout-read", func(c *Conn) { c.TimeoutRead() }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &Dialer{Dial: dial}
			d.Arm(tt.arm)
			vm := fix.Init(t, linux.Config{Network: guestNetwork(d.Connect)})
			start := time.Now()
			code, res := exitCode(t, vm, "timeout 5 wget -qO- http://"+guestAddr+"/ | grep -qx ok")
			if (code == 0) != tt.ok {
				t.Fatalf("exit %d after %v (stderr %q), want success=%v", code, time.Since(start), res.Stderr, tt.ok)
			}
			if len(d.Conns()) != 1 {
				t.Fatalf("Dialer made %d connections, want 1", len(d.Conns()))
			}
		})
	}
}

// TestNetworkIntercept checks that Intercept makes the host's end of a
// connection between two machines on a linux.Network, which Connect
// never sees, and that its faults reach the guest.
func TestNetworkIntercept(t *testing.T) {
	fix := networkFixture(t)
	for _, tt := range []struct {
		name      string
		intercept bool
		arm       func(*Conn)
		ok        bool
	}{
		{"none", true, func(*Conn) {}, true},
		{"timeout-read", true, func(c *Conn) { c.TimeoutRead() }, false},
		{"not-set", false, func(c *Conn) { c.TimeoutRead() }, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var (
				n linux.Network
				d Dialer
			)
			d.Arm(tt.arm)
			if tt.intercept {
				n.SetIntercept(d.Intercept)
			}
			srv := fix.Init(t, linux.Config{Network: linux.NetworkConfig{Join: &n, Name: "srv"}})
			mustExec(t, srv, "sh", "-c", `setsid nc -lk -p 80 -e sh -c 'read l; echo ok' </dev/null >/dev/null 2>&1 &
				until netstat -ltn | grep -q ':80 '; do usleep 10000; done`)
			app := fix.Init(t, linux.Config{Network: linux.NetworkConfig{Join: &n, Name: "app"}})
			code, res := exitCode(t, app, "echo hi | timeout 5 nc srv 80 | grep -qx ok")
			if (code == 0) != tt.ok {
				t.Fatalf("exit %d (stderr %q), want success=%v", code, res.Stderr, tt.ok)
			}
			want := 1
			if !tt.intercept {
				want = 0
			}
			if got := len(d.Conns()); got != want {
				t.Fatalf("Dialer made %d connections, want %d", got, want)
			}
		})
	}
}
