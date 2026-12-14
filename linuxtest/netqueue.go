package linuxtest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	stdnet "net"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// A QueuedMessage is one buffered message intercepted on a [linux.Network]
// by a [NetQueue], waiting to be delivered or dropped.
type QueuedMessage struct {
	// Dial identifies the dialing member, destination member, transport
	// protocol, and address.
	Dial linux.NetworkDial
	// Payload is the bytes sent by the dialing member before closing
	// its writing side.
	Payload []byte

	dial func(context.Context) (stdnet.Conn, error)
}

// A NetQueue intercepts connections on a [linux.Network] and buffers
// each connection's payload as a [QueuedMessage] instead of forwarding
// it immediately. A test harness (such as a fuzztape Machine) can then
// inspect the pending queue and deterministically deliver or drop
// messages in any order.
//
// Each intercepted connection collects the sender's bytes until the
// sender closes its writing side (or closes the connection), enqueues
// the message, and ends the sender's read side with io.EOF so the
// sender does not block waiting for a reply. [NetQueue.Deliver] opens
// the real connection to the destination, writes the buffered payload,
// closes the writing side, and reads the destination's response until
// io.EOF so processing completes before Deliver returns.
//
// The zero value is ready to use; install [NetQueue.Intercept] with
// [linux.Network.SetIntercept], or use [NewNetQueue].
type NetQueue struct {
	// Match, if non-nil, reports whether a dial should be queued.
	// Dials for which Match returns false pass through directly.
	// When Match is nil, all guest-to-guest TCP dials (From != "")
	// are queued.
	Match func(linux.NetworkDial) bool

	mu    sync.Mutex
	queue []QueuedMessage
}

// NewNetQueue creates a NetQueue and installs it on network via
// [linux.Network.SetIntercept].
func NewNetQueue(network *linux.Network) *NetQueue {
	q := &NetQueue{}
	network.SetIntercept(q.Intercept)
	return q
}

// Intercept implements the callback for [linux.Network.SetIntercept].
func (q *NetQueue) Intercept(ctx context.Context, d linux.NetworkDial, dial func(context.Context) (stdnet.Conn, error)) (stdnet.Conn, error) {
	if !q.shouldQueue(d) {
		return dial(ctx)
	}
	return &queueConn{
		q:       q,
		d:       d,
		dial:    dial,
		done:    make(chan struct{}),
		changed: make(chan struct{}),
	}, nil
}

func (q *NetQueue) shouldQueue(d linux.NetworkDial) bool {
	if q.Match != nil {
		return q.Match(d)
	}
	return d.From != "" && d.Network == "tcp"
}

func (q *NetQueue) enqueue(msg QueuedMessage) {
	q.mu.Lock()
	q.queue = append(q.queue, msg)
	q.mu.Unlock()
}

// Len reports the number of messages currently buffered in the queue.
func (q *NetQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.queue)
}

// Messages returns a snapshot of the messages currently buffered in the
// queue, in arrival order.
func (q *NetQueue) Messages() []QueuedMessage {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]QueuedMessage, len(q.queue))
	for i, msg := range q.queue {
		out[i] = QueuedMessage{Dial: msg.Dial, Payload: bytes.Clone(msg.Payload)}
	}
	return out
}

// Deliver removes the queued message at index idx, opens the underlying
// connection to the destination, writes the message payload, closes the
// writing side, and reads the destination's response until io.EOF.
func (q *NetQueue) Deliver(ctx context.Context, idx int) ([]byte, error) {
	q.mu.Lock()
	if idx < 0 || idx >= len(q.queue) {
		n := len(q.queue)
		q.mu.Unlock()
		return nil, fmt.Errorf("linuxtest: netqueue index %d out of range [0, %d)", idx, n)
	}
	msg := q.queue[idx]
	q.queue = slices.Delete(q.queue, idx, idx+1)
	q.mu.Unlock()

	target := dialTarget(msg.Dial)
	conn, err := msg.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("linuxtest: deliver %s->%s: dial: %w", msg.Dial.From, target, err)
	}
	defer conn.Close()

	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var reply []byte
	if len(msg.Payload) != 0 {
		_, err = conn.Write(msg.Payload)
	}
	if err == nil {
		if cw, ok := conn.(interface{ CloseWrite() error }); ok {
			err = cw.CloseWrite()
		}
	}
	if err == nil {
		reply, err = io.ReadAll(conn)
	}
	if ctx.Err() != nil {
		return reply, ctx.Err()
	}
	if err != nil {
		return reply, fmt.Errorf("linuxtest: deliver %s->%s: %w", msg.Dial.From, target, err)
	}
	return reply, nil
}

