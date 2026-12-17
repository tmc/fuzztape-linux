package guestfs

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// File describes a regular file. Its parent must exist or
// appear in [Setup].Directories.
type File struct {
	Path   string
	Data   []byte
	Mode   *fs.FileMode // permission bits only. Nil means 0644.
	Owner  *Identity
	Denied bool // Reader must get permission denied instead of Data.
}

// Setup describes the files to install and the paths that must be absent.
// All paths must be distinct, absolute and clean.
type Setup struct {
	Files       []File
	Directories []Directory
	Reader      *Identity // verify the configured command user and its view after setup
	CleanPaths  []string
	ForceUnlink bool                                        // remove existing regular files at CleanPaths
	Hook        func(context.Context, *linux.Machine) error // after installation, before verification
}

// Digest describes the permissions, length and content of a regular file.
type Digest struct {
	Mode   fs.FileMode
	Size   int64
	SHA256 [sha256.Size]byte
}

// Plan is a snapshot of a [Setup]. The zero plan does nothing.
type Plan struct {
	files  []file
	dirs   []Directory
	reader *Identity
	clean  []string
	unlink bool
	hook   func(context.Context, *linux.Machine) error
}

type file struct {
	path   string
	data   []byte
	want   Digest
	owner  *Identity
	denied bool
}

// Prepare checks the paths and modes and copies the file contents.
// The hook itself is shared, including any variables it captures.
func (s Setup) Prepare() (*Plan, error) {
	p := &Plan{
		dirs: slices.Clone(s.Directories), reader: copyID(s.Reader),
		clean: slices.Clone(s.CleanPaths), unlink: s.ForceUnlink, hook: s.Hook,
	}
	// The kernel reserves all-ones for "leave unchanged" in chown.
	if err := checkID(s.Reader); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	check := func(path string) error {
		name, abs := strings.CutPrefix(path, "/")
		if !abs || name == "." || !fs.ValidPath(name) || strings.ContainsRune(name, 0) {
			return fmt.Errorf("guestfs: invalid path %q", path)
		}
		if seen[path] {
			return fmt.Errorf("guestfs: duplicate path %q", path)
		}
		seen[path] = true
		return nil
	}
	for _, path := range p.clean {
		if err := check(path); err != nil {
			return nil, err
		}
	}
	dirs := make(map[string]bool)
	checkParent := func(name string) error {
		for dir := path.Dir(name); dir != "/"; dir = path.Dir(dir) {
			if seen[dir] && !dirs[dir] {
				return fmt.Errorf("guestfs: %s cannot contain %s", dir, name)
			}
		}
		return nil
	}
	for i, d := range p.dirs {
		if err := check(d.Path); err != nil {
			return nil, err
		}
		if d.Mode != d.Mode.Perm() {
			return nil, fmt.Errorf("guestfs: invalid directory permissions %o for %s", d.Mode, d.Path)
		}
		if err := checkID(d.Owner); err != nil {
			return nil, err
		}
		p.dirs[i].Owner = copyID(d.Owner)
		dirs[d.Path] = !d.Empty
	}
	slices.SortFunc(p.dirs, func(a, b Directory) int { return strings.Compare(a.Path, b.Path) })
	for _, f := range s.Files {
		if err := check(f.Path); err != nil {
			return nil, err
		}
		mode := fs.FileMode(0o644)
		if f.Mode != nil {
			mode = *f.Mode
		}
		if mode != mode.Perm() {
			return nil, fmt.Errorf("guestfs: invalid permissions %o for %s", mode, f.Path)
		}
		if err := checkID(f.Owner); err != nil {
			return nil, err
		}
		data := slices.Clone(f.Data)
		if f.Denied && p.reader == nil {
			return nil, fmt.Errorf("guestfs: denied file %s needs a reader", f.Path)
		}
		p.files = append(p.files, file{f.Path, data, Digest{mode, int64(len(data)), sha256.Sum256(data)}, copyID(f.Owner), f.Denied})
	}
	for _, d := range p.dirs {
		if err := checkParent(d.Path); err != nil {
			return nil, err
		}
	}
	for _, f := range p.files {
		if err := checkParent(f.path); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// Apply checks or removes pre-existing files at the clean paths, writes
// the files, runs the hook and checks all paths again. It reports any
// regular files encountered at the clean paths, even on error.
// It refuses to replace or remove symbolic links and other nonregular files.
func (p *Plan) Apply(ctx context.Context, vm *linux.Machine) (old map[string]Digest, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var g *linux.FS
	if len(p.clean)+len(p.files)+len(p.dirs) > 0 {
		g, err = vm.FS(ctx)
		if err != nil {
			return nil, fmt.Errorf("guestfs: open: %w", err)
		}
		defer func() { err = errors.Join(err, g.Close()) }()
	}
	var cleanBuf []byte
	for _, path := range p.clean {
		d, err := read(g, path, nil, &cleanBuf)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return old, err
		}
		if old == nil {
			old = make(map[string]Digest)
		}
		old[path] = d
		if !p.unlink {
			return old, fmt.Errorf("guestfs: %s already exists (size %d, sha256 %x)", path, d.Size, d.SHA256)
		}
		if err := g.Remove(path[1:]); err != nil {
			return old, err
		}
	}
	for _, d := range p.dirs {
		name := d.Path[1:]
		info, err := g.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := g.Mkdir(name, d.Mode); err != nil {
				return old, err
			}
		case err != nil:
			return old, err
		case !info.IsDir():
			return old, fmt.Errorf("guestfs: %s is not a directory", d.Path)
		}
		if err := chown(g, d.Path, d.Owner); err != nil {
			return old, err
		}
		if err := g.Chmod(name, d.Mode); err != nil {
			return old, err
		}
	}
	for _, f := range p.files {
		name := f.path[1:]
		if _, err := regular(g, f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return old, err
		}
		if err := g.WriteFile(name, f.data, f.want.Mode); err != nil {
			return old, err
		}
		if err := chown(g, f.path, f.owner); err != nil {
			return old, err
		}
		if err := g.Chmod(name, f.want.Mode); err != nil {
			return old, err
		}
	}
	if p.hook != nil {
		if err := p.hook(ctx, vm); err != nil {
			return old, fmt.Errorf("guestfs: hook: %w", err)
		}
	}
	return old, p.verify(ctx, vm, g)
}

