package linuxtest

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// An Op is a kind of change to an [FS], as a set of bits.
type Op uint8

const (
	OpWrite  Op = 1 << iota // WriteFile: a guest write(2), or the create of a file
	OpMkdir                 // Mkdir
	OpRemove                // Remove: a guest unlink(2) or rmdir(2)
	OpRename                // Rename: a guest rename(2)
	OpSync                  // Sync: a guest fsync(2) or fdatasync(2)

	OpAll = OpWrite | OpMkdir | OpRemove | OpRename | OpSync
)

var opNames = []string{"write", "mkdir", "remove", "rename", "sync"}

func (op Op) String() string {
	var names []string
	for i, name := range opNames {
		if op&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, "|")
}

// An Event is one change the guest asked of an [FS], in the order asked.
type Event struct {
	Op      Op
	Name    string
	OldName string // for OpRename, the name renamed from
	Size    int    // for OpWrite, the file's size after the write
	Err     error  // the injected error, if the change failed
}

// An entry is a file or directory: what one name or, after a rename,
// several, durable and not, refer to.
type entry struct {
	data    []byte
	prev    []byte // contents before the latest write
	wrote   bool   // a write since the last power cut
	synced  []byte // data as of the latest Sync of the file
	minSize int    // shortest length since that Sync, including the synced length
	mode    fs.FileMode
	modTime time.Time

	// For a directory, the names in it as of its latest Sync, by base
	// name. A rename moves them with the directory.
	names map[string]*entry
}

func (e *entry) isDir() bool { return e.mode.IsDir() }

// An FS is a writable in-memory file system for a linux.Mount: the
// guest reads and changes it, and the test can make the guest's changes
// fail, see them, and lose or damage them as a power cut would.
//
// go-linux turns each guest write(2) into a WriteFile of the whole
// file, and each fsync(2) into a Sync. An FS keeps what the guest made
// durable apart from what it only wrote: syncing a file makes its
// contents durable, and syncing a directory makes the names in it
// durable, as they are then. A create, remove or rename is durable only
// once its directory is synced. The durable names in a directory are
// its own, as on a disk: they move with it when it is renamed. [FS.PowerCut] drops what was not
// durable, at any point in the changes so far. [FS.Tear] and
// [FS.Corrupt] instead damage the latest write to a file.
//
// An FS keeps its contents when the machine using it is closed, so a
// test can damage it and mount it on a machine restored from a
// [Fixture], as a disk that survived a power cut.
//
// The zero value is not usable; use [NewFS]. An FS may be used from
// several goroutines at once.
type FS struct {
	mu      sync.Mutex
	entries map[string]*entry
	events  []Event

	// hist[i] is the state before events[base+i]: the changes since
	// the latest power cut, at which a power cut may happen.
	hist []fsState
	base int

	failOps    Op
	failPrefix string
	failErr    error
}

// modTime is the modification time of every file: fixed, so that what
// the guest sees does not depend on the host's clock.
var modTime = time.Unix(1, 0)

// NewFS returns an empty FS.
func NewFS() *FS {
	root := &entry{mode: fs.ModeDir | 0o755, modTime: modTime}
	return &FS{
		entries: map[string]*entry{".": root},
	}
}

// An fsState is a copy of an FS's names and their entries.
type fsState struct {
	entries map[string]*entry
}

// state returns a copy of f's names and entries, and of the entries
// their directories' durable names refer to, which later changes to f
// do not affect. Entries shared by several names stay shared. The
// contents are not copied: the FS never changes a slice it has stored,
// nor a directory's map of durable names. f.mu is held.
func (f *FS) state() fsState {
	copies := map[*entry]*entry{}
	var clone func(e *entry) *entry
	clone = func(e *entry) *entry {
		if c, ok := copies[e]; ok {
			return c
		}
		c := new(entry)
		*c = *e
		copies[e] = c
		if e.names != nil {
			c.names = make(map[string]*entry, len(e.names))
			for name, d := range e.names {
				c.names[name] = clone(d)
			}
		}
		return c
	}
	entries := make(map[string]*entry, len(f.entries))
	for name, e := range f.entries {
		entries[name] = clone(e)
	}
	return fsState{entries: entries}
}

