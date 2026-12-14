package linuxtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/tmc/fuzztape"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// walScript is a key-value store that appends records to a log on a
// mounted FS. After a power cut, recover must drop a torn last record
// (one without its newline); the buggy recover keeps it.
const walScript = `#!/bin/sh
L=/data/log
case $1 in
put) echo "$2=$3" >> $L ;;
get) grep "^$2=" $L 2>/dev/null | tail -n1 | cut -d= -f2- ;;
recover) RECOVER ;;
esac
`

var walRecover = map[bool]string{
	true:  ":",
	false: `if [ -s $L ] && [ -n "$(tail -c1 $L)" ]; then sed '$d' $L > $L.tmp && mv $L.tmp $L; fi`,
}

var walFixtures = map[bool]*Fixture{}

func walProgram(buggy bool) string {
	return strings.Replace(walScript, "RECOVER", walRecover[buggy], 1)
}

func walConfig(fsys *FS) linux.Config {
	return linux.Config{Mounts: []linux.Mount{{Path: "/data", FS: fsys}}}
}

func walFixture(t TB, buggy bool) *Fixture {
	fixturesMu.Lock()
	defer fixturesMu.Unlock()
	if f := walFixtures[buggy]; f != nil {
		return f
	}
	script := walProgram(buggy)
	f, err := NewFixture(context.Background(), linux.Config{}, func(ctx context.Context, vm *linux.Machine) error {
		return install(ctx, vm, "usr/bin/wal", script)
	})
	if err != nil {
		t.Fatalf("%v", err)
	}
	walFixtures[buggy] = f
	return f
}

type walState struct {
	fix   *Fixture
	fs    *FS
	vm    *linux.Machine
	model map[string]string
	// last is the key of the latest put, and prev its value before.
	last, prev string
}

func (s *walState) boot(t *fuzztape.T) {
	s.vm = s.fix.Init(t, walConfig(s.fs))
	mustExec(t, s.vm, "wal", "recover")
}

func walMachine(buggy bool) fuzztape.Machine[*walState] {
	return fuzztape.Machine[*walState]{
		Name: "FuzzWAL",
		Init: func(t *fuzztape.T) *walState {
			s := &walState{fix: walFixture(t, buggy), fs: NewFS(), model: map[string]string{}}
			s.boot(t)
			return s
		},
		Ops: []fuzztape.Op[*walState]{
			fuzztape.NewOp("put", putGen, func(t *fuzztape.T, s *walState, p putArg) {
				mustExec(t, s.vm, "wal", "put", p.key, fmt.Sprint(p.val))
				s.last, s.prev = p.key, s.model[p.key]
				s.model[p.key] = fmt.Sprint(p.val)
			}),
			fuzztape.NewOp("get", keyGen, func(t *fuzztape.T, s *walState, k string) {
				if got := strings.TrimSuffix(mustExec(t, s.vm, "wal", "get", k), "\n"); got != s.model[k] {
					t.Fatalf("get %s = %q, want %q", k, got, s.model[k])
				}
			}),
			// powercut stops the machine, tears the log's latest write
			// if it was a put's (n chooses where), and boots a fresh
			// machine on the disk. A torn record never kept its
			// newline, so a correct recovery forgets the latest put.
			// The FS sees no fsync, so recovery's own rewrite is
			// treated as durable: only a put is in flight.
			fuzztape.NewOp("powercut", fuzztape.IntRange(0, 7), func(t *fuzztape.T, s *walState, n int) {
				s.vm.Close()
				if s.last != "" {
					if _, torn := s.fs.Tear("log", n); torn {
						s.model[s.last] = s.prev
					}
				}
				s.last = ""
				s.boot(t)
			}).WithWeight(1),
		},
		MaxOps: 16,
	}
}

func TestWAL(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	walMachine(false).Run(t, iters(30))
}

func TestWALFindsTornRecord(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	// The shortest failures are put, powercut, get (a torn record read
	// back) and put, powercut, put, get (a record written after a torn
	// one); which one the search reaches depends on the seed.
	m := walMachine(true)
	want, tape := checkFinds(t, "TestWALBuggy", m, ops(4))
	modules, err := replayModules(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	token := m.EncodeReplayToken("TestWALBuggy", tape)
	script := walProgram(true)
	cfg := walConfig(NewFS())
	data, err := walFixture(t, true).ReplayManifest(token, cfg, []byte(script), modules)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "wal.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	var saved replayManifest
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	name, input, err := fuzztape.DecodeReplayToken(saved.Token)
	if err != nil || name != "TestWALBuggy" || !bytes.Equal(input, tape) {
		t.Fatalf("decode WAL token: %q %x %v", name, input, err)
	}
	if got := m.Exec(input); got.Failure == nil || got.Failure.Error() != want.Failure.Error() {
		t.Fatalf("manifest replay: got %v, want %v", got.Failure, want.Failure)
	}
}

func TestWALBuggy(t *testing.T) {
	if !isChild("TestWALBuggy") {
		t.Skip("run by TestWALFindsTornRecord")
	}
	walMachine(true).Run(t, 100)
}

var errnos = map[string]error{"EIO": syscall.EIO, "ENOSPC": syscall.ENOSPC}

// TestFSGuestErrors checks what the guest sees of armed FS faults.
func TestFSGuestErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	fix := walFixture(t, false)
	for _, tt := range []struct {
		name   string
		ops    Op
		errno  string
		script string
		stderr string
	}{
		{"create EIO", OpWrite, "EIO", "echo x > /data/new", "I/O error"},
		{"append ENOSPC", OpWrite, "ENOSPC", "echo x >> /data/f", "No space left on device"},
		{"rename EIO", OpRename, "EIO", "mv /data/f /data/g", "I/O error"},
		{"remove EIO", OpRemove, "EIO", "rm /data/f", "I/O error"},
		{"mkdir ENOSPC", OpMkdir, "ENOSPC", "mkdir /data/d", "No space left on device"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fsys := NewFS()
			fsys.WriteFile("f", []byte("old\n"), 0o644)
			vm := fix.Init(t, linux.Config{Mounts: []linux.Mount{{Path: "/data", FS: fsys}}})
			fsys.Fail(tt.ops, "", errnos[tt.errno])
			res, err := vm.Exec(context.Background(), "sh", "-c", tt.script)
			if err != nil {
				t.Fatal(err)
			}
			if res.ExitCode == 0 || !strings.Contains(res.Stderr, tt.stderr) {
				t.Fatalf("exit %d, stderr %q; want failure naming %q", res.ExitCode, res.Stderr, tt.stderr)
			}
			if got, _ := fsys.ReadFile("f"); string(got) != "old\n" {
				t.Fatalf("f = %q after a failed change", got)
			}
		})
	}
}
