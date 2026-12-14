package failnth

import (
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func TestSweep(t *testing.T) {
	bad := errors.New("invariant")
	setup := errors.New("setup")
	for _, tt := range []struct {
		name           string
		limit, calls   int
		unfired        error
		runs, failures int
		exhausted      bool
	}{
		{"empty", 0, 0, nil, 1, 0, true},
		{"all", 0, 3, nil, 4, 2, true},
		{"limit", 2, 3, nil, 2, 1, false},
		{"exact", 3, 3, nil, 3, 2, false},
		{"early error", 0, 0, setup, 1, 0, false},
		{"late error", 0, 3, setup, 4, 2, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Sweep(tt.limit, func(f *Fault) error {
				for i := range tt.calls {
					if f.Hit() {
						if i%2 == 0 {
							return bad
						}
						return nil
					}
				}
				return tt.unfired
			})
			if !errors.Is(err, tt.unfired) || r.Runs != tt.runs || len(r.Failures) != tt.failures || r.Exhausted != tt.exhausted {
				t.Fatalf("Sweep = %+v, %v", r, err)
			}
			for i, failure := range r.Failures {
				if failure.N != 2*i+1 || failure.Err != bad {
					t.Errorf("failure %d = %+v", i, failure)
				}
			}
		})
	}
	if _, err := Sweep(-1, func(*Fault) error { t.Fatal("called run"); return nil }); err == nil {
		t.Error("accepted negative limit")
	}
	if _, err := Sweep(1, nil); err == nil {
		t.Error("accepted nil run")
	}
}

func TestConcurrentHit(t *testing.T) {
	var wg sync.WaitGroup
	var n atomic.Int64
	f := &Fault{N: 25}
	for range 50 {
		wg.Go(func() {
			if f.Hit() {
				n.Add(1)
			}
		})
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Errorf("fired %d times", n.Load())
	}
}

func TestMount(t *testing.T) {
	base := linuxtest.NewFS()
	f := &Fault{N: 1}
	m := f.FS(base, linuxtest.OpRename, "wal", syscall.ENOSPC).(*mount)
	if err := m.WriteFile("wal", nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.Rename("wal", "bak"); !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	if err := m.Rename("wal", "bak"); err != nil {
		t.Fatal(err)
	}
	if len(base.Events()) != 2 {
		t.Fatal(base.Events())
	}

	for _, op := range []linuxtest.Op{linuxtest.OpWrite, linuxtest.OpMkdir, linuxtest.OpRename, linuxtest.OpSync, linuxtest.OpRemove} {
		t.Run(op.String(), func(t *testing.T) {
			f := &Fault{N: 1}
			m := f.FS(base, op, "wal", 0).(*mount)
			var err error
			switch op {
			case linuxtest.OpWrite:
				err = m.WriteFile("wal", nil, 0644)
			case linuxtest.OpMkdir:
				err = m.Mkdir("wal", 0755)
			case linuxtest.OpRename:
				err = m.Rename("bak", "wal")
			case linuxtest.OpSync:
				err = m.Sync("wal")
			case linuxtest.OpRemove:
				err = m.Remove("wal")
			}
			if !errors.Is(err, syscall.EIO) {
				t.Errorf("got %v, want EIO", err)
			}
		})
	}
}

// Losing the second rename leaves the committed log missing.
func TestGuestRename(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	fix, err := linuxtest.NewFixture(t.Context(), linux.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fix.Close()
	r, err := Sweep(4, func(f *Fault) error {
		base := linuxtest.NewFS()
		m := linux.Mount{Path: "/data", FS: f.FS(base, linuxtest.OpRename, "", syscall.EIO)}
		vm, err := fix.Restore(linux.Config{Mounts: []linux.Mount{m}})
		if err != nil {
			return err
		}
		defer vm.Close()
		out, err := vm.Exec(t.Context(), "sh", "-c", "cd /data && echo old >log && echo new >tmp && mv log bak && mv tmp log")
		if err != nil {
			return err
		}
		if (out.ExitCode != 0) != (f.N <= 2) || out.Signal != 0 {
			return fmt.Errorf("unexpected guest result: %+v", out)
		}
		data, err := base.ReadFile("log")
		if err != nil {
			return fmt.Errorf("log missing: %w", err)
		}
		want := "new\n"
		if f.N == 1 {
			want = "old\n"
		}
		if string(data) != want {
			return fmt.Errorf("log = %q, want %q", data, want)
		}
		return nil
	})
	if err != nil || !r.Exhausted || r.Runs != 3 || len(r.Failures) != 1 || r.Failures[0].N != 2 || !errors.Is(r.Failures[0].Err, fs.ErrNotExist) {
		t.Fatalf("Sweep = %+v, %v", r, err)
	}
}