// Verify checks the prepared tree without installing files or running the
// hook. Use it after a restore to check a tree installed before snapshot.
func (p *Plan) Verify(ctx context.Context, vm *linux.Machine) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	g, err := vm.FS(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, g.Close()) }()
	return p.verify(ctx, vm, g)
}

func (p *Plan) verify(ctx context.Context, vm *linux.Machine, g *linux.FS) error {
	for _, d := range p.dirs {
		info, err := g.Lstat(d.Path[1:])
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode() != fs.ModeDir|d.Mode {
			return fmt.Errorf("guestfs: %s: got %v, want directory %04o", d.Path, info.Mode(), d.Mode)
		}
		if d.Empty {
			entries, err := g.ReadDir(d.Path[1:])
			if err != nil {
				return err
			}
			if len(entries) > 0 {
				return fmt.Errorf("guestfs: %s is not empty", d.Path)
			}
		}
		if err := checkOwner(info, d.Path, d.Owner); err != nil {
			return err
		}
	}
	var buf []byte
	for _, f := range p.files {
		got, err := read(g, f.path, f.owner, &buf)
		if err != nil {
			return fmt.Errorf("guestfs: verify %s: %w", f.path, err)
		}
		if got != f.want {
			return fmt.Errorf("guestfs: %s: got %04o %d %x, want %04o %d %x (mode, size, sha256)",
				f.path, got.Mode, got.Size, got.SHA256, f.want.Mode, f.want.Size, f.want.SHA256)
		}
	}
	for _, path := range p.clean {
		if _, err := g.Lstat(path[1:]); err == nil {
			return fmt.Errorf("guestfs: %s exists after setup", path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if p.reader != nil {
		return p.checkReader(ctx, vm)
	}
	return ctx.Err()
}

func regular(g *linux.FS, path string) (fs.FileInfo, error) {
	info, err := g.Lstat(path[1:])
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("guestfs: %s is not a regular file", path)
	}
	return info, err
}

// readChunk matches go-linux's hostprog wire.IOChunk (1 MiB) so large file
// verification does not fragment into 32 KiB io.Copy RPCs.
const readChunk = 1 << 20

func read(g *linux.FS, path string, owner *Identity, buf *[]byte) (Digest, error) {
	info, err := regular(g, path)
	if err != nil {
		return Digest{}, err
	}
	if err := checkOwner(info, path, owner); err != nil {
		return Digest{}, err
	}
	f, err := g.Open(path[1:])
	if err != nil {
		return Digest{}, err
	}
	need := int(min(max(info.Size(), 32<<10), readChunk))
	if len(*buf) < need {
		*buf = make([]byte, need)
	}
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, (*buf)[:need]); err != nil {
		return Digest{}, errors.Join(err, f.Close())
	}
	return Digest{info.Mode(), info.Size(), [sha256.Size]byte(h.Sum(nil))}, f.Close()
}
