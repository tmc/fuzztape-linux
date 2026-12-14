package guestpair

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/tmc/fuzztape-linux/exp/guestfs"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// Pair holds two command lines and an optional prepared setup shared by
// both sides. Each command starts with the program name.
type Pair struct {
	Left, Right []string
	Plan        *guestfs.Plan
}

// Outcome describes one input pair. Err reports validation, cancellation
// or infrastructure errors. Started distinguishes a skipped pair from
// one whose execution was attempted. Check Result.Completed on error.
type Outcome struct {
	Started bool
	Result  Result
	Err     error
}

// Batch runs up to limit pairs at once and returns one outcome per pair in
// input order. Each side gets a fresh restore. Errors affect only that pair.
// Cancellation stops new work and marks remaining pairs with ctx.Err().
// Use limit 1 for ordered execution. Shared callbacks and host resources
// must support concurrent use when limit exceeds one.
func Batch(ctx context.Context, f *linuxtest.Fixture, config linux.Config, pairs []Pair, limit int) []Outcome {
	out := make([]Outcome, len(pairs))
	jobs := make([]Pair, len(pairs))
	for i, p := range pairs {
		switch {
		case limit < 1:
			out[i].Err = errors.New("guestpair: limit must be positive")
		case f == nil || f.Snapshot() == nil:
			out[i].Err = errors.New("guestpair: missing fixture")
		case len(p.Left) == 0 || p.Left[0] == "":
			out[i].Err = errors.New("guestpair: missing left program")
		case len(p.Right) == 0 || p.Right[0] == "":
			out[i].Err = errors.New("guestpair: missing right program")
		default:
			jobs[i] = Pair{slices.Clone(p.Left), slices.Clone(p.Right), p.Plan}
		}
	}
	var wg sync.WaitGroup
	work := make(chan int)
	for range min(limit, len(jobs)) {
		wg.Go(func() {
			for i := range work {
				if err := ctx.Err(); err != nil {
					out[i].Err = err
					continue
				}
				p := jobs[i]
				out[i].Started = true
				out[i].Result, out[i].Err = runPair(ctx, f, config, p.Plan, [2][]string{p.Left, p.Right})
			}
		})
	}
	for i := range jobs {
		if out[i].Err == nil {
			work <- i
		}
	}
	close(work)
	wg.Wait()
	return out
}
