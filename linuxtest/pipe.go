package linuxtest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// A Pipe is a program kept running in a machine that answers requests
// one at a time: a request is a line written to the program's standard
// input, and its answer is the next line of the program's standard
// output. It suits a filter that answers each line with one line, such
// as jq -c --unbuffered ., and saves starting the program for every
// request.
//
// A Pipe starts its program on its first [Pipe.Call], and again on the
// Call after the program exits or a Call is abandoned. A program does
// not survive a snapshot, so a machine restored from a [Fixture] needs
// a Pipe of its own, which [Fixture.Pipe] makes for one test.
//
// A Pipe may be used from several goroutines at once; their Calls take
// turns.
type Pipe struct {
	vm   *linux.Machine
	args []string

	busy   chan struct{} // serializes calls without blocking Kill
	mu     sync.Mutex
	proc   *pipeProc
	starts int
}

// NewPipe returns a Pipe that runs args in vm. It does not start the
// program.
func NewPipe(vm *linux.Machine, args ...string) *Pipe {
	return &Pipe{vm: vm, args: slices.Clone(args), busy: make(chan struct{}, 1)}
}

// Pipe returns a Pipe that runs args in a machine restored from f for
// one test, as [Fixture.Init] restores one: when the test ends, the
// program is killed and the machine closed.
func (f *Fixture) Pipe(t TB, config linux.Config, args ...string) *Pipe {
	p := NewPipe(f.Init(t, config), args...)
	t.Cleanup(p.Kill)
	return p
}

// Call writes req and a newline to the program and returns the next
// line it writes, without the newline. req must not contain a newline.
//
// If ctx ends while waiting for a turn, Call leaves the program alone.
// If the program exits before it answers, or ctx ends during a request, Call
// returns an error, with what the program wrote to its standard error;
// the program is killed if it still runs, and the next Call starts it
// again. An answer the program writes before it is asked is an error
// too, since it would answer the wrong request. A Pipe cannot tell when
// the program read a request, though: an extra line it writes late,
// after the next request was sent, is taken as that request's answer,
// and the real answer is then unrequested output on the following Call.
func (p *Pipe) Call(ctx context.Context, req []byte) ([]byte, error) {
	if bytes.IndexByte(req, '\n') >= 0 {
		return nil, errors.New("linuxtest: pipe request contains a newline")
	}
	select {
	case p.busy <- struct{}{}:
		defer func() { <-p.busy }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	proc, err := p.process(ctx)
	if err != nil {
		return nil, err
	}
	line, err := proc.call(ctx, append(req[:len(req):len(req)], '\n'))
	if err != nil {
		p.Kill()
		return nil, fmt.Errorf("linuxtest: %s: %w", strings.Join(p.args, " "), err)
	}
	return line, nil
}

// process replaces an exited program only before sending a request.
// Retrying after a write could apply the same request twice.
func (p *Pipe) process(ctx context.Context) (*pipeProc, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if proc := p.proc; proc != nil {
		select {
		case <-proc.done:
			p.proc = nil
			if line, ok := proc.out.next(); ok {
				return nil, fmt.Errorf("linuxtest: unrequested output %q", line)
			}
		default:
			return proc, nil
		}
	}
	proc, err := startPipe(ctx, p.vm, p.args)
	if err != nil {
		return nil, err
	}
	p.proc = proc
	p.starts++
	return proc, nil
}

// Starts reports how many times the program has been started.
func (p *Pipe) Starts() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.starts
}

// Kill kills the program, if it runs, and waits for it to exit. The
// next Call starts it again.
func (p *Pipe) Kill() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.proc != nil {
		p.proc.kill()
		p.proc = nil
	}
}

// pipeProc is one run of a Pipe's program.
type pipeProc struct {
	cmd    *linux.Cmd
	in     io.WriteCloser
	out    lineWriter
	stderr lockedBuffer
	done   chan struct{} // closed when the program has exited
	err    error         // the program's end, as Wait gives it; set before done is closed
}

func startPipe(ctx context.Context, vm *linux.Machine, args []string) (*pipeProc, error) {
	if len(args) == 0 || args[0] == "" {
		return nil, errors.New("linuxtest: empty pipe command")
	}
	p := &pipeProc{done: make(chan struct{})}
	p.out.ready = make(chan struct{}, 1)
	p.cmd = vm.Command(args[0], args[1:]...)
	p.cmd.Stdout = &p.out
	p.cmd.Stderr = &p.stderr
	in, err := p.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	p.in = in
	if err := p.cmd.Start(ctx); err != nil {
		return nil, fmt.Errorf("linuxtest: start %s: %w", strings.Join(args, " "), err)
	}
	go func() {
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

func (p *pipeProc) call(ctx context.Context, req []byte) ([]byte, error) {
	if line, ok := p.out.next(); ok {
		return nil, fmt.Errorf("unrequested output %q", line)
	}
	// A write blocks until the program takes it, which a program that
	// does not read never does.
	wrote := make(chan error, 1)
	go func() {
		_, err := p.in.Write(req)
		wrote <- err
	}()
	for {
		if line, ok := p.out.next(); ok {
			return line, nil
		}
		select {
		case err := <-wrote:
			if err != nil {
				return nil, p.exited(err)
			}
			wrote = nil
		case <-p.out.ready:
		case <-p.done:
			if line, ok := p.out.next(); ok {
				return line, nil
			}
			return nil, p.exited(nil)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// exited describes the program's end, or err if it has not ended.
func (p *pipeProc) exited(err error) error {
	select {
	case <-p.done:
		err = p.err
		if err == nil {
			err = errors.New("exit status 0")
		}
	default:
	}
	if msg := strings.TrimSpace(p.stderr.String()); msg != "" {
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}

// kill kills the program and waits for it to exit.
func (p *pipeProc) kill() {
	select {
	case <-p.done:
		return
	default:
	}
	p.cmd.Signal(linux.SIGKILL) //nolint:errcheck // a program that has exited cannot be signalled; done says so
	<-p.done
}

// lineWriter is a program's standard output split into lines. Write
// never blocks, so a program that writes more than it is asked for
// cannot stall the copy of its output, and with it its Wait.
type lineWriter struct {
	mu    sync.Mutex
	buf   []byte
	lines [][]byte
	ready chan struct{} // receives a value when a line is added
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf = append(w.buf, p...)
	added := false
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.lines = append(w.lines, bytes.Clone(w.buf[:i]))
		w.buf = w.buf[i+1:]
		added = true
	}
	w.mu.Unlock()
	if added {
		select {
		case w.ready <- struct{}{}:
		default:
		}
	}
	return len(p), nil
}

// next removes and returns the first line written, if any.
func (w *lineWriter) next() ([]byte, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.lines) == 0 {
		return nil, false
	}
	line := w.lines[0]
	w.lines = w.lines[1:]
	return line, true
}

// lockedBuffer is a bytes.Buffer safe for a writer and a reader at
// once.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
