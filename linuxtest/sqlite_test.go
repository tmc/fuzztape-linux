package linuxtest

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmc/fuzztape"
	linux "github.com/tmc/go-linux/fuzztapelinux"
	lnet "github.com/tmc/go-linux/fuzztapelinux/net"
	"github.com/tmc/go-linux/fuzztapelinux/oci"
)

// The sqlite tests pull alpine:3.21 and install sqlite from Alpine's
// package mirror; they run only with LINUXTEST_SQLITE=1.
func sqliteFixture(t TB) *Fixture {
	if os.Getenv("LINUXTEST_SQLITE") != "1" {
		if tt, ok := t.(*testing.T); ok {
			tt.Skip("set LINUXTEST_SQLITE=1 to pull alpine:3.21 and install sqlite")
		}
	}
	sqliteOnce.Do(func() { sqliteFix, sqliteErr = newSQLiteFixture() })
	if sqliteErr != nil {
		t.Fatalf("%v", sqliteErr)
	}
	return sqliteFix
}

var (
	sqliteOnce sync.Once
	sqliteFix  *Fixture
	sqliteErr  error
)

func newSQLiteFixture() (*Fixture, error) {
	ctx := context.Background()
	const ref = "alpine:3.21"
	img, err := oci.Open(ref, oci.Options{})
	if errors.Is(err, oci.ErrNotCached) {
		img, err = oci.Pull(ctx, ref, oci.Options{})
	}
	if err != nil {
		return nil, err
	}
	config := linux.Config{
		Image:   img,
		Network: linux.NetworkConfig{Allow: []*lnet.AllowPolicy{lnet.Allow("dl-cdn.alpinelinux.org")}},
	}
	return NewFixture(ctx, config, func(ctx context.Context, vm *linux.Machine) error {
		res, err := vm.Exec(ctx, "apk", "add", "--no-cache", "sqlite")
		if err != nil {
			return err
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("apk add sqlite: exit %d: %s", res.ExitCode, res.Stderr)
		}
		return nil
	})
}

// A sqliteMode is how a test opens the database.
type sqliteMode struct {
	name        string
	journal     string // pragmas choosing the journal
	synchronous string
}

// pragmas returns what a connection runs first.
func (m sqliteMode) pragmas(synchronous string) string {
	return m.journal + " PRAGMA synchronous=" + synchronous + ";"
}

// A shared mmap of a file on a mount fails, and with it WAL's
// shared-memory index: exclusive locking keeps the index in the heap.
const walJournal = "PRAGMA locking_mode=EXCLUSIVE; PRAGMA journal_mode=WAL;"

var sqliteModes = []sqliteMode{
	{"delete", "PRAGMA journal_mode=DELETE;", "FULL"},
	{"delete-extra", "PRAGMA journal_mode=DELETE;", "EXTRA"},
	{"wal", walJournal, "FULL"},
	{"delete-off", "PRAGMA journal_mode=DELETE;", "OFF"},
	{"wal-off", walJournal, "OFF"},
}

func sqliteModeNamed(t TB, name string) sqliteMode {
	for _, m := range sqliteModes {
		if m.name == name {
			return m
		}
	}
	t.Fatalf("no sqlite mode %q", name)
	return sqliteMode{}
}

// A sqliteTxn is a transaction the test sent, and the FS events around
// its commit: begin is the number of events before its first change,
// ack the number when sqlite3 reported its COMMIT done.
type sqliteTxn struct {
	begin, ack int
	puts       map[string]string // "" deletes
}

type sqliteState struct {
	t     *fuzztape.T
	fix   *Fixture
	mode  sqliteMode
	fs    *FS
	vm    *linux.Machine
	stdin io.WriteCloser
	lines chan string
	errs  *bytes.Buffer

	durable map[string]string // the rows of transactions committed before the latest cut
	txns    []sqliteTxn       // transactions since the latest cut
	open    *sqliteTxn        // the transaction in progress, if any

	stats *sqliteStats
	repro func(TxtarSpec) // if non-nil, given a replay of each lost commit
}

// sqliteStats counts, over a run's cases, the faults that fired.
type sqliteStats struct {
	mu                    sync.Mutex
	cases, events, syncs  int
	cuts, early, changed  int // cuts, those before the latest change, and those that changed a file
	inflight, inflightApp int // cuts that interrupted a commit, and those after which it was there
	journal               int // cuts with a journal or WAL on the disk
}

