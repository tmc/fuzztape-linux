package fixturepool_test

import (
	"context"
	"encoding/binary"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmc/fuzztape"
	"github.com/tmc/fuzztape-linux/exp/fixturepool"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

const (
	diffFixtureSeed = int64(42)
	diffReuseDepth  = 8
	diffPools       = 25 // M pools x K=8 sequential Resets = 200 differential runs
	diffTapeBytes   = 128

	// The pinned guest advances 20µs per monotonic read. Fresh and pooled
	// runs have differed by up to 13 reads. Allow 15, and log the largest
	// observed difference so a change in scheduling stays visible.
	clockStep            = 20 * time.Microsecond
	clockJitterTolerance = 15 * clockStep
)

// swappableFS forwards writable Mount operations to a replaceable
// *linuxtest.FS so a pooled VM can start each run with a clean host
// mount and event log without re-creating the VM.
type swappableFS struct {
	mu  sync.RWMutex
	cur *linuxtest.FS
}

func newSwappableFS() *swappableFS {
	return &swappableFS{cur: linuxtest.NewFS()}
}

func (s *swappableFS) reset() {
	s.mu.Lock()
	s.cur = linuxtest.NewFS()
	s.mu.Unlock()
}

func (s *swappableFS) get() *linuxtest.FS {
	s.mu.RLock()
	f := s.cur
	s.mu.RUnlock()
	return f
}

func (s *swappableFS) events() []string {
	evs := s.get().Events()
	out := make([]string, len(evs))
	for i, ev := range evs {
		out[i] = fmt.Sprintf("%s:%s:%s:%d:%v", ev.Op, ev.Name, ev.OldName, ev.Size, ev.Err)
	}
	return out
}

func (s *swappableFS) Open(name string) (fs.File, error)          { return s.get().Open(name) }
func (s *swappableFS) ReadDir(name string) ([]fs.DirEntry, error) { return s.get().ReadDir(name) }
func (s *swappableFS) ReadFile(name string) ([]byte, error)       { return s.get().ReadFile(name) }
func (s *swappableFS) Stat(name string) (fs.FileInfo, error)      { return s.get().Stat(name) }
func (s *swappableFS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	return s.get().WriteFile(name, data, perm)
}
func (s *swappableFS) Mkdir(name string, perm fs.FileMode) error { return s.get().Mkdir(name, perm) }
func (s *swappableFS) Remove(name string) error                  { return s.get().Remove(name) }
func (s *swappableFS) Rename(oldname, newname string) error      { return s.get().Rename(oldname, newname) }
func (s *swappableFS) Chmod(name string, mode fs.FileMode) error { return s.get().Chmod(name, mode) }
func (s *swappableFS) Chtimes(name string, atime, mtime time.Time) error {
	return s.get().Chtimes(name, atime, mtime)
}
func (s *swappableFS) Sync(name string) error { return s.get().Sync(name) }

// hookLog records host-side Program hook invocations and OnFallback
// notifications for a single run.
type hookLog struct {
	mu        sync.Mutex
	progs     []string
	fallbacks []string
	dropHooks bool
}

func (h *hookLog) clearPrograms() {
	h.mu.Lock()
	h.progs = nil
	// Keep fallbacks from restore, reset and warmup visible to the test.
	h.mu.Unlock()
}

func (h *hookLog) recordProg(entry string) {
	h.mu.Lock()
	if !h.dropHooks {
		h.progs = append(h.progs, entry)
	}
	h.mu.Unlock()
}

func (h *hookLog) recordFallback(what string) {
	h.mu.Lock()
	h.fallbacks = append(h.fallbacks, what)
	h.mu.Unlock()
}

func (h *hookLog) snapshot() (progs, fallbacks []string) {
	h.mu.Lock()
	progs = slices.Clone(h.progs)
	fallbacks = slices.Clone(h.fallbacks)
	h.mu.Unlock()
	return progs, fallbacks
}

// diffConfig builds a deterministic linux.Config with mount and host
// program hooks wired to sfs and hooks.
func diffConfig(seed int64, sfs *swappableFS, hooks *hookLog, env []string, workDir string) linux.Config {
	return linux.Config{
		System: linux.SystemConfig{
			Deterministic: true,
			Seed:          seed,
			OnFallback:    hooks.recordFallback,
		},
		Process: linux.ProcessConfig{
			Env:     env,
			WorkDir: workDir,
		},
		Mounts: []linux.Mount{
			{Path: "/hookfs", FS: sfs, Uncached: true},
		},
		Programs: []linux.Program{
			{
				Path: "/usr/local/bin/hook",
				Run: func(_ context.Context, p *linux.Process) int {
					args := p.Args()
					var tail []string
					if len(args) > 1 {
						tail = args[1:]
					}
					entry := fmt.Sprintf("prog:%s", strings.Join(tail, ","))
					hooks.recordProg(entry)
					_, _ = fmt.Fprintf(p.Stdout(), "ok:%s\n", strings.Join(tail, ","))
					return 0
				},
			},
		},
	}
}

func defaultDiffEnv() []string {
	return []string{"FT_POOL=clean", "FT_MODE=diff"}
}

// newDiffFixture boots a single deterministic fixture shared by the
// differential tests.
func newDiffFixture(t *testing.T) *linuxtest.Fixture {
	t.Helper()
	fix, err := linuxtest.NewFixture(t.Context(), linux.Config{
		System: linux.SystemConfig{
			Deterministic: true,
			Seed:          diffFixtureSeed,
		},
	}, nil)
	if err != nil {
		t.Fatalf("NewFixture: %v", err)
	}
	t.Cleanup(func() {
		if err := fix.Close(); err != nil {
			t.Errorf("Fixture.Close: %v", err)
		}
	})
	return fix
}

type stepTrace struct {
	Op       string
	Args     string
	Out      string
	ExitCode int
}

type diffTrace struct {
	Steps      []stepTrace
	FSEvents   []string
	ProgEvents []string
	Fallbacks  []string
	Failure    string
}

type guestRunner struct {
	ctx   context.Context
	vm    *linux.Machine
	sfs   *swappableFS
	hooks *hookLog
	trace *diffTrace
}

func (g *guestRunner) exec(t *fuzztape.T, op, args, script string) {
	if op == "clock" {
		ms, err := strconv.Atoi(args)
		if err != nil {
			t.Fatalf("clock milliseconds: %v", err)
		}
		if ms > 0 {
			if err := g.vm.AdvanceClock(time.Duration(ms) * time.Millisecond); err != nil {
				t.Fatalf("advance clock: %v", err)
			}
		}
	}
	res, err := g.vm.Exec(g.ctx, "sh", "-c", script)
	if err != nil {
		g.trace.Steps = append(g.trace.Steps, stepTrace{
			Op:       op,
			Args:     args,
			Out:      fmt.Sprintf("exec: %v", err),
			ExitCode: -1,
		})
		return
	}
	g.trace.Steps = append(g.trace.Steps, stepTrace{
		Op:       op,
		Args:     args,
		Out:      res.Stdout + res.Stderr,
		ExitCode: res.ExitCode,
	})
}

// Run guest commands sequentially. Concurrent pipeline processes can
// consume different numbers of virtual clock ticks before the next sample.
func diffOps[S any](run func(*fuzztape.T, S, string, string, string)) []fuzztape.Op[S] {
	return []fuzztape.Op[S]{
		{
			Name: "clock",
			Apply: func(t *fuzztape.T, g S) {
				ms := t.IntN(250)
				t.RecordArgs(strconv.Itoa(ms))
				run(t, g, "clock", strconv.Itoa(ms),
					`grep 'now at' /proc/timer_list && adjtimex >/tmp/ft-time && grep tv_ /tmp/ft-time`)
			},
		},
		{
			Name: "random",
			Apply: func(t *fuzztape.T, g S) {
				n := 8 + t.IntN(9) // 8..16 bytes
				t.RecordArgs(strconv.Itoa(n))
				run(t, g, "random", strconv.Itoa(n),
					fmt.Sprintf(`od -An -tx1 -N %d /dev/urandom && cat /proc/sys/kernel/random/uuid`, n))
			},
		},
		{
			Name: "hook",
			Apply: func(t *fuzztape.T, g S) {
				slot := t.IntN(4)
				tag := t.IntN(1000)
				t.RecordArgs(fmt.Sprintf("%d,%d", slot, tag))
				script := fmt.Sprintf(
					`/usr/local/bin/hook %d %d && printf '%d' >/hookfs/f-%d && sync /hookfs/f-%d && cat /hookfs/f-%d`,
					slot, tag, tag, slot, slot, slot,
				)
				run(t, g, "hook", fmt.Sprintf("%d,%d", slot, tag), script)
			},
		},
		{
			Name: "tmpfs",
			Apply: func(t *fuzztape.T, g S) {
				slot := t.IntN(4)
				val := t.IntN(1000)
				t.RecordArgs(fmt.Sprintf("%d,%d", slot, val))
				script := fmt.Sprintf(
					`printf 'pid=%%s\n' "$$" && ls -A /tmp && printf '%d\n' >>/tmp/ft-%d && ls -A /tmp && cat /tmp/ft-%d`,
					val, slot, slot,
				)
				run(t, g, "tmpfs", fmt.Sprintf("%d,%d", slot, val), script)
			},
		},
		{
			Name: "envcwd",
			Apply: func(t *fuzztape.T, g S) {
				run(t, g, "envcwd", "", `pwd && printf 'FT_MODE=%s\nFT_POOL=%s\n' "$FT_MODE" "$FT_POOL"`)
			},
		},
	}
}

// execTapeOnVM executes a fuzztape byte slice against an already-prepared VM.
func execTapeOnVM(ctx context.Context, vm *linux.Machine, sfs *swappableFS, hooks *hookLog, tape []byte) diffTrace {
	sfs.reset()
	hooks.clearPrograms()
	var tr diffTrace
	m := fuzztape.Machine[*guestRunner]{
		Name:   "PoolDiff",
		MaxOps: 6,
		Init: func(*fuzztape.T) *guestRunner {
			return &guestRunner{ctx: ctx, vm: vm, sfs: sfs, hooks: hooks, trace: &tr}
		},
		Ops: diffOps(func(t *fuzztape.T, g *guestRunner, op, args, script string) {
			g.exec(t, op, args, script)
		}),
	}
	res := m.Exec(tape)
	if res.Failure != nil {
		tr.Failure = res.Failure.Message
	}
	tr.FSEvents = sfs.events()
	tr.ProgEvents, tr.Fallbacks = hooks.snapshot()
	return tr
}

// execFresh runs tape on a freshly restored VM (Arm A).
func execFresh(t *testing.T, fix *linuxtest.Fixture, tape []byte) diffTrace {
	t.Helper()
	sfs := newSwappableFS()
	hooks := &hookLog{}
	cfg := diffConfig(diffFixtureSeed, sfs, hooks, defaultDiffEnv(), "/root")
	vm, err := fix.Restore(cfg)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	defer func() {
		if err := vm.Close(); err != nil {
			t.Errorf("fresh vm.Close: %v", err)
		}
	}()
	return execTapeOnVM(t.Context(), vm, sfs, hooks, tape)
}

func parseClockOutput(out string) (monoNs, realNs int64, ok bool) {
	var haveMono, haveSec, haveUsec bool
	var tvSec, tvUsec int64
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "now at ") && strings.HasSuffix(line, " nsecs"):
			if haveMono {
				return 0, 0, false
			}
			raw := strings.TrimSuffix(strings.TrimPrefix(line, "now at "), " nsecs")
			v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
			if err != nil {
				return 0, 0, false
			}
			monoNs, haveMono = v, true
		case strings.HasPrefix(line, "time.tv_sec:"):
			if haveSec {
				return 0, 0, false
			}
			raw := strings.TrimPrefix(line, "time.tv_sec:")
			v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
			if err != nil {
				return 0, 0, false
			}
			tvSec, haveSec = v, true
		case strings.HasPrefix(line, "time.tv_usec:"):
			if haveUsec {
				return 0, 0, false
			}
			raw := strings.TrimPrefix(line, "time.tv_usec:")
			v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
			if err != nil {
				return 0, 0, false
			}
			tvUsec, haveUsec = v, true
		default:
			return 0, 0, false
		}
	}
	if !haveMono || !haveSec || !haveUsec || monoNs < 0 ||
		tvSec < 0 || tvSec > (1<<63-1)/int64(time.Second)-1 ||
		tvUsec < 0 || tvUsec >= 1_000_000 {
		return 0, 0, false
	}
	return monoNs, tvSec*int64(time.Second) + tvUsec*int64(time.Microsecond), true
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// Compare both clocks, even when the two commands printed identical output.
// Two malformed readings must never count as a match.
func compareClockStep(sa, sb stepTrace) (delta time.Duration, mismatch bool) {
	if sa.ExitCode != 0 {
		return 0, true
	}
	if sa.Op != sb.Op || sa.Args != sb.Args || sa.ExitCode != sb.ExitCode {
		return 0, true
	}
	monoA, realA, okA := parseClockOutput(sa.Out)
	monoB, realB, okB := parseClockOutput(sb.Out)
	if !okA || !okB {
		return 0, true
	}
	mono := time.Duration(absInt64(monoA - monoB))
	wall := time.Duration(absInt64(realA - realB))
	d := max(mono, wall)
	return d, d > clockJitterTolerance || mono%clockStep != 0 || wall%clockStep != 0
}