func dialTarget(d linux.NetworkDial) string {
	if d.Addr != "" {
		return d.Addr
	}
	return d.To
}

// Drop removes and discards the queued message at index idx.
func (q *NetQueue) Drop(idx int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if idx < 0 || idx >= len(q.queue) {
		return fmt.Errorf("linuxtest: netqueue index %d out of range [0, %d)", idx, len(q.queue))
	}
	q.queue = slices.Delete(q.queue, idx, idx+1)
	return nil
}

// Reset discards all buffered messages.
func (q *NetQueue) Reset() {
	q.mu.Lock()
	q.queue = nil
	q.mu.Unlock()
}

// queueConn collects the bytes written by a dialing guest and enqueues
// them when the guest finishes writing or closes the connection.
type queueConn struct {
	q    *NetQueue
	d    linux.NetworkDial
	dial func(context.Context) (stdnet.Conn, error)
	done chan struct{}

	mu                          sync.Mutex
	buf                         bytes.Buffer
	enqueued                    bool
	changed                     chan struct{} // closed when the read deadline changes
	readDeadline, writeDeadline time.Time
}

func (c *queueConn) Read([]byte) (int, error) {
	for {
		c.mu.Lock()
		deadline, changed := c.readDeadline, c.changed
		c.mu.Unlock()
		var timeout <-chan time.Time
		if !deadline.IsZero() {
			if !time.Now().Before(deadline) {
				return 0, os.ErrDeadlineExceeded
			}
			timeout = time.After(time.Until(deadline))
		}
		select {
		case <-c.done:
			return 0, io.EOF
		case <-changed:
		case <-timeout:
		}
	}
}

func (c *queueConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.enqueued {
		return 0, stdnet.ErrClosed
	}
	if !c.writeDeadline.IsZero() && !time.Now().Before(c.writeDeadline) {
		return 0, os.ErrDeadlineExceeded
	}
	return c.buf.Write(p)
}

func (c *queueConn) CloseWrite() error {
	c.finish()
	return nil
}

func (c *queueConn) Close() error {
	c.finish()
	return nil
}

func (c *queueConn) finish() {
	c.mu.Lock()
	if c.enqueued {
		c.mu.Unlock()
		return
	}
	c.enqueued = true
	payload := append([]byte(nil), c.buf.Bytes()...)
	c.mu.Unlock()

	// Enqueue before closing done so that once Read returns EOF (and
	// the guest's send finishes), the message is guaranteed to be
	// visible in the queue.
	c.q.enqueue(QueuedMessage{
		Dial:    c.d,
		Payload: payload,
		dial:    c.dial,
	})
	close(c.done)
}

func (c *queueConn) LocalAddr() stdnet.Addr { return &stdnet.TCPAddr{} }

func (c *queueConn) RemoteAddr() stdnet.Addr {
	host, portStr, err := stdnet.SplitHostPort(c.d.Addr)
	if err != nil {
		return &stdnet.TCPAddr{}
	}
	port, _ := strconv.Atoi(portStr)
	return &stdnet.TCPAddr{IP: stdnet.ParseIP(host), Port: port}
}

func (c *queueConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writeDeadline = t
	c.setReadDeadline(t)
	return nil
}

func (c *queueConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setReadDeadline(t)
	return nil
}

func (c *queueConn) setReadDeadline(t time.Time) {
	c.readDeadline = t
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *queueConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writeDeadline = t
	return nil
}