func (st *sqliteStats) String() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return fmt.Sprintf("%d cases, %d FS events, %d syncs; %d power cuts: %d before the latest change, %d changed the disk, %d interrupted a commit (%d kept it), %d left a journal or WAL",
		st.cases, st.events, st.syncs, st.cuts, st.early, st.changed, st.inflight, st.inflightApp, st.journal)
}

// boot restores a machine on s.fs and starts one sqlite3 on the
// database, which every later op talks to.
func (s *sqliteState) boot() {
	t := s.t
	s.vm = s.fix.Init(t, linux.Config{Mounts: []linux.Mount{{Path: "/data", FS: s.fs}}})
	cmd := s.vm.Command("sqlite3", "-bail", "-batch", "/data/db")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout: %v", err)
	}
	s.errs = new(bytes.Buffer)
	cmd.Stderr = s.errs
	if err := cmd.Start(context.Background()); err != nil {
		t.Fatalf("start sqlite3: %v", err)
	}
	s.stdin = stdin
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	s.lines = lines
	s.do(s.mode.pragmas(s.mode.synchronous))
}

// do runs sql in sqlite3 and returns its output, failing the case if
// sqlite3 fails.
func (s *sqliteState) do(sql string) []string {
	const ack = "-- ack --"
	if _, err := io.WriteString(s.stdin, sql+"\nSELECT '"+ack+"';\n"); err != nil {
		s.t.Fatalf("write to sqlite3: %v; stderr %q", err, s.errs)
	}
	var out []string
	timeout := time.After(60 * time.Second)
	for {
		select {
		case l, ok := <-s.lines:
			if !ok {
				s.t.Fatalf("sqlite3 exited running %q: %s", sql, strings.TrimSpace(s.errs.String()))
			}
			if l == ack {
				return out
			}
			out = append(out, l)
		case <-timeout:
			s.t.Fatalf("sqlite3 hung running %q", sql)
		}
	}
}

// change runs one change in the open transaction, beginning one if
// none is open.
func (s *sqliteState) change(key, val string) {
	sql := fmt.Sprintf("INSERT OR REPLACE INTO kv VALUES('%s', '%s');", key, val)
	if val == "" {
		sql = fmt.Sprintf("DELETE FROM kv WHERE k = '%s';", key)
	}
	if s.open == nil {
		s.open = &sqliteTxn{begin: len(s.fs.Events()), puts: map[string]string{}}
		sql = "BEGIN; " + sql
	}
	s.do(sql)
	s.open.puts[key] = val
}

func (s *sqliteState) commit() {
	if s.open == nil {
		return
	}
	s.do("COMMIT;")
	s.open.ack = len(s.fs.Events())
	s.txns = append(s.txns, *s.open)
	s.open = nil
}

// rows returns the table as sqlite3 reads it.
func (s *sqliteState) rows() map[string]string {
	m := map[string]string{}
	for _, l := range s.do("SELECT k || '=' || v FROM kv;") {
		k, v, _ := strings.Cut(l, "=")
		m[k] = v
	}
	return m
}