func compareTraces(a, b diffTrace) (axis, detail string, maxClockDelta time.Duration) {
	if a.Failure != "" || b.Failure != "" {
		return "failure", fmt.Sprintf("fresh=%q pooled=%q", a.Failure, b.Failure), 0
	}
	if len(a.Fallbacks)+len(b.Fallbacks) != 0 {
		return "fallback", fmt.Sprintf("fresh=%v pooled=%v", a.Fallbacks, b.Fallbacks), 0
	}
	if len(a.Steps) == 0 || len(a.Steps) != len(b.Steps) {
		return "steps", fmt.Sprintf("fresh=%d pooled=%d", len(a.Steps), len(b.Steps)), 0
	}
	for i := range a.Steps {
		sa, sb := a.Steps[i], b.Steps[i]
		if sa.ExitCode != 0 || sb.ExitCode != 0 {
			return "exit", fmt.Sprintf("step %d: fresh=%+v pooled=%+v", i, sa, sb), maxClockDelta
		}
		if sa.Op == "clock" && sb.Op == "clock" {
			delta, mismatch := compareClockStep(sa, sb)
			if delta > maxClockDelta {
				maxClockDelta = delta
			}
			if mismatch {
				return sa.Op, fmt.Sprintf("step %d (%s args=%s delta=%v): fresh=(exit=%d out=%q) pooled=(exit=%d out=%q)",
					i, sa.Op, sa.Args, delta, sa.ExitCode, sa.Out, sb.ExitCode, sb.Out), maxClockDelta
			}
			continue
		}
		if sa != sb {
			return sa.Op, fmt.Sprintf("step %d (%s args=%s): fresh=(exit=%d out=%q) pooled=(exit=%d out=%q)",
				i, sa.Op, sa.Args, sa.ExitCode, sa.Out, sb.ExitCode, sb.Out), maxClockDelta
		}
	}
	if !slices.Equal(a.ProgEvents, b.ProgEvents) {
		return "hook", fmt.Sprintf("prog events: fresh=%v pooled=%v", a.ProgEvents, b.ProgEvents), maxClockDelta
	}
	if !slices.Equal(a.FSEvents, b.FSEvents) {
		return "hook", fmt.Sprintf("fs events: fresh=%v pooled=%v", a.FSEvents, b.FSEvents), maxClockDelta
	}
	return "", "", maxClockDelta
}

