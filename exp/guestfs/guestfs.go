package guestfs

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	linux "github.com/goccy/go-linux"
)

// File describes a regular file. Its parent directory must already exist.
type File struct {
	Path string
	Data []byte
	Mode *fs.FileMode // permission bits only. Nil means 0644.
}

// Setup describes the files to install and the paths that must be absent.
// All paths must be distinct, absolute and clean.
type Setup struct {
	Files       []File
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
	clean  []string
	unlink bool
	hook   func(context.Context, *linux.Machine) error
}

type file struct {
	path string
	data []byte
	want Digest
}

// Prepare checks the paths and modes and copies the file contents.
// The hook itself is shared, including any variables it captures.
func (s Setup) Prepare() (*Plan, error) {
	p := &Plan{clean: slices.Clone(s.CleanPaths), unlink: s.ForceUnlink, hook: s.Hook}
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
		data := slices.Clone(f.Data)
		p.files = append(p.files, file{f.Path, data, Digest{mode, int64(len(data)), sha256.Sum256(data)}})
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
	if len(p.clean) != 0 || len(p.files) != 0 {
		g, err = vm.FS(ctx)
		if err != nil {
			return nil, fmt.Errorf("guestfs: open: %w", err)
		}
		defer func() { err = errors.Join(err, g.Close()) }()
	}
	for _, path := range p.clean {
		d, err := read(g, path)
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
	for _, f := range p.files {
		name := f.path[1:]
		if _, err := regular(g, f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return old, err
		}
		if err := g.WriteFile(name, f.data, f.want.Mode); err != nil {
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
	for _, f := range p.files {
		got, err := read(g, f.path)
		if err != nil {
			return old, fmt.Errorf("guestfs: verify %s: %w", f.path, err)
		}
		if got != f.want {
			return old, fmt.Errorf("guestfs: %s: got %04o %d %x, want %04o %d %x (mode, size, sha256)",
				f.path, got.Mode, got.Size, got.SHA256, f.want.Mode, f.want.Size, f.want.SHA256)
		}
	}
	for _, path := range p.clean {
		if _, err := g.Lstat(path[1:]); err == nil {
			return old, fmt.Errorf("guestfs: %s exists after setup", path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return old, err
		}
	}
	return old, ctx.Err()
}

func regular(g *linux.FS, path string) (fs.FileInfo, error) {
	info, err := g.Lstat(path[1:])
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("guestfs: %s is not a regular file", path)
	}
	return info, err
}

func read(g *linux.FS, path string) (Digest, error) {
	info, err := regular(g, path)
	if err != nil {
		return Digest{}, err
	}
	f, err := g.Open(path[1:])
	if err != nil {
		return Digest{}, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return Digest{}, errors.Join(err, f.Close())
	}
	return Digest{info.Mode(), info.Size(), [sha256.Size]byte(h.Sum(nil))}, f.Close()
}
