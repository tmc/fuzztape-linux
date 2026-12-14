package guestpair

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/tmc/fuzztape-linux/exp/guestfs"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// Timing records elapsed host time for one command. Setup includes
// installing and checking files and running the setup hook.
type Timing struct {
	Restore time.Duration
	Setup   time.Duration
	Exec    time.Duration
	Close   time.Duration
}

// Result records the two runs in left, right order. PreExisting holds
// the files found at paths that were expected to be absent.
type Result struct {
	Results     [2]linux.Result
	Completed   [2]bool // Exec returned a result, including nonzero exit or signal
	Timing      [2]Timing
	PreExisting [2]map[string]guestfs.Digest
}

// Run executes left and then right on fresh restores of f with config.
// Each argument list starts with the program name. Run snapshots the
// arguments and prepares setup once, before restoring either machine.
// It applies that plan on each side immediately before execution.
//
// The left machine closes before the right one starts. External state,
// including writable host mounts, may persist between commands.
// A nonzero exit or signal is a result. On error Run stops and returns
// partial results for diagnostics.
func Run(ctx context.Context, f *linuxtest.Fixture, config linux.Config, setup guestfs.Setup, left, right []string) (Result, error) {
	var r Result
	if len(left) == 0 || left[0] == "" {
		return r, errors.New("guestpair: missing left program")
	}
	if len(right) == 0 || right[0] == "" {
		return r, errors.New("guestpair: missing right program")
	}
	plan, err := setup.Prepare()
	if err != nil {
		return r, fmt.Errorf("guestpair: prepare: %w", err)
	}
	return runPair(ctx, f, config, plan, [2][]string{slices.Clone(left), slices.Clone(right)})
}

func runPair(ctx context.Context, f *linuxtest.Fixture, config linux.Config, plan *guestfs.Plan, pair [2][]string) (Result, error) {
	var r Result
	for i, args := range pair {
		if err := r.run(ctx, f, config, plan, i, args); err != nil {
			side := [2]string{"left", "right"}[i]
			return r, fmt.Errorf("guestpair: %s %s: %w", side, args[0], err)
		}
	}
	return r, nil
}

func (r *Result) run(ctx context.Context, f *linuxtest.Fixture, config linux.Config, plan *guestfs.Plan, i int, args []string) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f == nil || f.Snapshot() == nil {
		return errors.New("missing fixture")
	}
	t := &r.Timing[i]
	start := time.Now()
	vm, err := f.Restore(config)
	t.Restore = time.Since(start)
	if err != nil {
		return err
	}
	defer func() {
		start := time.Now()
		closeErr := vm.Close()
		t.Close = time.Since(start)
		err = errors.Join(err, closeErr)
	}()

	start = time.Now()
	if plan != nil {
		r.PreExisting[i], err = plan.Apply(ctx, vm)
	}
	t.Setup = time.Since(start)
	if err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	start = time.Now()
	r.Results[i], err = vm.Exec(ctx, args[0], args[1:]...)
	t.Exec = time.Since(start)
	r.Completed[i] = err == nil
	return err
}
