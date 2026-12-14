package fixturepool_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmc/fuzztape"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

type mutantSpec struct {
	name      string
	axis      string
	seedDelta int64
	env       []string
	workDir   string
	dropHooks bool
	leakTmp   bool
	postReset func(ctx context.Context, vm *linux.Machine) error
}

// findTapeForAxis finds a deterministic 6-op tape whose first occurrence of
// targetAxis is at op index >= 2 (preceded by at least two unrelated ops), so
// shrinking genuinely eliminates prefix/suffix ops and reduces op count to 1.
func findTapeForAxis(t *testing.T, targetAxis string) []byte {
	t.Helper()
	for seed := uint64(1); seed < 10000; seed++ {
		tape := genDeterministicTapes(seed, 1)[0]
		seen := tapeOps(tape)
		if len(seen) < 5 {
			continue
		}
		firstIdx := slices.Index(seen, targetAxis)
		if firstIdx >= 2 {
			return tape
		}
	}
	t.Fatalf("failed to find a multi-op tape with %s at index >= 2", targetAxis)
	return nil
}

type lockstepPair struct {
	a *guestRunner
	b *guestRunner
}

// lockstepMachine builds a fuzztape.Machine that runs every op on Arm A
// (fresh Restore) and Arm B (mutated pooled Reset) in lockstep, failing
// immediately with the mismatching axis name when Arm A and Arm B diverge.
func lockstepMachine(ctx context.Context, fix *linuxtest.Fixture, mut mutantSpec) (fuzztape.Machine[*lockstepPair], func()) {
	sfsB := newSwappableFS()
	hooksB := &hookLog{dropHooks: mut.dropHooks}
	envB := defaultDiffEnv()
	if mut.env != nil {
		envB = mut.env
	}
	workDirB := "/root"
	if mut.workDir != "" {
		workDirB = mut.workDir
	}
	cfgB := diffConfig(diffFixtureSeed+mut.seedDelta, sfsB, hooksB, envB, workDirB)

	// Maintain one pooled VM for Arm B that gets Reset on every Init.
	var vmB *linux.Machine
	cleanup := func() {
		if vmB != nil {
			_ = vmB.Close()
			vmB = nil
		}
	}

	stepCompare := func(ft *fuzztape.T, p *lockstepPair, op, args, script string) {
		p.a.exec(ft, op, args, script)
		if mut.leakTmp && op == "tmpfs" {
			script = "printf leaked >/tmp/leaked_prev; " + script
		}
		p.b.exec(ft, op, args, script)
		for _, g := range []*guestRunner{p.a, p.b} {
			g.trace.FSEvents = g.sfs.events()
			g.trace.ProgEvents, g.trace.Fallbacks = g.hooks.snapshot()
		}
		axis, detail, _ := compareTraces(*p.a.trace, *p.b.trace)
		if axis != "" {
			ft.Fatalf("axis=%s: %s", axis, detail)
		}
	}

	m := fuzztape.Machine[*lockstepPair]{
		Name:   "Mutant_" + mut.name,
		MaxOps: 6,
		Init: func(ft *fuzztape.T) *lockstepPair {
			// Arm A: fresh Restore.
			sfsA := newSwappableFS()
			hooksA := &hookLog{}
			vmA, err := fix.Restore(diffConfig(diffFixtureSeed, sfsA, hooksA, defaultDiffEnv(), "/root"))
			if err != nil {
				ft.Fatalf("Restore A: %v", err)
			}
			ft.Cleanup(func() { _ = vmA.Close() })

			// Arm B: pooled Reset (with planted mutant fault).
			if vmB == nil {
				vmB, err = fix.Restore(cfgB)
				if err != nil {
					ft.Fatalf("Restore B: %v", err)
				}
			}
			if err := vmB.Reset(fix.Snapshot()); err != nil {
				ft.Fatalf("Reset B: %v", err)
			}
			sfsB.reset()
			hooksB.clearPrograms()
			if mut.postReset != nil {
				if err := mut.postReset(ctx, vmB); err != nil {
					ft.Fatalf("postReset %s: %v", mut.name, err)
				}
			}

			return &lockstepPair{
				a: &guestRunner{ctx: ctx, vm: vmA, sfs: sfsA, hooks: hooksA, trace: &diffTrace{}},
				b: &guestRunner{ctx: ctx, vm: vmB, sfs: sfsB, hooks: hooksB, trace: &diffTrace{}},
			}
		},
		Ops: diffOps(stepCompare),
	}
	return m, cleanup
}

// TestDiffPlantedLeakMutants runs a 5-axis planted-leak mutant battery
// (neg=fail), proving the differential harness catches every planted
// leak and shrinks each multi-op failing tape to a minimal counterexample.
func TestDiffPlantedLeakMutants(t *testing.T) {
	campaign(t)
	fix := newDiffFixture(t)

	mutants := []mutantSpec{
		{
			name:    "leaked_tmp_state",
			axis:    "tmpfs",
			leakTmp: true,
		},
		{
			name:      "drifted_rng_seed",
			axis:      "random",
			seedDelta: 1,
		},
		{
			name: "drifted_clock",
			axis: "clock",
			postReset: func(ctx context.Context, vm *linux.Machine) error {
				return vm.AdvanceClock(250 * time.Millisecond)
			},
		},
		{
			name:      "dropped_program_hook",
			axis:      "hook",
			dropHooks: true,
		},
		{
			name:    "stale_env_cwd",
			axis:    "envcwd",
			env:     []string{"FT_POOL=stale", "FT_MODE=diff"},
			workDir: "/tmp",
		},
	}

	for _, mut := range mutants {
		t.Run(mut.name, func(t *testing.T) {
			start := time.Now()
			origTape := findTapeForAxis(t, mut.axis)
			m, cleanup := lockstepMachine(t.Context(), fix, mut)
			defer cleanup()

			origRes := m.Exec(origTape)
			if origRes.Failure == nil {
				t.Fatalf("mutant %s was NOT caught (expected neg=fail)", mut.name)
			}
			wantTag := "axis=" + mut.axis
			if !strings.Contains(origRes.Failure.Message, wantTag) {
				t.Fatalf("mutant %s failed with %q, want %q", mut.name, origRes.Failure.Message, wantTag)
			}

			shrunk := m.Shrink(origTape, func(r fuzztape.Result) bool {
				return r.Failure != nil && strings.Contains(r.Failure.Message, wantTag)
			})
			shrunkRes := m.Exec(shrunk)
			if shrunkRes.Failure == nil || !strings.Contains(shrunkRes.Failure.Message, wantTag) {
				t.Fatalf("mutant %s shrunk tape failed to reproduce %q: %+v", mut.name, wantTag, shrunkRes.Failure)
			}
			if len(shrunk) >= len(origTape) {
				t.Errorf("mutant %s did not shrink bytes: orig=%d shrunk=%d", mut.name, len(origTape), len(shrunk))
			}
			if len(shrunkRes.Records) >= len(origRes.Records) || len(shrunkRes.Records) != 1 {
				t.Errorf("mutant %s did not shrink ops to 1: origOps=%d shrunkOps=%d",
					mut.name, len(origRes.Records), len(shrunkRes.Records))
			}

			t.Logf("mutant=%s axis=%s neg=fail CAUGHT & SHRUNK: bytes %d->%d ops %d->%d (%s) elapsed=%v",
				mut.name, mut.axis, len(origTape), len(shrunk),
				len(origRes.Records), len(shrunkRes.Records),
				shrunkRes.Records[0].Name, time.Since(start).Round(time.Millisecond))
		})
	}
}