// powerCut stops the machine, cuts the FS's power n%(m+1) events
// before the last of the m events since the latest cut, and checks
// that a new sqlite3 finds the database whole, with every transaction
// committed before the cut and no part of any other, save that one
// whose commit the cut interrupted may be there whole.
//
// Counting back makes n=0 cut after the latest change whatever ops come
// before it, so a shrinker that takes n to 0 can then delete ops without
// moving the cut off the change it needs. Counting forward, deleting an
// op changes m, and with it the event that a large n names.
func (s *sqliteState) powerCut(n, keep int) {
	t := s.t
	before := len(s.fs.Events())
	s.vm.Close()
	if after := len(s.fs.Events()); after != before {
		t.Fatalf("closing the machine made %d FS changes", after-before)
	}
	base := s.fs.base
	cut := before - n%(before-base+1)
	evs := s.fs.Events()[base:]
	disk := files(s.fs)
	err := s.fs.PowerCut(cut, func(_ string, unsynced int) int { return unsynced * keep / 4 })
	if err != nil {
		t.Fatalf("%v", err)
	}
	after := files(s.fs)
	changed := !maps.Equal(disk, after)
	committed := maps.Clone(s.durable)
	var inflight *sqliteTxn
	for i := range s.txns {
		switch tx := &s.txns[i]; {
		case tx.ack <= cut:
			apply(committed, tx.puts)
		case tx.begin <= cut:
			inflight = tx
		}
	}
	// Of the open transaction, if any, nothing may survive.
	s.txns, s.open = nil, nil

	s.boot()
	if got := s.do("PRAGMA integrity_check;"); !slices.Equal(got, []string{"ok"}) {
		s.reportLoss(after)
		t.Fatalf("after a cut at change %d of %d: integrity_check: %q", cut-base, before-base, got)
	}
	got := s.rows()
	ok := maps.Equal(got, committed)
	kept := false
	if !ok && inflight != nil {
		with := maps.Clone(committed)
		apply(with, inflight.puts)
		if ok = maps.Equal(got, with); ok {
			committed, kept = with, true
		}
	}
	s.stats.mu.Lock()
	s.stats.cuts++
	s.stats.events += len(evs)
	for _, ev := range evs {
		if ev.Op == OpSync {
			s.stats.syncs++
		}
	}
	if cut < before {
		s.stats.early++
	}
	if changed {
		s.stats.changed++
	}
	if len(after["db-journal"]) > 0 || len(after["db-wal"]) > 0 {
		s.stats.journal++
	}
	if inflight != nil {
		s.stats.inflight++
		if kept {
			s.stats.inflightApp++
		}
	}
	s.stats.mu.Unlock()
	if !ok {
		t.Logf("disk before the cut: %s; after: %s", sizes(disk), sizes(after))
		s.reportLoss(after)
		t.Fatalf("after a cut at change %d of %d: rows %s, want %s", cut-base, before-base, rowString(got), rowString(committed))
	}
	s.durable = committed
}

// sqliteCheck is what a replay of a lost commit asks sqlite3.
const sqliteCheck = "PRAGMA integrity_check; SELECT count(*) FROM kv; SELECT k || '=' || v FROM kv ORDER BY k;"

// reportLoss gives s.repro the disk as a power cut left it, before any
// sqlite3 opened it, and a shell command that opens it in s.mode and
// prints what sqliteCheck prints now, after this sqlite3 recovered it.
func (s *sqliteState) reportLoss(disk map[string]string) {
	if s.repro == nil {
		return
	}
	fsys := NewFS()
	for name, data := range disk {
		if err := fsys.WriteFile(name, []byte(data), 0o644); err != nil {
			s.t.Fatalf("copy the disk: %v", err)
		}
	}
	cmd := "sqlite3 -bail /data/db <<'EOF'\n.output /dev/null\n" + s.mode.journal + "\n.output stdout\n" + sqliteCheck + "\nEOF"
	s.repro(TxtarSpec{FS: fsys, Commands: []string{cmd}, Expected: strings.Join(s.do(sqliteCheck), "\n")})
}

// files returns the contents of every file in f.
func files(f *FS) map[string]string {
	m := map[string]string{}
	fs.WalkDir(f, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := f.ReadFile(name)
			m[name] = string(b)
		}
		return err
	})
	return m
}

// sizes lists files and their sizes.
func sizes(files map[string]string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(&b, "%s:%d ", name, len(files[name]))
	}
	return strings.TrimSpace(b.String())
}

