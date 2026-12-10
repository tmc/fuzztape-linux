package linuxtest

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	linux "github.com/goccy/go-linux"
	"github.com/tmc/fuzztape"
)

func cloneFS(t TB, src *FS) *FS {
	dst := NewFS()
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		if d.IsDir() {
			return dst.Mkdir(p, 0o755)
		}
		data, err := src.ReadFile(p)
		if err != nil {
			return err
		}
		return dst.WriteFile(p, data, 0o644)
	})
	if err != nil {
		t.Fatalf("cloneFS: %v", err)
	}
	return dst
}

func TestExportReplayTxtarWAL(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}

	// Obtain a real shrunk WAL torn-record counterexample from TestWALBuggy.
	out, failed, seeds := runChild(t, "TestWALBuggy", "FuzzWAL")
	if !failed || len(seeds) != 1 {
		t.Fatalf("child failed=%v with %d seeds; output:\n%s", failed, len(seeds), out)
	}

	// Replay the shrunk seed once, snapshotting the torn disk right after
	// the last powercut (before wal recover runs) and recording the guest
	// commands from recovery through the failing get.
	var tornFS *FS
	var cmds []string
	var gotVal string

	m := fuzztape.Machine[*walState]{
		Name: "FuzzWALCapture",
		Init: func(t *fuzztape.T) *walState {
			s := &walState{fix: walFixture(t, true), fs: NewFS(), model: map[string]string{}}
			s.boot(t)
			return s
		},
		Ops: []fuzztape.Op[*walState]{
			fuzztape.NewRecordedOp("put", putGen, func(p putArg) string {
				return fmt.Sprintf("%s %d", p.key, p.val)
			}, func(t *fuzztape.T, s *walState, p putArg) {
				mustExec(t, s.vm, "wal", "put", p.key, fmt.Sprint(p.val))
				if tornFS != nil {
					cmds = append(cmds, fmt.Sprintf("wal put %s %d", p.key, p.val))
				}
				s.last, s.prev = p.key, s.model[p.key]
				s.model[p.key] = fmt.Sprint(p.val)
			}),
			fuzztape.NewRecordedOp("get", keyGen, func(k string) string { return k }, func(t *fuzztape.T, s *walState, k string) {
				got := strings.TrimSuffix(mustExec(t, s.vm, "wal", "get", k), "\n")
				if got != s.model[k] {
					cmds = append(cmds, "wal get "+k)
					gotVal = got
					t.Fatalf("get %s = %q, want %q", k, got, s.model[k])
				}
			}),
			fuzztape.NewRecordedOp("powercut", fuzztape.IntRange(0, 7), func(n int) string {
				return fmt.Sprint(n)
			}, func(t *fuzztape.T, s *walState, n int) {
				s.vm.Close()
				if s.last != "" {
					if _, torn := s.fs.Tear("log", n); torn {
						s.model[s.last] = s.prev
					}
				}
				tornFS = cloneFS(t, s.fs)
				cmds = []string{"wal recover"}
				s.last = ""
				s.boot(t)
			}).WithWeight(1),
		},
		MaxOps: 16,
	}

	res := m.Exec(seeds[0])
	if res.Failure == nil || tornFS == nil {
		t.Fatalf("expected shrunk seed to fail after powercut; res=%+v", res)
	}

	archive, err := ExportTxtar(TxtarSpec{
		Comment:  fmt.Sprintf("WAL torn-record reproducer (%v)", res.Failure),
		Records:  res.Records,
		FS:       tornFS,
		Mount:    "/data",
		Commands: cmds,
		Expected: gotVal,
	})
	if err != nil {
		t.Fatalf("ExportTxtar: %v", err)
	}

	text := string(archive)
	for _, wantSub := range []string{"-- files/log.b64 --", "-- commands.sh --", "-- expected.txt --", "# mount: /data"} {
		if !strings.Contains(text, wantSub) {
			t.Errorf("archive missing %q:\n%s", wantSub, text)
		}
	}
	t.Logf("generated .txtar (%d bytes):\n%s", len(archive), text)

	// Replaying against the buggy WAL fixture must reproduce the exact failure.
	ctx := context.Background()
	if err := ReplayTxtar(ctx, walFixture(t, true), linux.Config{}, archive); err != nil {
		t.Fatalf("ReplayTxtar on buggy fixture failed: %v", err)
	}

	// Negative control: replaying against the fixed WAL fixture must NOT
	// reproduce the buggy output (fixed recover drops the torn record).
	if err := ReplayTxtar(ctx, walFixture(t, false), linux.Config{}, archive); err == nil {
		t.Fatal("ReplayTxtar on fixed fixture unexpectedly matched buggy output")
	}
}

func TestExportReplayTxtarPlainText(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	fsys := NewFS()
	if err := fsys.Mkdir("sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fsys.WriteFile("sub/hello.txt", []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fsys.WriteFile("torn.bin", []byte("no-newline"), 0o644); err != nil {
		t.Fatal(err)
	}

	archive, err := ExportTxtar(TxtarSpec{
		Comment:  "plain text and binary round-trip",
		FS:       fsys,
		Mount:    "/work",
		Commands: []string{"cat /work/sub/hello.txt", "wc -c < /work/torn.bin"},
		Expected: "hello world\n10",
	})
	if err != nil {
		t.Fatalf("ExportTxtar: %v", err)
	}
	if !strings.Contains(string(archive), "-- files/sub/hello.txt --\nhello world\n") {
		t.Fatalf("expected plain text file verbatim:\n%s", archive)
	}
	if !strings.Contains(string(archive), "-- files/torn.bin.b64 --\n") {
		t.Fatalf("expected non-newline file base64-encoded:\n%s", archive)
	}

	if err := ReplayTxtar(context.Background(), kvFixture(t, false), linux.Config{}, archive); err != nil {
		t.Fatalf("ReplayTxtar: %v", err)
	}
}
