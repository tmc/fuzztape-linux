package linuxtest

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"syscall"
	"testing"

	"github.com/tmc/fuzztape"
)

type tapeReceipt struct {
	index   int
	sum     [sha256.Size]byte
	outcome string
}

func (f tapeReceipt) String() string {
	return fmt.Sprintf("%d@%x %s", f.index, f.sum[:8], f.outcome)
}

// tapeOutcome returns the empty string for a successful case with applied work.
func tapeOutcome(r fuzztape.Result) string {
	switch {
	case r.Failure != nil:
		return r.Failure.Error()
	case len(r.Records) == 0:
		return "empty"
	case slices.ContainsFunc(r.Records, func(rec fuzztape.Record) bool { return rec.Outcome == fuzztape.Applied }):
		return ""
	default:
		return "rejected"
	}
}

// tapeExceptions replays a fixed batch outside the timed loop. Omit a
// case only if it applied at least one op and reported no failure.
func tapeExceptions[S any](m fuzztape.Machine[S], tapes [][]byte) []tapeReceipt {
	var out []tapeReceipt
	for i, tape := range tapes {
		r := m.Exec(tape)
		outcome := tapeOutcome(r)
		if outcome == "" {
			continue
		}
		out = append(out, tapeReceipt{i, sha256.Sum256(tape), outcome})
	}
	return out
}

func TestTapeReceipt(t *testing.T) {
	tapes := fixedTapes(16, 512)
	// Each tape names a log segment. Move a write fault from one
	// segment to another without changing failed/case.
	run := func(i int, fault error) []tapeReceipt {
		bad := fuzztape.New(tapes[i]).Uint64()
		m := fuzztape.Machine[uint64]{
			Name: "WriteSegment",
			Init: func(t *fuzztape.T) uint64 { return t.Uint64() },
			Ops: []fuzztape.Op[uint64]{
				{Name: "write", Apply: func(t *fuzztape.T, segment uint64) {
					fs := NewFS()
					fs.Fail(OpWrite, fmt.Sprintf("wal-%016x", bad), fault)
					if err := fs.WriteFile(fmt.Sprintf("wal-%016x", segment), []byte("a=1\n"), 0644); err != nil {
						t.Fatalf("write: %v", err)
					}
				}},
			},
			MaxOps: 1,
		}
		return tapeExceptions(m, tapes)
	}
	a, b := run(4, syscall.EIO), run(6, syscall.EIO)
	if len(a) != 1 || len(b) != 1 || a[0].index != 4 || b[0].index != 6 {
		t.Fatalf("failures %v and %v, want tapes 4 and 6", a, b)
	}
	t.Logf("both failed 1/%d, A %v, B %v", len(tapes), a, b)
	if replay := run(4, syscall.EIO); !slices.Equal(a, replay) {
		t.Fatalf("replay %v, want %v", replay, a)
	}
	full := run(4, syscall.ENOSPC)
	if len(full) != 1 || full[0].index != 4 || full[0].sum != a[0].sum || full[0].outcome == a[0].outcome {
		t.Errorf("same tape, different write fault: %v and %v", a, full)
	}
	t.Logf("same tape, disk full: %v", full)
	tapes[4][511] ^= 1
	if changed := run(4, syscall.EIO); len(changed) != 1 || changed[0].index != 4 || changed[0].sum == a[0].sum {
		t.Fatalf("changed tape at same index: %v, want a new identity for tape 4", changed)
	}
}

func TestTapeReceiptOutcomes(t *testing.T) {
	m := fuzztape.Machine[int]{
		Name: "Read",
		Init: func(t *fuzztape.T) int { return 0 },
		Ops: []fuzztape.Op[int]{{Name: "read", Apply: func(t *fuzztape.T, _ int) {
			t.Rejectf("unavailable")
		}}},
		MaxOps: 1,
	}
	tapes := fixedTapes(1, 512)
	m.Ops[0].When = func(int) bool { return false }
	empty := tapeExceptions(m, tapes)
	m.Ops[0].When = nil
	rejected := tapeExceptions(m, tapes)
	m.Ops[0].Apply = func(*fuzztape.T, int) {}
	applied := tapeExceptions(m, tapes)
	if len(empty) != 1 || empty[0].outcome != "empty" || len(rejected) != 1 || rejected[0].outcome != "rejected" || len(applied) != 0 {
		t.Errorf("empty %v rejected %v applied %v", empty, rejected, applied)
	}
	t.Logf("empty %v rejected %v applied %v", empty, rejected, applied)

	// A failed check takes precedence over an applied record.
	m.Check = func(t *fuzztape.T, _ int) { t.Fatalf("bad read") }
	if got := tapeExceptions(m, tapes); len(got) != 1 || got[0].outcome != "check (op 0): bad read" {
		t.Errorf("failed check: %v", got)
	}
}