// genDeterministicTapes produces n deterministic tapes of length diffTapeBytes
// from a fixed PCG seed so the differential batch is reproducible.
func genDeterministicTapes(seed uint64, n int) [][]byte {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	tapes := make([][]byte, n)
	for i := range n {
		buf := make([]byte, diffTapeBytes)
		for off := 0; off < len(buf); off += 8 {
			binary.LittleEndian.PutUint64(buf[off:], rng.Uint64())
		}
		tapes[i] = buf
	}
	return tapes
}

func campaign(t *testing.T) {
	t.Helper()
	if os.Getenv("LINUXTEST_POOL_CAMPAIGN") != "1" {
		t.Skip("set LINUXTEST_POOL_CAMPAIGN=1 for the full pool comparison")
	}
}

func tapeOps(tape []byte) []string {
	var seen []string
	dry := fuzztape.Machine[struct{}]{
		MaxOps: 6,
		Init:   func(*fuzztape.T) struct{} { return struct{}{} },
		Ops: diffOps(func(_ *fuzztape.T, _ struct{}, op, args, script string) {
			seen = append(seen, op)
		}),
	}
	if dry.Exec(tape).Failure != nil {
		return nil
	}
	return seen
}

// Sample the clock immediately after each reset. Later readings include
// time consumed by intervening guest commands and host callbacks. The
// full campaign below also compares those readings.
func TestResetParity(t *testing.T) {
	var tapes [][]byte
	for _, tape := range genDeterministicTapes(0xD1FF0002, 256) {
		ops := tapeOps(tape)
		if len(ops) == 6 && ops[0] == "clock" && !slices.Contains(ops[1:], "clock") {
			tapes = append(tapes, tape)
			if len(tapes) == diffReuseDepth {
				break
			}
		}
	}
	if len(tapes) != diffReuseDepth {
		t.Fatalf("found %d clock-first tapes, want %d", len(tapes), diffReuseDepth)
	}
	compareResets(t, tapes)
}

