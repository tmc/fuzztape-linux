package cluster

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"

	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// A Node describes one machine to restore.
type Node struct {
	Name    string
	Fixture *linuxtest.Fixture
	// Config is passed to Fixture.Restore. Restore sets Network.Join and
	// Network.Name. Network.Disconnected starts the machine isolated.
	Config linux.Config
	// Queue buffers outbound TCP messages to other nodes.
	Queue bool
}

// A Cluster owns machines restored by [Restore]. Use one goroutine to
// schedule deliveries and change connectivity. Guests may run concurrently.
type Cluster struct {
	// Machines maps node names to their machines. Treat it as read-only.
	Machines map[string]*linux.Machine
	// Queue holds messages from nodes with Queue set. Leave Match unchanged.
	Queue linuxtest.NetQueue

	network  linux.Network
	order    []*linux.Machine
	mu       sync.Mutex
	isolated map[string]bool
}

// Restore restores nodes in order, closing earlier machines on failure.
// All fixtures remain the caller's responsibility.
func Restore(nodes ...Node) (*Cluster, error) {
	if len(nodes) == 0 {
		return nil, errors.New("cluster: no nodes")
	}
	c := &Cluster{Machines: make(map[string]*linux.Machine), isolated: make(map[string]bool)}
	queue := make(map[string]bool)
	for _, n := range nodes {
		if n.Name == "" || n.Fixture == nil {
			return nil, fmt.Errorf("cluster: missing name or fixture for %q", n.Name)
		}
		key := strings.ToLower(n.Name)
		if _, ok := queue[key]; ok {
			return nil, fmt.Errorf("cluster: duplicate node %q", n.Name)
		}
		queue[key] = n.Queue
		c.isolated[key] = n.Config.Network.Disconnected
	}
	c.Queue.Match = func(d linux.NetworkDial) bool { return d.Network == "tcp" && queue[d.From] }
	c.network.SetIntercept(c.intercept)
	for _, n := range nodes {
		cfg := n.Config
		cfg.Network.Join = &c.network
		cfg.Network.Name = n.Name
		vm, err := n.Fixture.Restore(cfg)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("cluster: restore %q: %w", n.Name, err), c.Close())
		}
		c.Machines[n.Name] = vm
		c.order = append(c.order, vm)
	}
	return c, nil
}

func (c *Cluster) check(d linux.NetworkDial) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isolated[d.From] || c.isolated[d.To] {
		return fmt.Errorf("cluster: %s to %s: partitioned", d.From, d.To)
	}
	return nil
}

func (c *Cluster) intercept(ctx context.Context, d linux.NetworkDial, dial func(context.Context) (net.Conn, error)) (net.Conn, error) {
	if err := c.check(d); err != nil {
		return nil, err
	}
	// Deliver calls the saved dial directly, bypassing the network's
	// connection tracking. Check both members again at delivery time.
	return c.Queue.Intercept(ctx, d, func(ctx context.Context) (net.Conn, error) {
		if err := c.check(d); err != nil {
			return nil, err
		}
		return dial(ctx)
	})
}

// SetConnected isolates the named node when connected is false, severing
// its active connections, or reconnects it when true. This affects only
// the cluster network. Pending messages survive isolation, but attempting
// delivery across the partition consumes the message and returns an error.
func (c *Cluster) SetConnected(name string, connected bool) error {
	vm := c.Machines[name]
	if vm == nil {
		return fmt.Errorf("cluster: unknown node %q", name)
	}
	var err error
	if connected {
		err = c.network.Connect(vm)
	} else {
		err = c.network.Disconnect(vm)
	}
	if err != nil {
		return fmt.Errorf("cluster: %s: %w", name, err)
	}
	c.mu.Lock()
	c.isolated[strings.ToLower(name)] = !connected
	c.mu.Unlock()
	return nil
}

// Close closes machines in reverse restore order and discards pending messages.
func (c *Cluster) Close() error {
	var errs []error
	for i := len(c.order) - 1; i >= 0; i-- {
		if err := c.order[i].Close(); err != nil {
			errs = append(errs, err)
		}
	}
	c.order = nil
	c.Queue.Reset()
	return errors.Join(errs...)
}