func apply(m, puts map[string]string) {
	for k, v := range puts {
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
}

// rowString shows rows briefly: a value repeats one number.
func rowString(m map[string]string) string {
	var b strings.Builder
	b.WriteString("{")
	for i, k := range slices.Sorted(maps.Keys(m)) {
		if i > 0 {
			b.WriteString(" ")
		}
		v := m[k]
		n, _, _ := strings.Cut(v, ".")
		fmt.Fprintf(&b, "%s=%sx%d", k, n, len(v)/(len(n)+1))
	}
	b.WriteString("}")
	return b.String()
}

type sqlitePut struct {
	key  string
	val  int
	size int // repeats of the value: big ones spill to overflow pages
}

var (
	sqliteKeyGen = fuzztape.Map(fuzztape.IntRange(0, 5), func(i int) string { return string(rune('a' + i)) })
	sqlitePutGen = fuzztape.Map(fuzztape.IntRange(0, 6*10*3-1), func(i int) sqlitePut {
		return sqlitePut{string(rune('a' + i%6)), i / 6 % 10, []int{1, 200, 1200}[i/60]}
	})
)

func (p sqlitePut) String() string { return fmt.Sprintf("%s=%dx%d", p.key, p.val, p.size) }

func (p sqlitePut) value() string { return strings.Repeat(strconv.Itoa(p.val)+".", p.size) }

// sqliteMachine returns a Machine testing SQLite in mode. If repro is
// non-nil, a case that loses a commit gives it a replay of the loss.
func sqliteMachine(fix *Fixture, mode sqliteMode, stats *sqliteStats, repro func(TxtarSpec)) fuzztape.Machine[*sqliteState] {
	return fuzztape.Machine[*sqliteState]{
		Name: "FuzzSQLite-" + mode.name,
		Init: func(t *fuzztape.T) *sqliteState {
			s := &sqliteState{t: t, fix: fix, mode: mode, fs: NewFS(), durable: map[string]string{}, stats: stats, repro: repro}
			stats.mu.Lock()
			stats.cases++
			stats.mu.Unlock()
			// Create the table durably, whatever the mode, and start
			// the case's cuts after it.
			s.vm = fix.Init(t, linux.Config{Mounts: []linux.Mount{{Path: "/data", FS: s.fs}}})
			mustExec(t, s.vm, "sqlite3", "-bail", "/data/db", mode.pragmas("EXTRA")+" CREATE TABLE kv(k TEXT PRIMARY KEY, v TEXT);")
			s.vm.Close()
			if err := s.fs.PowerCut(len(s.fs.Events()), nil); err != nil {
				t.Fatalf("%v", err)
			}
			s.boot()
			return s
		},
		Ops: []fuzztape.Op[*sqliteState]{
			fuzztape.NewRecordedOp("put", sqlitePutGen, sqlitePut.String, func(t *fuzztape.T, s *sqliteState, p sqlitePut) {
				s.change(p.key, p.value())
			}),
			fuzztape.NewRecordedOp("delete", sqliteKeyGen, func(k string) string { return k }, func(t *fuzztape.T, s *sqliteState, k string) {
				s.change(k, "")
			}),
			fuzztape.NewOp("commit", fuzztape.Const(0), func(t *fuzztape.T, s *sqliteState, _ int) {
				s.commit()
			}),
			// powercut cuts power at a change chosen by n, keeping
			// keep quarters of each file's unsynced bytes.
			fuzztape.NewRecordedOp("powercut", fuzztape.IntRange(0, 1<<16), func(n int) string {
				return fmt.Sprintf("n=%d keep=%d/4", n>>3, n&7%5)
			}, func(t *fuzztape.T, s *sqliteState, n int) {
				s.powerCut(n>>3, n&7%5)
			}),
		},
		MaxOps: 16,
	}
}

// TestSQLite checks that SQLite, in the modes meant to survive a power
// cut, keeps every committed transaction and its database whole.
func TestSQLite(t *testing.T) {
	fix := sqliteFixture(t)
	for _, name := range []string{"delete-extra", "wal"} {
		t.Run(name, func(t *testing.T) {
			stats := new(sqliteStats)
			start := time.Now()
			sqliteMachine(fix, sqliteModeNamed(t, name), stats, nil).Run(t, iters(100))
			t.Logf("%v; %v per case", stats, time.Since(start)/time.Duration(max(stats.cases, 1)))
		})
	}
}

// sqliteMaxOps bounds the ops a shrunk SQLite failure needs, by its
// kind, and reports whether it is a failure TestSQLiteFindsLostCommit
// looks for: a lost acknowledged row, or a damaged database. A lost
// row needs 3 ops: put, commit, powercut. A database that sqlite3 finds
// malformed, or whose integrity_check fails, may need 4: in delete-off
// a search can find put, put, commit, powercut, and deleting either put
// turns it into a lost row, a different failure, so the shrinker keeps
// both. Any other failure, such as "no such table: kv" from a machine
// that never made a commit durable, is not what the test looks for.
func sqliteMaxOps(failure error) (int, bool) {
	switch sqliteFailureKind(failure) {
	case sqliteLostRow:
		return 3, true
	case sqliteDamaged:
		return 4, true
	}
	return 0, false
}

// The kinds of SQLite failure TestSQLiteFindsLostCommit looks for.
const (
	sqliteLostRow = "lost row"
	sqliteDamaged = "damaged database"
)

// sqliteFailureKind returns sqliteLostRow, sqliteDamaged or "".
func sqliteFailureKind(failure error) string {
	msg := failure.Error()
	switch {
	case strings.Contains(msg, ": rows ") && strings.Contains(msg, ", want "):
		return sqliteLostRow
	case strings.Contains(msg, "database disk image is malformed"),
		strings.Contains(msg, ": integrity_check: "):
		return sqliteDamaged
	}
	return ""
}

func TestSQLiteMaxOps(t *testing.T) {
	tests := []struct {
		failure string
		want    int
		wantOK  bool
	}{
		{"apply (op 2): after a cut at change 15 of 15: rows {}, want {a=0x1}", 3, true},
		{"apply (op 3): sqlite3 exited running \"PRAGMA integrity_check;\": Error: in prepare, database disk image is malformed (11)", 4, true},
		{"apply (op 3): after a cut at change 9 of 20: integrity_check: [\"*** in database main ***\"]", 4, true},
		{"apply: sqlite3 exited running \"BEGIN; INSERT OR REPLACE INTO kv VALUES('a', '0.');\": Parse error near line 3: no such table: kv", 0, false},
	}
	for _, tt := range tests {
		if got, ok := sqliteMaxOps(errors.New(tt.failure)); got != tt.want || ok != tt.wantOK {
			t.Errorf("sqliteMaxOps(%q) = %d, %v, want %d, %v", tt.failure, got, ok, tt.want, tt.wantOK)
		}
	}
}

// TestSQLiteFindsLostCommit checks that a power cut loses a committed
// transaction in the modes that do not promise to keep one:
// synchronous=OFF never syncs, and in DELETE mode, synchronous=FULL
// does not sync the directory after it deletes the journal to commit,
// so a cut can bring back the journal and with it roll the commit back
// (https://sqlite.org/pragma.html#pragma_synchronous; EXTRA syncs it).
//
// Each lost row is written as a txtar replay to the test's artifact
// directory (go test -artifacts keeps it) and replayed 10 times. A
// damaged database, which sqlite3 may refuse to open, is not.
func TestSQLiteFindsLostCommit(t *testing.T) {
	fix := sqliteFixture(t)
	for _, name := range []string{"delete-off", "wal-off", "delete"} {
		t.Run(name, func(t *testing.T) {
			mode := sqliteModeNamed(t, name)
			_, seed := checkFinds(t, "TestSQLiteLosesCommit", sqliteMachine(fix, mode, new(sqliteStats), nil), sqliteMaxOps, "LINUXTEST_SQLITE_MODE="+name)
			checkLostCommitReplay(t, fix, mode, name, seed)
		})
	}
}

// checkLostCommitReplay reruns the shrunk input seed in mode and, if it
// loses a row, writes the loss as a txtar replay and checks it replays.
func checkLostCommitReplay(t *testing.T, fix *Fixture, mode sqliteMode, name string, seed []byte) {
	t.Helper()
	var spec *TxtarSpec
	r := sqliteMachine(fix, mode, new(sqliteStats), func(s TxtarSpec) { spec = &s }).Exec(seed)
	// The skip follows the kind checkFinds classified, not a missing
	// replay: a lost row without one still fails.
	if r.Failure != nil {
		if kind := sqliteFailureKind(r.Failure); kind == sqliteDamaged {
			t.Logf("failure kind %q: no txtar replay written, as a replay covers only a lost row: %v", kind, r.Failure)
			return
		}
	}
	if r.Failure == nil || spec == nil {
		t.Fatalf("shrunk input %x: failure %v, replay %v; want both", seed, r.Failure, spec != nil)
	}
	spec.Comment = fmt.Sprintf("SQLite in %s mode (%s) loses a commit to a power cut:\n%v\nreplay: LINUXTEST_SQLITE=1 go test -run TestSQLiteReplayLostCommit -sqlite.txtar=FILE", name, mode.pragmas(mode.synchronous), r.Failure)
	spec.Records = r.Records
	archive, err := ExportTxtar(*spec)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.ArtifactDir(), "sqlite-lost-commit-"+name+".txtar")
	if err := os.WriteFile(file, archive, 0o666); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s (%d bytes)", file, len(archive))
	checkReplayLostCommit(t, fix, archive, name == "delete")
}