// TestDiffNullControl is the A-vs-A null control: two independent fresh
// Fixture.Restore executions on identical tapes must produce 0 mismatches.
func TestDiffNullControl(t *testing.T) {
	campaign(t)
	fix := newDiffFixture(t)
	const n = 20
	tapes := genDeterministicTapes(0xA11C001, n)

	start := time.Now()
	var mismatches, fallbacks int
	var maxClockDelta time.Duration
	for i, tape := range tapes {
		trA1 := execFresh(t, fix, tape)
		trA2 := execFresh(t, fix, tape)
		fallbacks += len(trA1.Fallbacks) + len(trA2.Fallbacks)
		axis, detail, delta := compareTraces(trA1, trA2)
		if delta > maxClockDelta {
			maxClockDelta = delta
		}
		if axis != "" {
			mismatches++
			t.Errorf("null control tape %d mismatch on %s: %s", i, axis, detail)
		}
	}
	t.Logf("A-vs-A null control: N=%d mismatches=%d fallbacks=%d maxClockDelta=%v elapsed=%v",
		n, mismatches, fallbacks, maxClockDelta, time.Since(start).Round(time.Millisecond))
}

// TestDiffFreshVsPoolReset compares Arm A (fresh Fixture.Restore per case)
// against Arm B (pooled Reset VM at multi-reuse depth K=8) across M pools
// (M x K total differential comparisons).
func TestDiffFreshVsPoolReset(t *testing.T) {
	campaign(t)
	compareResets(t, genDeterministicTapes(0xD1FF0002, diffPools*diffReuseDepth))
}

