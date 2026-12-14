package fixturepool

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func newPool(t testing.TB, n int) *Pool {
	t.Helper()
	f, err := linuxtest.NewFixture(t.Context(), linux.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	p, err := New(f, linux.Config{}, n)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
	return p
}

func TestReset(t *testing.T) {
	p := newPool(t, 1)
	var first *linux.Machine
	failure := errors.New("discard")
	for i := range 3 {
		err := p.Run(t.Context(), func(vm *linux.Machine) error {
			switch i {
			case 0:
				first = vm
			case 1:
				if vm != first {
					t.Error("machine was not reused")
				}
			case 2:
				if vm == first {
					t.Error("reused discarded machine")
				}
			}
			r, err := vm.Exec(t.Context(), "sh", "-c", "test ! -e /tmp/marker && touch /tmp/marker")
			if err != nil {
				return err
			}
			if r.ExitCode != 0 {
				t.Errorf("run %d: %+v", i, r)
			}
			if i == 1 {
				return failure
			}
			return nil
		})
		if i == 1 && !errors.Is(err, failure) || i != 1 && err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
}

func TestClose(t *testing.T) {
	p := newPool(t, 2)
	ready := make(chan error, 2)
	release := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			entered := false
			err := p.Run(t.Context(), func(*linux.Machine) error {
				entered = true
				ready <- nil
				<-release
				return nil
			})
			if !entered {
				ready <- err
			}
			results <- err
		}()
	}
	for range 2 {
		if err := <-ready; err != nil {
			close(release)
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.Run(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	closed := make(chan error, 1)
	go func() { closed <- p.Close() }()
	if err := p.Run(t.Context(), func(*linux.Machine) error { t.Error("exceeded limit"); return nil }); !errors.Is(err, io.ErrClosedPipe) {
		t.Error(err)
	}
	select {
	case err := <-closed:
		close(release)
		t.Fatalf("closed with active calls: %v", err)
	default:
	}
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if err := <-closed; err != nil {
		t.Error(err)
	}
	if err := p.Run(t.Context(), nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Error(err)
	}
}

func BenchmarkRun(b *testing.B) {
	p := newPool(b, 1)
	for b.Loop() {
		if err := p.Run(b.Context(), func(vm *linux.Machine) error {
			_, err := vm.Exec(b.Context(), "true")
			return err
		}); err != nil {
			b.Fatal(err)
		}
	}
}