var sqliteTxtar = flag.String("sqlite.txtar", "", "txtar file for TestSQLiteReplayLostCommit to replay in place of the one it makes")

// TestSQLiteReplayLostCommit makes a txtar replay of a lost commit in
// DELETE mode with synchronous=FULL: put a=0x1, commit, and a power cut
// after the latest change, keeping no unsynced bytes. It replays it 10
// times, and checks that it does not replay with a different
// expected.txt or without the rollback journal. With -sqlite.txtar it
// replays that file instead, such as one TestSQLiteFindsLostCommit
// wrote.
func TestSQLiteReplayLostCommit(t *testing.T) {
	fix := sqliteFixture(t)
	if *sqliteTxtar != "" {
		archive, err := os.ReadFile(*sqliteTxtar)
		if err != nil {
			t.Fatal(err)
		}
		checkReplayLostCommit(t, fix, archive, bytes.Contains(archive, []byte("journal_mode=DELETE; PRAGMA synchronous=FULL;")))
		return
	}

	mode := sqliteModeNamed(t, "delete")
	var spec *TxtarSpec
	m := sqliteMachine(fix, mode, new(sqliteStats), func(s TxtarSpec) { spec = &s })
	init := m.Init
	m.Init = func(t *fuzztape.T) *sqliteState {
		s := init(t)
		p := sqlitePut{"a", 0, 1}
		s.change(p.key, p.value())
		s.commit()
		s.powerCut(0, 0)
		return s
	}
	r := m.Exec(nil)
	if r.Failure == nil || spec == nil {
		t.Fatalf("put %v, commit, powercut n=0: failure %v, replay %v; want both", sqlitePut{"a", 0, 1}, r.Failure, spec != nil)
	}
	spec.Comment = fmt.Sprintf("SQLite in delete mode (%s) loses a commit to a power cut:\n%v\nops: put a=0x1, commit, powercut n=0 keep=0/4", mode.pragmas(mode.synchronous), r.Failure)
	archive, err := ExportTxtar(*spec)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.ArtifactDir(), "sqlite-lost-commit-delete.txtar")
	if err := os.WriteFile(file, archive, 0o666); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s (%d bytes)", file, len(archive))
	checkReplayLostCommit(t, fix, archive, true)

	const marker = "-- expected.txt --\n"
	k := bytes.LastIndex(archive, []byte(marker))
	if k < 0 {
		t.Fatalf("no %q in the archive", marker)
	}
	tampered := append(slices.Clip(archive[:k+len(marker)]), "ok\n1\na=0.\n"...)
	if err := ReplayTxtar(context.Background(), fix, linux.Config{}, tampered); err == nil {
		t.Fatalf("replay with the commit in expected.txt matched too")
	} else {
		t.Logf("with the commit in expected.txt, as wanted, it does not: %v", err)
	}
}