func compareResets(t *testing.T, tapes [][]byte) {
	fix := newDiffFixture(t)
	total := len(tapes)
	pools := total / diffReuseDepth

	start := time.Now()
	var mismatches, fallbacks, totalOps int
	var maxClockDelta time.Duration
	opCounts := make(map[string]int, 5)
	for m := range pools {
		sfsB := newSwappableFS()
		hooksB := &hookLog{}
		cfgB := diffConfig(diffFixtureSeed, sfsB, hooksB, defaultDiffEnv(), "/root")
		pool, err := fixturepool.New(fix, cfgB, 1)
		if err != nil {
			t.Fatalf("pool %d: New: %v", m, err)
		}

		// Warmup/contaminator run so the pool slot holds a live, dirty VM
		// and every measured run k=1..K exercises a genuine vm.Reset.
		var pooledVM *linux.Machine
		err = pool.Run(t.Context(), func(vm *linux.Machine) error {
			pooledVM = vm
			if err := vm.AdvanceClock(500 * time.Millisecond); err != nil {
				return err
			}
			res, err := vm.Exec(t.Context(), "sh", "-c",
				`touch /tmp/dirty-warmup && head -c 32 /dev/urandom >/dev/null && /usr/local/bin/hook 9 999 >/dev/null`)
			if err == nil && res.ExitCode != 0 {
				return fmt.Errorf("warmup: %+v", res)
			}
			return err
		})
		if err != nil {
			pool.Close()
			t.Fatalf("pool %d warmup: %v", m, err)
		}

		for k := range diffReuseDepth {
			idx := m*diffReuseDepth + k
			tape := tapes[idx]

			// Arm A: fresh Fixture.Restore.
			trA := execFresh(t, fix, tape)

			// Arm B: pooled Reset at reuse depth k+1.
			var trB diffTrace
			err := pool.Run(t.Context(), func(vm *linux.Machine) error {
				if vm != pooledVM {
					return fmt.Errorf("pool %d depth %d: expected reused VM %p, got %p", m, k+1, pooledVM, vm)
				}
				trB = execTapeOnVM(t.Context(), vm, sfsB, hooksB, tape)
				return nil
			})
			if err != nil {
				pool.Close()
				t.Fatalf("pool %d depth %d: Run: %v", m, k+1, err)
			}

			totalOps += len(trA.Steps)
			for _, st := range trA.Steps {
				opCounts[st.Op]++
			}
			fallbacks += len(trA.Fallbacks) + len(trB.Fallbacks)
			axis, detail, delta := compareTraces(trA, trB)
			if delta > maxClockDelta {
				maxClockDelta = delta
			}
			if axis != "" {
				mismatches++
				t.Errorf("pool %d depth %d (tape %d) mismatch on %s: %s", m, k+1, idx, axis, detail)
			}
		}
		if err := pool.Close(); err != nil {
			t.Errorf("pool %d Close: %v", m, err)
		}
	}

	for _, op := range []string{"clock", "random", "hook", "tmpfs", "envcwd"} {
		if opCounts[op] == 0 {
			t.Errorf("op %q was never exercised", op)
		}
	}
	elapsed := time.Since(start).Round(time.Millisecond)
	t.Logf("Fresh-vs-PoolReset: M=%d K=%d total=%d totalOps=%d opCounts=%v mismatches=%d fallbacks=%d maxClockDelta=%v clockTol=%v elapsed=%v",
		pools, diffReuseDepth, total, totalOps, opCounts, mismatches, fallbacks, maxClockDelta, clockJitterTolerance, elapsed)
}

