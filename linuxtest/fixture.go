package linuxtest

import (
	"context"
	"fmt"
	"reflect"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// Config configures a guest at boot or restore. The zero value uses the
// built-in Linux guest. See the [guest configuration] for field details.
//
// [guest configuration]: https://pkg.go.dev/github.com/tmc/go-linux@v0.1.2-fuzztape.1#Config
type Config = linux.Config

// A Fixture is a machine booted and set up once, then saved, from which
// each test case restores a machine of its own. The zero value is not
// usable; use [NewFixture].
//
// A Fixture may be used from several goroutines at once.
type Fixture struct {
	config Config
	snap   *linux.Snapshot
	cache  *linux.JITCache // owned by the fixture
}

// NewFixture boots a machine with config, calls setup on it, and saves
// it. The booted machine is closed before NewFixture returns; setup may
// be nil.
//
// What setup starts must outlive the snapshot: a program run by
// [linux.Machine.Exec] or a [linux.Cmd] does not survive it, so a server
// must detach (daemonize, or start in the background from a shell).
// Connections and files open on a [linux.Mount] do not survive either.
//
// If RegionJIT is enabled without a cache, NewFixture creates one for machines
// restored with the default CPU settings. Call [Fixture.Close] after use.
func NewFixture(ctx context.Context, config Config, setup func(ctx context.Context, vm *linux.Machine) error) (*Fixture, error) {
	vm, err := linux.New(config)
	if err != nil {
		return nil, fmt.Errorf("linuxtest: boot: %w", err)
	}
	defer vm.Close()
	if setup != nil {
		if err := setup(ctx, vm); err != nil {
			return nil, fmt.Errorf("linuxtest: setup: %w", err)
		}
	}
	snap, err := vm.Snapshot(ctx)
	if err != nil {
		return nil, fmt.Errorf("linuxtest: snapshot: %w", err)
	}
	// Restores map the snapshot's memory copy-on-write instead of
	// copying it.
	if err := snap.PrepareCoW(); err != nil {
		return nil, fmt.Errorf("linuxtest: snapshot: %w", err)
	}
	f := &Fixture{config: config, snap: snap}
	if config.CPU.JIT == linux.RegionJIT && config.CPU.JITCache == nil {
		f.cache = linux.NewJITCache()
		f.config.CPU.JITCache = f.cache
	}
	return f, nil
}

// Close releases the JIT cache created by [NewFixture].
// It leaves a caller-supplied cache open.
func (f *Fixture) Close() error {
	return f.cache.Close()
}

// Snapshot returns the saved machine.
func (f *Fixture) Snapshot() *linux.Snapshot { return f.snap }

// Restore returns a new machine continuing the saved one, with config as
// [linux.Restore] takes it, except that a nil config.Image is the
// fixture's image, and a zero config.CPU or config.System is the
// fixture's.
//
// A fixture made with System.Deterministic set therefore restores
// deterministic machines: each starts with the same random numbers
// (from System.Seed) and the same clock, subject to host callbacks
// and scheduling jitter. To vary them by case, draw a seed from the tape:
//
//	Init: func(t *fuzztape.T) *linux.Machine {
//		return fix.Init(t, linux.Config{System: linux.SystemConfig{Deterministic: true, Seed: int64(t.Uint64())}})
//	},
//
// A System.Rand of the fixture's is shared by its restored machines.
//
// Mounts and Programs are the restored machine's own. The network
// config may allow something only if the fixture's machine had a
// network.
func (f *Fixture) Restore(config Config) (*linux.Machine, error) {
	vm, err := linux.Restore(f.snap, f.restoreConfig(config))
	if err != nil {
		return nil, fmt.Errorf("linuxtest: restore: %w", err)
	}
	return vm, nil
}

func (f *Fixture) restoreConfig(config Config) Config {
	if config.Image == nil {
		config.Image = f.config.Image
	}
	if reflect.ValueOf(config.CPU).IsZero() {
		config.CPU = f.config.CPU
	}
	if reflect.ValueOf(config.System).IsZero() {
		config.System = f.config.System
	}
	return config
}

// TB is the part of a test that [Fixture.Init] uses. Both
// [testing.TB] and [github.com/tmc/fuzztape.T] satisfy it.
type TB interface {
	Cleanup(func())
	Fatalf(format string, args ...any)
}

// Init restores a machine for one test case and closes it when the case
// ends. It fails the case if the machine cannot be restored. It is meant
// to be called from a fuzztape Machine's Init:
//
//	Init: func(t *fuzztape.T) *linux.Machine { return fix.Init(t, linux.Config{}) },
func (f *Fixture) Init(t TB, config Config) *linux.Machine {
	vm, err := f.Restore(config)
	if err != nil {
		t.Fatalf("%v", err)
		return nil
	}
	t.Cleanup(func() { vm.Close() })
	return vm
}
