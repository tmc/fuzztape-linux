package linuxtest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/tmc/fuzztape"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// childEnv names the test a child process of this test binary runs.
const childEnv = "LINUXTEST_CHILD"

// isChild reports whether this process was started by runChild to run
// the named test.
func isChild(name string) bool { return os.Getenv(childEnv) == name }

// runChild runs the named test of this test binary in a fresh process,
// in an empty directory, so that a Machine.Run expected to fail saves
// its shrunk input there and not in the package's testdata. It returns
// the output, whether the child failed, and the saved inputs of the
// Machine named target, read back as fuzz corpus files.
func runChild(t *testing.T, name, target string, env ...string) (out string, failed bool, seeds [][]byte) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.v", "-test.count=1")
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), childEnv+"="+name), env...)
	b, err := cmd.CombinedOutput()
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		t.Fatalf("run child: %v", err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "testdata", "fuzz", target, "*"))
	for _, f := range files {
		seeds = append(seeds, readSeed(t, f))
	}
	return string(b), err != nil, seeds
}

// readSeed decodes a fuzz corpus file holding one []byte.
func readSeed(t *testing.T, file string) []byte {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 || lines[0] != "go test fuzz v1" {
		t.Fatalf("%s: not a one-value corpus file: %q", file, raw)
	}
	s, err := strconv.Unquote(strings.TrimSuffix(strings.TrimPrefix(lines[1], "[]byte("), ")"))
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return []byte(s)
}

// checkFinds runs the named child test, which runs a Machine expected
// to fail, and checks that it failed in a way the test looks for, that
// it shrank to at most the ops that failure needs, and that the shrunk
// input fails m the same way 10 times out of 10. maxOps returns that
// bound for a failure, and false for a failure the test does not look
// for. checkFinds returns the shrunk input's result and the input.
func checkFinds[S any](t *testing.T, name string, m fuzztape.Machine[S], maxOps func(failure error) (int, bool), env ...string) (fuzztape.Result, []byte) {
	t.Helper()
	out, failed, seeds := runChild(t, name, m.Name, env...)
	if !failed || len(seeds) != 1 {
		t.Fatalf("child failed=%v with %d saved inputs, want a failure and one input; output:\n%s", failed, len(seeds), out)
	}
	if !strings.Contains(out, "fuzztape: shrunk failing input") {
		t.Fatalf("child did not shrink; output:\n%s", out)
	}
	first := m.Exec(seeds[0])
	if first.Failure == nil {
		t.Fatalf("shrunk input %x passes here; child output:\n%s", seeds[0], out)
	}
	max, ok := maxOps(first.Failure)
	if !ok {
		t.Fatalf("shrunk input fails with %v, not a failure the test looks for: %v\ninput %x\nchild:\n%s", first.Failure, first.Records, seeds[0], out)
	}
	if n := len(first.Records); n > max {
		t.Errorf("shrunk input has %d ops, want at most %d for %v: %v\ninput %x\nchild:\n%s", n, max, first.Failure, first.Records, seeds[0], out)
	}
	want := first.Failure.Error()
	for i := 1; i < 10; i++ {
		if r := m.Exec(seeds[0]); r.Failure == nil || r.Failure.Error() != want {
			t.Fatalf("replay %d: %v, want %q", i+1, r.Failure, want)
		}
	}
	t.Logf("shrunk to %d ops %v, replayed 10/10: %s", len(first.Records), first.Records, want)
	return first, seeds[0]
}

// ops returns a bound of n ops for checkFinds, for any failure.
func ops(n int) func(error) (int, bool) {
	return func(error) (int, bool) { return n, true }
}

// mustExec runs a program in vm and fails t on an error or a non-zero
// exit.
func mustExec(t TB, vm *linux.Machine, args ...string) string {
	res, err := vm.Exec(context.Background(), args[0], args[1:]...)
	if err != nil {
		t.Fatalf("%q: %v", args, err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("%q: exit %d: %s", args, res.ExitCode, res.Stderr)
	}
	return res.Stdout
}

// iters is how many cases a passing Machine runs: LINUXTEST_ITERS, or
// def.
func iters(def int) int {
	if n, err := strconv.Atoi(os.Getenv("LINUXTEST_ITERS")); err == nil {
		return n
	}
	return def
}
