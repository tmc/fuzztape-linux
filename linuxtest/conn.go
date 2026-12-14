package linuxtest

import (
	"context"
	"fmt"
	stdnet "net"
	"sync"

	"github.com/tmc/fuzztape/faults"
	linux "github.com/tmc/go-linux/fuzztapelinux"
	"github.com/tmc/go-linux/fuzztapelinux/net"
)

// A Conn is the host's end of one guest connection, with the faults of
// a [faults.Conn] and two additions go-linux's network stack needs:
//
//   - CloseWrite is passed through, so that a guest's shutdown(SHUT_WR)
//     reaches the host's peer as end of input. Without it the peer never
//     sees the end, and a protocol that waits for it hangs.
//   - Stall holds reads and writes without failing them. go-linux resets
//     the guest's connection (RST) on any read error other than
//     io.EOF, so [faults.Conn.TimeoutRead] is a reset to the guest, not
//     a slow peer; Stall is the slow peer.
//
// The zero value is not usable; a [Dialer] makes Conns.
type Conn struct {
	*faults.Conn
	conn stdnet.Conn

	mu      sync.Mutex
	stalled chan struct{} // closed by Resume or Close; nil when not stalled
	closed  bool
}

func newConn(c stdnet.Conn) *Conn {
	return &Conn{Conn: faults.NewConn(c), conn: c}
}

// wait blocks while c is stalled.
func (c *Conn) wait() {
	c.mu.Lock()
	ch := c.stalled
	c.mu.Unlock()
	if ch != nil {
		<-ch
	}
}

// Read implements [stdnet.Conn], after any stall.
func (c *Conn) Read(b []byte) (int, error) {
	c.wait()
	return c.Conn.Read(b)
}

// Write implements [stdnet.Conn], after any stall.
func (c *Conn) Write(b []byte) (int, error) {
	c.wait()
	return c.Conn.Write(b)
}

// CloseWrite shuts down the writing side of the underlying connection,
// if it has one (as [*stdnet.TCPConn] does).
func (c *Conn) CloseWrite() error {
	if cw, ok := c.conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return fmt.Errorf("linuxtest: %T cannot close its writing side", c.conn)
}

// Stall makes later reads and writes wait until [Conn.Resume] or
// [Conn.Close]: the guest's connection stays open and goes quiet.
func (c *Conn) Stall() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stalled == nil && !c.closed {
		c.stalled = make(chan struct{})
	}
}

// Resume ends a stall.
func (c *Conn) Resume() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stalled != nil {
		close(c.stalled)
		c.stalled = nil
	}
}

// Close closes the connection and ends any stall.
func (c *Conn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.Resume()
	return c.Conn.Close()
}

// A Dialer makes the host's end of a machine's connections, each a
// [Conn], for linux.NetworkConfig.Connect:
//
//	var d linuxtest.Dialer
//	config.Network.Connect = d.Connect
//
// Connect sees only what the machine's network rules allow (or Permit
// permits). Connections between the members of a linux.Network pass
// through Intercept instead:
//
//	var backend linux.Network
//	backend.SetIntercept(d.Intercept)
//
// The zero value dials the destination on the host's network.
type Dialer struct {
	// Dial, if non-nil, makes the connection a Conn wraps, in place of
	// dialing the destination: a connection to a server in the test's
	// own process, for one.
	Dial func(ctx context.Context, to net.Destination) (stdnet.Conn, error)

	mu    sync.Mutex
	arm   func(*Conn)
	conns []*Conn
}

// Connect makes the host's end of a connection to to.
func (d *Dialer) Connect(ctx context.Context, to net.Destination) (stdnet.Conn, error) {
	var (
		c   stdnet.Conn
		err error
	)
	if d.Dial != nil {
		c, err = d.Dial(ctx, to)
	} else {
		var nd stdnet.Dialer
		c, err = nd.DialContext(ctx, to.Network, stdnet.JoinHostPort(to.Addr.String(), fmt.Sprint(to.Port)))
	}
	if err != nil {
		return nil, err
	}
	return d.add(c), nil
}

// Intercept makes the host's end of a connection between members of a
// linux.Network, for linux.Network.SetIntercept. It wraps the
// connection dial makes; Dial is not used.
func (d *Dialer) Intercept(ctx context.Context, _ linux.NetworkDial, dial func(context.Context) (stdnet.Conn, error)) (stdnet.Conn, error) {
	c, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	return d.add(c), nil
}

// add arms and lists a Conn wrapping c.
func (d *Dialer) add(c stdnet.Conn) *Conn {
	conn := newConn(c)
	// Call arm without holding d.mu, so it may use the Dialer, and
	// list the connection only once it is armed.
	d.mu.Lock()
	arm := d.arm
	d.mu.Unlock()
	if arm != nil {
		arm(conn)
	}
	d.mu.Lock()
	d.conns = append(d.conns, conn)
	d.mu.Unlock()
	return conn
}

// Arm calls f with each later connection before the guest uses it, to
// arm its faults; nil stops it. f may call the Dialer's methods. It
// runs before the connection appears in [Dialer.Conns], and calls for
// concurrent connections may overlap.
func (d *Dialer) Arm(f func(*Conn)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.arm = f
}

// Conns returns the connections made so far, in the order their arming
// finished.
func (d *Dialer) Conns() []*Conn {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]*Conn(nil), d.conns...)
}