// checkReplayLostCommit checks that archive replays 10 times out of 10,
// and, if it holds a rollback journal, that it does not replay without
// one: the journal is what loses the commit. If journal is set, the
// archive must hold one.
func checkReplayLostCommit(t *testing.T, fix *Fixture, archive []byte, journal bool) {
	t.Helper()
	ctx := context.Background()
	for i := range 10 {
		if err := ReplayTxtar(ctx, fix, linux.Config{}, archive); err != nil {
			t.Fatalf("replay %d: %v", i+1, err)
		}
	}
	t.Logf("replayed 10/10")
	if noJournal, ok := dropTxtarFile(archive, "files/db-journal.b64"); ok {
		err := ReplayTxtar(ctx, fix, linux.Config{}, noJournal)
		if err == nil {
			t.Fatalf("replay without the journal reproduced the loss too")
		}
		t.Logf("without the journal, as wanted, it does not: %v", err)
	} else if journal {
		t.Fatalf("no rollback journal to replay without")
	}
}

// dropTxtarFile returns archive without the named file, and whether it
// had a non-empty one.
func dropTxtarFile(archive []byte, name string) ([]byte, bool) {
	marker := []byte("-- " + name + " --\n")
	i := bytes.Index(archive, marker)
	if i < 0 {
		return archive, false
	}
	rest := archive[i+len(marker):]
	n := bytes.Index(rest, []byte("\n-- "))
	if n < 0 {
		n = len(rest)
	} else {
		n++
	}
	if len(bytes.TrimSpace(rest[:n])) == 0 {
		return archive, false
	}
	return slices.Concat(archive[:i], rest[n:]), true
}

func TestSQLiteLosesCommit(t *testing.T) {
	if !isChild("TestSQLiteLosesCommit") {
		t.Skip("run by TestSQLiteFindsLostCommit")
	}
	stats := new(sqliteStats)
	sqliteMachine(sqliteFixture(t), sqliteModeNamed(t, os.Getenv("LINUXTEST_SQLITE_MODE")), stats, nil).Run(t, 200)
	t.Logf("%v", stats)
}
