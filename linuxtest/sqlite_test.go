package linuxtest

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	linux "github.com/goccy/go-linux"
	lnet "github.com/goccy/go-linux/net"
	"github.com/goccy/go-linux/oci"
	"github.com/tmc/fuzztape"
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
		t.Fatalf("after a cut at change %d of %d: rows %s, want %s", cut-base, before-base, rowString(got), rowString(committed))
	}
	s.durable = committed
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

func sqliteMachine(fix *Fixture, mode sqliteMode, stats *sqliteStats) fuzztape.Machine[*sqliteState] {
	return fuzztape.Machine[*sqliteState]{
		Name: "FuzzSQLite-" + mode.name,
		Init: func(t *fuzztape.T) *sqliteState {
			s := &sqliteState{t: t, fix: fix, mode: mode, fs: NewFS(), durable: map[string]string{}, stats: stats}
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
			sqliteMachine(fix, sqliteModeNamed(t, name), stats).Run(t, iters(100))
			t.Logf("%v; %v per case", stats, time.Since(start)/time.Duration(max(stats.cases, 1)))
		})
	}
}

// TestSQLiteFindsLostCommit checks that a power cut loses a committed
// transaction in the modes that do not promise to keep one:
// synchronous=OFF never syncs, and in DELETE mode, synchronous=FULL
// does not sync the directory after it deletes the journal to commit,
// so a cut can bring back the journal and with it roll the commit back
// (https://sqlite.org/pragma.html#pragma_synchronous; EXTRA syncs it).
func TestSQLiteFindsLostCommit(t *testing.T) {
	fix := sqliteFixture(t)
	for _, name := range []string{"delete-off", "wal-off", "delete"} {
		t.Run(name, func(t *testing.T) {
			// put, commit, powercut.
			checkFinds(t, "TestSQLiteLosesCommit", sqliteMachine(fix, sqliteModeNamed(t, name), new(sqliteStats)), 3, "LINUXTEST_SQLITE_MODE="+name)
		})
	}
}

func TestSQLiteLosesCommit(t *testing.T) {
	if !isChild("TestSQLiteLosesCommit") {
		t.Skip("run by TestSQLiteFindsLostCommit")
	}
	stats := new(sqliteStats)
	sqliteMachine(sqliteFixture(t), sqliteModeNamed(t, os.Getenv("LINUXTEST_SQLITE_MODE")), stats).Run(t, 200)
	t.Logf("%v", stats)
}
