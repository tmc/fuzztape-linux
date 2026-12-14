package linuxtest

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tmc/fuzztape"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// detOps are what a guest program sees of its clock and its random
// numbers, and what four processes racing to append to one file leave
// in it.
var detOps = []struct{ name, script string }{
	{"clock", `adjtimex | grep tv_; grep 'now at' /proc/timer_list`},
	{"random", `head -c 16 /dev/urandom | od -An -tx1; cat /proc/sys/kernel/random/uuid; awk 'BEGIN{srand(); print rand()}'`},
	{"race", `for i in 1 2 3 4; do (j=0; while [ $j -lt 20 ]; do printf $i >>/tmp/race; j=$((j+1)); done) & done; wait; cat /tmp/race`},
}

// detRun is one execution of detMachine: each op's output, and whether
// the machine had fallen out of lockstep by its end.
type detRun struct {
	out      map[string]string
	fellBack map[string]bool
}

// detMachine restores machines from fix, each seeded from the front of
// its tape and deterministic if det is set, and runs detOps in them in
// its one op.
func detMachine(fix *Fixture, det bool, run *detRun) fuzztape.Machine[*linux.Machine] {
	var fallbacks atomic.Int32
	return fuzztape.Machine[*linux.Machine]{
		Name: "Determinism",
		Init: func(t *fuzztape.T) *linux.Machine {
			return fix.Init(t, linux.Config{System: linux.SystemConfig{
				Deterministic: det,
				Seed:          int64(t.Uint64()),
				OnFallback:    func(string) { fallbacks.Add(1) },
			}})
		},
		Ops: []fuzztape.Op[*linux.Machine]{{Name: "probe", Apply: func(t *fuzztape.T, vm *linux.Machine) {
			for _, op := range detOps {
				run.out[op.name] = mustExec(t, vm, "sh", "-c", op.script)
				run.fellBack[op.name] = fallbacks.Load() > 0
			}
		}}},
		MaxOps: 1,
	}
}

// detTape is a tape that seeds the machine with seed and runs its op.
func detTape(seed uint64) []byte {
	return append(binary.LittleEndian.AppendUint64(nil, seed), make([]byte, 8)...)
}

// execDet runs data through detMachine n times.
func execDet(t *testing.T, fix *Fixture, det bool, data []byte, n int) []detRun {
	t.Helper()
	var runs []detRun
	for range n {
		r := detRun{out: map[string]string{}, fellBack: map[string]bool{}}
		res := detMachine(fix, det, &r).Exec(data)
		if res.Failure != nil {
			t.Fatalf("Exec: %v", res.Failure)
		}
		if len(res.Records) != 1 || res.Records[0].Outcome != fuzztape.Applied {
			t.Fatalf("tape ran %+v, want one probe", res.Records)
		}
		runs = append(runs, r)
	}
	return runs
}

// differing returns the ops whose output differs between runs that
// kept to lockstep through them, and how many runs did through all.
func differing(runs []detRun) (diff []string, steady int) {
	var kept []detRun
	for _, r := range runs {
		if !r.fellBack[detOps[len(detOps)-1].name] {
			kept = append(kept, r)
		}
	}
	for _, op := range detOps {
		var cmp []detRun
		for _, r := range runs {
			if !r.fellBack[op.name] {
				cmp = append(cmp, r)
			}
		}
		for _, r := range cmp[min(1, len(cmp)):] {
			if r.out[op.name] != cmp[0].out[op.name] {
				diff = append(diff, op.name)
				break
			}
		}
	}
	return diff, len(kept)
}

// TestDeterministicRestore checks that machines restored with
// System.Deterministic from one tape see the same clock, the same
// random numbers and the same scheduling of racing processes, and
// checks that ordinary restores vary the clock and random numbers.
func TestDeterministicRestore(t *testing.T) {
	fix := baseFixture(t)
	data := detTape(1)
	const n = 3

	// A run that stays busy for a second of host time, as on a loaded
	// host, falls out of lockstep; run more to get a few that do not.
	det := execDet(t, fix, true, data, n)
	diff, steady := differing(det)
	for len(det) < 2*n && steady < n {
		det = append(det, execDet(t, fix, true, data, 1)...)
		diff, steady = differing(det)
	}
	if len(diff) > 0 {
		for _, r := range det {
			t.Logf("run (fell back %v):\n%s", r.fellBack, r)
		}
		t.Fatalf("deterministic machines from one tape differ in %v", diff)
	}
	t.Logf("%d of %d deterministic runs kept to lockstep", steady, len(det))
	if steady < 2 {
		t.Skipf("SKIP: only %d of %d runs kept to lockstep, too few to compare the race (a loaded host?)", steady, len(det))
	}

	other := execDet(t, fix, true, detTape(2), 1)
	if other[0].out["random"] == det[0].out["random"] {
		t.Errorf("seeds 1 and 2 gave the same random numbers:\n%s", det[0].out["random"])
	}

	// Ordinary machines can happen to schedule the race identically.
	nondet := execDet(t, fix, false, data, n)
	diff, _ = differing(nondet)
	for _, name := range []string{"clock", "random"} {
		if !slices.Contains(diff, name) {
			t.Errorf("without Deterministic, %s did not vary", name)
		}
	}
}

func TestDifferingRace(t *testing.T) {
	runs := []detRun{
		{out: map[string]string{"race": "12"}},
		{out: map[string]string{"race": "21"}},
	}
	if diff, steady := differing(runs); !slices.Equal(diff, []string{"race"}) || steady != 2 {
		t.Fatalf("differing = %v, %d, want [race], 2", diff, steady)
	}
	runs[1].fellBack = map[string]bool{"race": true}
	if diff, steady := differing(runs); len(diff) != 0 || steady != 1 {
		t.Fatalf("after fallback: differing = %v, %d, want [], 1", diff, steady)
	}
}

func (r detRun) String() string {
	var b strings.Builder
	for _, op := range detOps {
		fmt.Fprintf(&b, "%s: %s\n", op.name, r.out[op.name])
	}
	return b.String()
}

// TestFixtureSystem checks that a zero System restores with the
// fixture's: machines restored from a deterministic fixture with an
// empty Config read the same random numbers.
func TestFixtureSystem(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	fix, err := NewFixture(context.Background(), linux.Config{System: linux.SystemConfig{Deterministic: true, Seed: 5}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	read := func() string {
		return mustExec(t, fix.Init(t, linux.Config{}), "sh", "-c", detOps[1].script)
	}
	if a, b := read(), read(); a != b {
		t.Fatalf("restores of a deterministic fixture read different random numbers:\n%s\n%s", a, b)
	}
}
