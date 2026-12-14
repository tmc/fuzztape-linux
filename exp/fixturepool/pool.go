package fixturepool

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// A Pool reuses machines from a single fixture. Its methods may be
// called concurrently. Use [New] to create one.
type Pool struct {
	fixture *linuxtest.Fixture
	config  linux.Config
	slots   chan *linux.Machine
	done    chan struct{}
	close   func() error
}

// New returns a pool of at most limit machines, restored on demand.
// The caller must keep f open and config unchanged until [Pool.Close]
// returns. All machines share the host resources in config.
func New(f *linuxtest.Fixture, config linux.Config, limit int) (*Pool, error) {
	if f == nil || f.Snapshot() == nil {
		return nil, errors.New("fixturepool: missing fixture")
	}
	if limit < 1 {
		return nil, errors.New("fixturepool: limit must be positive")
	}
	p := &Pool{
		fixture: f,
		config:  config,
		slots:   make(chan *linux.Machine, limit),
		done:    make(chan struct{}),
	}
	// Each slot contains an idle machine or nil for an unused slot.
	for range limit {
		p.slots <- nil
	}
	p.close = sync.OnceValue(func() error {
		close(p.done)
		var err error
		for range limit {
			if vm := <-p.slots; vm != nil {
				err = errors.Join(err, vm.Close())
			}
		}
		return err
	})
	return p, nil
}

// Close stops new calls, waits for active calls and closes all machines.
// Do not call Close from inside a Run callback.
func (p *Pool) Close() error { return p.close() }

// Run waits for a slot, restores or resets its machine, and calls fn.
// The callback must finish all uses of the machine before returning.
// A callback error or panic discards the machine. Cancellation stops
// waiting but cannot interrupt a restore or a running callback.
// Run returns [io.ErrClosedPipe] after the pool is closed.
func (p *Pool) Run(ctx context.Context, fn func(*linux.Machine) error) (err error) {
	var vm *linux.Machine
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return io.ErrClosedPipe
	case vm = <-p.slots:
	}
	// Close drains exactly one entry per slot, including active calls.
	defer func() { p.slots <- vm }()
	select {
	case <-p.done:
		return io.ErrClosedPipe
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if vm == nil {
		vm, err = p.fixture.Restore(p.config)
		if err != nil {
			return err
		}
	} else if err := vm.Reset(p.fixture.Snapshot()); err != nil {
		closeErr := vm.Close()
		vm = nil
		return errors.Join(fmt.Errorf("fixturepool: reset: %w", err), closeErr)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			err = errors.Join(err, vm.Close())
			vm = nil
		}
	}()
	err = fn(vm)
	keep = err == nil
	return err
}
