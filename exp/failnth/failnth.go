package failnth

import (
	"errors"
	"fmt"
	"sync/atomic"
)

// A Fault selects one call to [Fault.Hit]. The zero value never fires.
// Set N before use. Do not copy a Fault after first use.
type Fault struct {
	N     int // 1-based call number
	calls atomic.Int64
}

// Hit reports whether to fail this operation. It is safe for concurrent use.
func (f *Fault) Hit() bool {
	return f.calls.Add(1) == int64(f.N)
}

// A Failure is an error returned by a run in which the fault fired.
type Failure struct {
	N   int
	Err error
}

// A Report summarizes a [Sweep].
type Report struct {
	Runs      int       // includes the last run, even if the fault did not fire
	Failures  []Failure // in call number order
	Exhausted bool      // a successful run did not reach the selected call
}

// Sweep calls run with successive faults starting at 1. Each run should
// start from the same state, wait for all operations to finish, and return
// an error only for an unexpected outcome. Sweep records errors after a
// fault fires and continues. If the fault does not fire, Sweep stops and
// returns any error from that run along with the report so far.
//
// A positive limit bounds the number of runs. Zero means no limit.
func Sweep(limit int, run func(*Fault) error) (Report, error) {
	var r Report
	if limit < 0 || run == nil {
		return r, errors.New("failnth: negative limit or nil run")
	}
	for limit == 0 || r.Runs < limit {
		r.Runs++
		f := &Fault{N: r.Runs}
		err := run(f)
		if f.calls.Load() < int64(r.Runs) {
			if err != nil {
				return r, fmt.Errorf("failnth: run %d before injection: %w", r.Runs, err)
			}
			r.Exhausted = true
			break
		}
		if err != nil {
			r.Failures = append(r.Failures, Failure{r.Runs, err})
		}
	}
	return r, nil
}
