package linuxtest

import (
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/tmc/fuzztape"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// fixedTapes returns n tapes of size bytes, the same in every run.
func fixedTapes(n, size int) [][]byte {
	r := rand.New(rand.NewPCG(1, 2))
	tapes := make([][]byte, n)
	for i := range tapes {
		tapes[i] = make([]byte, size)
		for j := range tapes[i] {
			tapes[i][j] = byte(r.Uint32())
		}
	}
	return tapes
}

// throughput runs fixed cases of m end to end, one per iteration, and
// reports cases per second and the share of each exceptional outcome.
// Check the fixed batch twice before starting the timer.
func throughput[S any](b *testing.B, m fuzztape.Machine[S], init *time.Duration) {
	tapes := fixedTapes(64, 512)
	before := tapeExceptions(m, tapes)
	if after := tapeExceptions(m, tapes); !slices.Equal(before, after) {
		b.Fatalf("unstable tape outcomes: %v then %v", before, after)
	}
	if len(before) > 0 {
		b.Logf("fixed tape exceptions: %v", before)
	}
	if init != nil {
		*init = 0
	}
	i, failed, rejected, empty := 0, 0, 0, 0
	for b.Loop() {
		res := m.Exec(tapes[i%len(tapes)])
		if res.Failure != nil {
			failed++
		} else {
			switch tapeOutcome(res) {
			case "empty":
				empty++
			case "rejected":
				rejected++
			}
		}
		i++
	}
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "cases/s")
	b.ReportMetric(float64(failed)/float64(b.N), "failed/case")
	b.ReportMetric(float64(rejected)/float64(b.N), "rejected/case")
	b.ReportMetric(float64(empty)/float64(b.N), "empty/case")
}

// execMachine is a case of one restored machine and one program run in
// it. It adds the time spent in Init to *init.
func execMachine(fix *Fixture, init *time.Duration) fuzztape.Machine[*linux.Machine] {
	return fuzztape.Machine[*linux.Machine]{
		Name: "Exec",
		Init: func(t *fuzztape.T) *linux.Machine {
			start := time.Now()
			vm := fix.Init(t, linux.Config{})
			*init += time.Since(start)
			return vm
		},
		Ops: []fuzztape.Op[*linux.Machine]{
			fuzztape.NewOp("echo", fuzztape.IntRange(0, 99), func(t *fuzztape.T, vm *linux.Machine, n int) {
				mustExec(t, vm, "echo", "x")
			}),
		},
		MaxOps: 1,
	}
}

// BenchmarkFuzzThroughput measures fuzztape cases a second through a
// Fixture, end to end:
//
//   - exec: restore a machine and run one program in it.
//   - jq: one case of TestJQ, up to four documents through a shared
//     jq Pipe (LINUXTEST_JQ=1).
//   - sqlite: one case of TestSQLite in its delete mode, up to 16
//     changes, commits and power cuts (LINUXTEST_SQLITE=1).
func BenchmarkFuzzThroughput(b *testing.B) {
	b.Run("exec", func(b *testing.B) {
		var init time.Duration
		throughput(b, execMachine(baseFixture(b), &init), &init)
		b.ReportMetric(float64(init.Nanoseconds())/float64(b.N), "init-ns/case")
	})
	b.Run("jq", func(b *testing.B) {
		if os.Getenv("LINUXTEST_JQ") != "1" {
			b.Skip("set LINUXTEST_JQ=1")
		}
		p := jqFixture(b).Pipe(b, linux.Config{}, "/jq", "-c", "--unbuffered", ".")
		throughput(b, jqMachine(p, false), nil)
	})
	b.Run("sqlite", func(b *testing.B) {
		if os.Getenv("LINUXTEST_SQLITE") != "1" {
			b.Skip("set LINUXTEST_SQLITE=1")
		}
		fix := sqliteFixture(b)
		throughput(b, sqliteMachine(fix, sqliteModeNamed(b, "delete"), &sqliteStats{}, nil), nil)
	})
}