// Fail makes every later change in ops to a name with the given prefix
// fail with err, which the guest sees as its system call's errno (EIO
// for an error that is not a syscall.Errno). It replaces what an
// earlier Fail armed; Fail(0, "", nil) makes changes succeed again.
//
// The prefix is matched against slash-separated names relative to the
// mount, as "appendonlydir/" or "wal".
func (f *FS) Fail(ops Op, prefix string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failOps, f.failPrefix, f.failErr = ops, prefix, err
	if err == nil {
		f.failOps = 0
	}
}

// Events returns the changes asked so far, failed ones included, and
// those a power cut lost.
func (f *FS) Events() []Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.events)
}

// injected returns the armed error for op on name, and records the
// event and the state before it. f.mu is held.
func (f *FS) injected(ev Event) error {
	f.hist = append(f.hist, f.state())
	if f.failOps&ev.Op != 0 && (strings.HasPrefix(ev.Name, f.failPrefix) || ev.OldName != "" && strings.HasPrefix(ev.OldName, f.failPrefix)) {
		ev.Err = f.failErr
	}
	f.events = append(f.events, ev)
	return ev.Err
}

func pathErr(op, name string, err error) error {
	return &fs.PathError{Op: op, Path: name, Err: err}
}

// Open implements [fs.FS].
func (f *FS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, pathErr("open", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[name]
	if !ok {
		return nil, pathErr("open", name, fs.ErrNotExist)
	}
	if e.isDir() {
		return &dirFile{info: f.info(name, e), entries: f.readDir(name)}, nil
	}
	return &file{info: f.info(name, e), r: bytes.NewReader(slices.Clone(e.data))}, nil
}

// Stat implements [fs.StatFS].
func (f *FS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, pathErr("stat", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[name]
	if !ok {
		return nil, pathErr("stat", name, fs.ErrNotExist)
	}
	return f.info(name, e), nil
}

// ReadDir implements [fs.ReadDirFS].
func (f *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, pathErr("readdir", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[name]
	if !ok {
		return nil, pathErr("readdir", name, fs.ErrNotExist)
	}
	if !e.isDir() {
		return nil, pathErr("readdir", name, fs.ErrInvalid)
	}
	return f.readDir(name), nil
}

// ReadFile implements [fs.ReadFileFS].
func (f *FS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, pathErr("readfile", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[name]
	if !ok {
		return nil, pathErr("readfile", name, fs.ErrNotExist)
	}
	if e.isDir() {
		return nil, pathErr("readfile", name, fs.ErrInvalid)
	}
	return slices.Clone(e.data), nil
}

// WriteFile replaces the contents of the named file, creating it if
// needed. go-linux calls it for each guest write to the mount.
func (f *FS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if !fs.ValidPath(name) || name == "." {
		return pathErr("writefile", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if p, ok := f.entries[path.Dir(name)]; !ok || !p.isDir() {
		return pathErr("writefile", name, fs.ErrNotExist)
	}
	old, exists := f.entries[name]
	if exists && old.isDir() {
		return pathErr("writefile", name, fs.ErrInvalid)
	}
	if err := f.injected(Event{Op: OpWrite, Name: name, Size: len(data)}); err != nil {
		return pathErr("writefile", name, err)
	}
	if !exists {
		f.entries[name] = &entry{wrote: true, data: slices.Clone(data), mode: perm.Perm(), modTime: modTime}
		return nil
	}
	old.prev, old.wrote = old.data, true
	old.data = slices.Clone(data)
	old.minSize = min(old.minSize, len(data))
	old.mode = perm.Perm()
	return nil
}

// Mkdir creates a directory.
func (f *FS) Mkdir(name string, perm fs.FileMode) error {
	if !fs.ValidPath(name) || name == "." {
		return pathErr("mkdir", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.entries[name]; ok {
		return pathErr("mkdir", name, fs.ErrExist)
	}
	if p, ok := f.entries[path.Dir(name)]; !ok || !p.isDir() {
		return pathErr("mkdir", name, fs.ErrNotExist)
	}
	if err := f.injected(Event{Op: OpMkdir, Name: name}); err != nil {
		return pathErr("mkdir", name, err)
	}
	f.entries[name] = &entry{mode: fs.ModeDir | perm.Perm(), modTime: modTime}
	return nil
}

// Remove removes a file or an empty directory.
func (f *FS) Remove(name string) error {
	if !fs.ValidPath(name) || name == "." {
		return pathErr("remove", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[name]
	if !ok {
		return pathErr("remove", name, fs.ErrNotExist)
	}
	if e.isDir() && len(f.readDir(name)) > 0 {
		return pathErr("remove", name, fs.ErrExist)
	}
	if err := f.injected(Event{Op: OpRemove, Name: name}); err != nil {
		return pathErr("remove", name, err)
	}
	delete(f.entries, name)
	return nil
}

// Rename renames a file or a directory, replacing what newname named.
func (f *FS) Rename(oldname, newname string) error {
	if !fs.ValidPath(oldname) || oldname == "." || !fs.ValidPath(newname) || newname == "." {
		return pathErr("rename", oldname, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[oldname]
	if !ok {
		return pathErr("rename", oldname, fs.ErrNotExist)
	}
	if p, ok := f.entries[path.Dir(newname)]; !ok || !p.isDir() {
		return pathErr("rename", newname, fs.ErrNotExist)
	}
	if e.isDir() && strings.HasPrefix(newname, oldname+"/") {
		return pathErr("rename", newname, syscall.EINVAL)
	}
	if dst := f.entries[newname]; dst != nil {
		switch {
		case dst == e:
			return nil
		case e.isDir() && !dst.isDir():
			return pathErr("rename", newname, syscall.ENOTDIR)
		case !e.isDir() && dst.isDir():
			return pathErr("rename", newname, syscall.EISDIR)
		case dst.isDir() && len(f.readDir(newname)) != 0:
			return pathErr("rename", newname, syscall.ENOTEMPTY)
		}
	}
	if err := f.injected(Event{Op: OpRename, Name: newname, OldName: oldname}); err != nil {
		return pathErr("rename", oldname, err)
	}
	moved := map[string]*entry{newname: e}
	for k, c := range f.entries {
		if rest, ok := strings.CutPrefix(k, oldname+"/"); ok {
			moved[newname+"/"+rest] = c
			delete(f.entries, k)
		}
	}
	delete(f.entries, oldname)
	for k, c := range moved {
		f.entries[k] = c
	}
	return nil
}

// Sync makes the named file's contents durable, or for a directory, the
// names in it, as they are now. go-linux calls it for each guest
// fsync(2) or fdatasync(2) on the mount.
//
// A file's name is durable only once its directory is synced. A
// directory's durable names stay its own when it is renamed, so a
// renamed directory's synced files survive under its new name once
// that name is durable.
func (f *FS) Sync(name string) error {
	if !fs.ValidPath(name) {
		return pathErr("sync", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[name]
	if !ok {
		return pathErr("sync", name, fs.ErrNotExist)
	}
	if err := f.injected(Event{Op: OpSync, Name: name}); err != nil {
		return pathErr("sync", name, err)
	}
	if !e.isDir() {
		e.synced = e.data
		e.minSize = len(e.data)
		return nil
	}
	names := map[string]*entry{}
	for k, c := range f.entries {
		if k != "." && path.Dir(k) == name {
			names[path.Base(k)] = c
		}
	}
	e.names = names
	return nil
}

// PowerCut makes f what a disk would hold after power failed just after
// the first n of the changes in [FS.Events]: of each file, its durable
// contents, under its durable names. The changes after the first n are
// lost, whether or not the guest saw them succeed.
//
// keep chooses how much of each file's unsynced contents survive
// nonetheless, as writes in flight at the cut may: given the number of
// bytes from the first one that differs from the durable contents to
// the end of the file, it returns how many of them, in order, to keep.
// Bytes appended after truncation count as new even if they match the
// old contents. Keeping any new bytes also keeps the truncation.
// A nil keep or a zero count leaves the durable contents unchanged.
//
// n must be at least the length of Events at the latest PowerCut: a
// power cut cannot happen before the one before it.
func (f *FS) PowerCut(n int, keep func(name string, unsynced int) int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n < f.base || n > len(f.events) {
		return fmt.Errorf("linuxtest: power cut after %d changes, want %d to %d", n, f.base, len(f.events))
	}
	st := fsState{entries: f.entries}
	if n < len(f.events) {
		st = f.hist[n-f.base]
	}
	// Walk the durable names from the root, parents before their
	// children. A file may survive under several names, as after a
	// rename synced in one directory but not the other; a directory
	// survives under the first name found, which also ends any cycle.
	root := st.entries["."]
	survived := map[*entry]*entry{root: {mode: root.mode, modTime: root.modTime}}
	entries := map[string]*entry{".": survived[root]}
	type durableDir struct {
		name string
		e    *entry
	}
	for dirs := []durableDir{{".", root}}; len(dirs) > 0; dirs = dirs[1:] {
		dir := dirs[0]
		d := survived[dir.e]
		d.names = map[string]*entry{}
		for _, base := range slices.Sorted(maps.Keys(dir.e.names)) {
			e := dir.e.names[base]
			name := path.Join(dir.name, base)
			c, ok := survived[e]
			if ok && e.isDir() {
				continue
			}
			if !ok {
				c = &entry{mode: e.mode, modTime: e.modTime}
				if !e.isDir() {
					c.data = e.kept(name, keep)
					c.synced = c.data
					c.minSize = len(c.data)
				}
				survived[e] = c
			}
			entries[name] = c
			d.names[base] = c
			if e.isDir() {
				dirs = append(dirs, durableDir{name, e})
			}
		}
	}
	f.entries = entries
	f.hist = nil
	f.base = len(f.events)
	return nil
}

// kept returns the contents a power cut leaves of e.
func (e *entry) kept(name string, keep func(string, int) int) []byte {
	// A retained write cannot bring back a truncated suffix.
	synced, data := e.synced[:e.minSize], e.data
	lo := 0
	for lo < len(synced) && synced[lo] == data[lo] {
		lo++
	}
	if lo == len(data) && len(data) == len(e.synced) || keep == nil {
		return e.synced
	}
	m := min(max(keep(name, len(data)-lo), 0), len(data)-lo)
	if m == 0 {
		return e.synced
	}
	out := slices.Clone(data[:lo+m])
	if len(synced) > lo+m {
		out = append(out, synced[lo+m:]...)
	}
	return out
}

// Chmod changes the mode of the named file.
func (f *FS) Chmod(name string, mode fs.FileMode) error {
	if !fs.ValidPath(name) {
		return pathErr("chmod", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[name]
	if !ok {
		return pathErr("chmod", name, fs.ErrNotExist)
	}
	e.mode = e.mode&fs.ModeDir | mode.Perm()
	return nil
}

// Chtimes changes the modification time of the named file. A zero
// mtime leaves it as it is.
func (f *FS) Chtimes(name string, _, mtime time.Time) error {
	if !fs.ValidPath(name) {
		return pathErr("chtimes", name, fs.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[name]
	if !ok {
		return pathErr("chtimes", name, fs.ErrNotExist)
	}
	if !mtime.IsZero() {
		e.modTime = mtime
	}
	return nil
}

// grown returns the named file's entry and its size before its latest
// write, if that write appended to it. f.mu is held.
func (f *FS) grown(name string) (*entry, int, bool) {
	e, ok := f.entries[name]
	if !ok || e.isDir() {
		return nil, 0, false
	}
	prev := e.prev
	if !e.wrote || len(e.data) <= len(prev) || !bytes.HasPrefix(e.data, prev) {
		return nil, 0, false
	}
	return e, len(prev), true
}

// Tear cuts the latest write to the named file short, as a power cut in
// the middle of it would: of the bytes it appended, only a strict prefix
// remains, chosen by n. It reports the file's new size, and false (doing
// nothing) if that write did not append at least two bytes.
func (f *FS) Tear(name string, n int) (size int, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, prev, ok := f.grown(name)
	if !ok || len(e.data)-prev < 2 {
		return 0, false
	}
	rem := n % (len(e.data) - prev - 1)
	if rem < 0 {
		rem = -rem
	}
	cut := prev + 1 + rem
	e.data = e.data[:cut:cut]
	e.minSize = min(e.minSize, cut)
	return cut, true
}

// Corrupt flips the bits of mask in one byte the latest write to the
// named file appended, chosen by n, as a sector damaged in a power cut
// would. A zero mask is 0x55. It reports false (doing nothing) if that
// write appended nothing.
func (f *FS) Corrupt(name string, n int, mask byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, prev, ok := f.grown(name)
	if !ok {
		return false
	}
	if mask == 0 {
		mask = 0x55
	}
	rem := n % (len(e.data) - prev)
	if rem < 0 {
		rem = -rem
	}
	e.data = slices.Clone(e.data)
	e.data[prev+rem] ^= mask
	return true
}

func (f *FS) info(name string, e *entry) fs.FileInfo {
	base := path.Base(name)
	if name == "." {
		base = "."
	}
	return &fileInfo{name: base, size: int64(len(e.data)), mode: e.mode, modTime: e.modTime}
}

func (f *FS) readDir(dir string) []fs.DirEntry {
	prefix := dir + "/"
	if dir == "." {
		prefix = ""
	}
	var names []string
	for k := range f.entries {
		if rest, ok := strings.CutPrefix(k, prefix); ok && k != "." && rest != "" && !strings.Contains(rest, "/") {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	out := make([]fs.DirEntry, len(names))
	for i, k := range names {
		out[i] = fs.FileInfoToDirEntry(f.info(k, f.entries[k]))
	}
	return out
}

type fileInfo struct {
	name    string
	size    int64
	mode    fs.FileMode
	modTime time.Time
}

func (fi *fileInfo) Name() string       { return fi.name }
func (fi *fileInfo) Size() int64        { return fi.size }
func (fi *fileInfo) Mode() fs.FileMode  { return fi.mode }
func (fi *fileInfo) ModTime() time.Time { return fi.modTime }
func (fi *fileInfo) IsDir() bool        { return fi.mode.IsDir() }
func (fi *fileInfo) Sys() any           { return nil }

type file struct {
	info fs.FileInfo
	r    *bytes.Reader
}

func (f *file) Stat() (fs.FileInfo, error)                { return f.info, nil }
func (f *file) Read(p []byte) (int, error)                { return f.r.Read(p) }
func (f *file) ReadAt(p []byte, off int64) (int, error)   { return f.r.ReadAt(p, off) }
func (f *file) Seek(off int64, whence int) (int64, error) { return f.r.Seek(off, whence) }
func (f *file) Close() error                              { return nil }

type dirFile struct {
	info    fs.FileInfo
	entries []fs.DirEntry
	off     int
}

func (d *dirFile) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *dirFile) Read([]byte) (int, error)   { return 0, io.EOF }
func (d *dirFile) Close() error               { return nil }

func (d *dirFile) ReadDir(n int) ([]fs.DirEntry, error) {
	rest := d.entries[d.off:]
	if n <= 0 {
		d.off = len(d.entries)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	rest = rest[:min(n, len(rest))]
	d.off += len(rest)
	return rest, nil
}