func TestClockComparison(t *testing.T) {
	reading := func(ns, us int) stepTrace {
		return stepTrace{Op: "clock", Out: fmt.Sprintf("now at %d nsecs\ntime.tv_sec: 1\ntime.tv_usec: %d\n", ns, us)}
	}
	base := reading(0, 0)
	bad := stepTrace{Op: "clock", Out: "no clock"}
	for _, tt := range []struct {
		name     string
		a, b     stepTrace
		mismatch bool
	}{
		{"same", base, base, false},
		{"limit", base, reading(300000, 300), false},
		{"monotonic", reading(320000, 0), base, true},
		{"fractional monotonic step", reading(1, 300), base, true},
		{"fractional wall step", reading(300000, 1), base, true},
		{"wall", base, reading(0, 320), true},
		{"malformed", bad, bad, true},
		{"invalid usec", reading(0, 1000000), reading(0, 1000000), true},
	} {
		if _, got := compareClockStep(tt.a, tt.b); got != tt.mismatch {
			t.Errorf("%s: mismatch=%v, want %v", tt.name, got, tt.mismatch)
		}
	}
}

func TestInvalidComparison(t *testing.T) {
	step := stepTrace{Op: "envcwd"}
	for _, tt := range []struct {
		axis  string
		trace diffTrace
	}{
		{"failure", diffTrace{Failure: "failed"}},
		{"fallback", diffTrace{Steps: []stepTrace{step}, Fallbacks: []string{"timeout"}}},
		{"steps", diffTrace{}},
		{"exit", diffTrace{Steps: []stepTrace{{Op: "envcwd", ExitCode: 1}}}},
	} {
		if got, _, _ := compareTraces(tt.trace, tt.trace); got != tt.axis {
			t.Errorf("identical invalid traces: got %q, want %q", got, tt.axis)
		}
	}
}
