package linuxtest

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// monotonic returns the guest's monotonic clock in nanoseconds.
func monotonic(t *testing.T, vm *linux.Machine) int64 {
	t.Helper()
	out := mustExec(t, vm, "grep", "now at", "/proc/timer_list")
	f := strings.Fields(out)
	if len(f) < 3 {
		t.Fatalf("timer_list: %q", out)
	}
	ns, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil {
		t.Fatalf("timer_list: %q: %v", out, err)
	}
	return ns
}

// TestAdvanceClock checks that AdvanceClock has moved a deterministic
// machine's clock by the time it returns, by the same amount in two
// machines.
func TestAdvanceClock(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	fix, err := NewFixture(t.Context(), linux.Config{System: linux.SystemConfig{Deterministic: true, Seed: 1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for range 2 {
		vm := fix.Init(t, linux.Config{})
		if err := vm.AdvanceClock(10e9); err != nil {
			t.Fatal(err)
		}
		got = append(got, monotonic(t, vm))
	}
	still := monotonic(t, fix.Init(t, linux.Config{}))
	if got[0] != got[1] {
		t.Errorf("clocks after AdvanceClock(10s) differ: %d and %d ns", got[0], got[1])
	}
	if d := got[0] - still; d < 10e9 {
		t.Errorf("AdvanceClock(10s) moved the clock %d ns", d)
	}
}

// TestStepLimit checks that a program that never ends stops the machine
// at Limits.StepLimit, which fails the test case as a hang without a
// wall-clock timeout.
func TestStepLimit(t *testing.T) {
	vm := baseFixture(t).Init(t, linux.Config{Limits: linux.Limits{StepLimit: 10_000_000}})
	_, err := vm.Exec(t.Context(), "sh", "-c", "while :; do :; done")
	if !errors.Is(err, linux.ErrStepLimit) {
		t.Fatalf("Exec of an endless loop: %v, want ErrStepLimit", err)
	}
	if got := vm.Steps(); got != 10_000_000 {
		t.Errorf("machine stopped after %d steps, want 10000000", got)
	}
}
