package linuxtest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

var (
	baseOnce sync.Once
	baseFix  *Fixture
	baseErr  error
)

// baseFixture saves a machine of the base system, as booted.
func baseFixture(t TB) *Fixture {
	if st, ok := t.(testing.TB); ok && testing.Short() {
		st.Skip("skipping guest test in -short mode")
	}
	baseOnce.Do(func() { baseFix, baseErr = NewFixture(context.Background(), linux.Config{}, nil) })
	if baseErr != nil {
		t.Fatalf("%v", baseErr)
	}
	return baseFix
}

// newTestPipe returns a Pipe running args in a machine of its own.
func newTestPipe(t *testing.T, args ...string) *Pipe {
	return baseFixture(t).Pipe(t, linux.Config{}, args...)
}

func TestFixturePipe(t *testing.T) {
	fix := baseFixture(t)
	var p *Pipe
	t.Run("case", func(t *testing.T) {
		p = fix.Pipe(t, linux.Config{}, "cat")
		mustCall(t, p, "a", "a")
	})
	p.mu.Lock()
	running := p.proc != nil
	p.mu.Unlock()
	if running {
		t.Error("program still running after the test that started it ended")
	}
}

// mustCall calls p and fails t unless the answer is want.
func mustCall(t *testing.T, p *Pipe, req, want string) {
	t.Helper()
	got, err := p.Call(context.Background(), []byte(req))
	if err != nil {
		t.Fatalf("Call(%q): %v", req, err)
	}
	if string(got) != want {
		t.Fatalf("Call(%q) = %q, want %q", req, got, want)
	}
}

func TestPipe(t *testing.T) {
	p := newTestPipe(t, "cat")
	for _, req := range []string{"a", "", "a longer line"} {
		mustCall(t, p, req, req)
	}
	if n := p.Starts(); n != 1 {
		t.Errorf("Starts() = %d, want 1", n)
	}
	if _, err := p.Call(context.Background(), []byte("two\nlines")); err == nil {
		t.Error("Call with a newline in the request succeeded")
	}
}

func TestPipeRestartsAfterExit(t *testing.T) {
	p := newTestPipe(t, "sh", "-c", `read l; echo "$l"; read l; echo bye >&2; exit 3`)
	mustCall(t, p, "a", "a")
	_, err := p.Call(context.Background(), []byte("b"))
	var exit *linux.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || !strings.Contains(err.Error(), "bye") {
		t.Fatalf("Call after the program exits: %v, want exit status 3 with its error output", err)
	}
	mustCall(t, p, "c", "c")
	if n := p.Starts(); n != 2 {
		t.Errorf("Starts() = %d, want 2", n)
	}
}

func TestPipeTimeout(t *testing.T) {
	p := newTestPipe(t, "sh", "-c", `read l; sleep 100`)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := p.Call(ctx, []byte("a")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Call to a program that never answers: %v, want %v", err, context.DeadlineExceeded)
	}
	// The hung program was killed; a new one is started and hangs too.
	ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := p.Call(ctx, []byte("a")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second Call: %v, want %v", err, context.DeadlineExceeded)
	}
	if n := p.Starts(); n != 2 {
		t.Errorf("Starts() = %d, want 2", n)
	}
}

func TestPipeKill(t *testing.T) {
	p := newTestPipe(t, "cat")
	mustCall(t, p, "a", "a")
	p.Kill()
	mustCall(t, p, "b", "b")
	if n := p.Starts(); n != 2 {
		t.Errorf("Starts() = %d, want 2", n)
	}
}

func TestPipeUnrequestedOutput(t *testing.T) {
	p := newTestPipe(t, "sh", "-c", `read l; echo "$l"; echo extra; cat`)
	mustCall(t, p, "a", "a")
	waitForExtraLine(t, p)
	if _, err := p.Call(context.Background(), []byte("b")); err == nil || !strings.Contains(err.Error(), "unrequested") {
		t.Fatalf("Call after unrequested output: %v, want an unrequested-output error", err)
	}
	mustCall(t, p, "c", "c")
}

// TestPipeExtraLine documents the limit of a line protocol. Force
// the second answer to arrive after the next request by reading that
// request before writing either of the remaining lines.
func TestPipeExtraLine(t *testing.T) {
	p := newTestPipe(t, "sh", "-c", `read a; echo "$a"; read b; echo extra; echo "$b"; cat`)
	mustCall(t, p, "one", "one")
	mustCall(t, p, "two", "extra")
	waitForExtraLine(t, p)
	if _, err := p.Call(t.Context(), []byte("three")); err == nil || !strings.Contains(err.Error(), "unrequested") {
		t.Fatalf("Call after late answer: %v, want an unrequested-output error", err)
	}
}

func waitForExtraLine(t *testing.T, p *Pipe) {
	t.Helper()
	// Wait for the extra line to arrive before the next request.
	for deadline := time.Now().Add(10 * time.Second); ; {
		p.mu.Lock()
		p.proc.out.mu.Lock()
		n := len(p.proc.out.lines)
		p.proc.out.mu.Unlock()
		p.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("extra line never arrived")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestPipeEmptyArgs(t *testing.T) {
	p := NewPipe(nil)
	if _, err := p.Call(context.Background(), []byte("hi")); err == nil {
		t.Fatal("Call with empty args succeeded, want error")
	}
}

func TestPipeExitBetweenCalls(t *testing.T) {
	p := newTestPipe(t, "sh", "-c", "read x; echo $x")
	mustCall(t, p, "a", "a")
	<-p.proc.done
	mustCall(t, p, "b", "b")
	if p.Starts() != 2 {
		t.Fatal("expected two starts")
	}
}

func TestPipeInterrupt(t *testing.T) {
	p := newTestPipe(t, "sh", "-c", "read x; echo ok; read y; echo waiting >&2; exec sleep 100")
	mustCall(t, p, "a", "ok")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	active := make(chan error, 1)
	stderr := &p.proc.stderr
	go func() { _, err := p.Call(ctx, []byte("b")); active <- err }()
	// Wait for the guest to consume the request before interrupting it.
	for stderr.String() == "" {
		if ctx.Err() != nil {
			t.Fatal("call never started")
		}
		time.Sleep(time.Millisecond)
	}
	waiting, stop := context.WithCancel(ctx)
	stop()
	if _, err := p.Call(waiting, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting call: %v", err)
	}
	p.Kill()
	if err := <-active; err == nil || ctx.Err() != nil {
		t.Fatalf("Kill did not interrupt call: %v", err)
	}
	mustCall(t, p, "c", "ok")
}
