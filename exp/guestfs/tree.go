package guestfs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// Identity identifies a guest user and primary group.
type Identity struct{ UID, GID uint32 }

func checkID(id *Identity) error {
	if id != nil && (id.UID == ^uint32(0) || id.GID == ^uint32(0) || int(id.UID) < 0 || int(id.GID) < 0) {
		return fmt.Errorf("guestfs: invalid identity %s", id.spec())
	}
	return nil
}

func copyID(id *Identity) *Identity {
	if id == nil {
		return nil
	}
	v := *id
	return &v
}

func (id Identity) spec() string { return fmt.Sprintf("%d:%d", id.UID, id.GID) }

// Directory describes a directory to create or check. Mode is exact,
// including zero. Empty requires an empty directory after setup.
type Directory struct {
	Path  string
	Mode  fs.FileMode
	Owner *Identity
	Empty bool
}

func chown(g *linux.FS, path string, owner *Identity) error {
	if owner == nil {
		return nil
	}
	return g.Lchown(path[1:], int(owner.UID), int(owner.GID))
}

func checkOwner(info fs.FileInfo, path string, owner *Identity) error {
	if owner == nil {
		return nil
	}
	stat, ok := info.Sys().(*linux.FileStat)
	if !ok {
		return fmt.Errorf("guestfs: %s: missing owner metadata", path)
	}
	got := Identity{stat.Uid, stat.Gid}
	if got != *owner {
		return fmt.Errorf("guestfs: %s: owner %s, want %s", path, got.spec(), owner.spec())
	}
	return nil
}

// Check the command user's view separately from linux.FS, which runs as root.
// Require the actual cat diagnostic. A failed exec is never a denied read.
func (p *Plan) checkReader(ctx context.Context, vm *linux.Machine) error {
	r, err := vm.Exec(ctx, "sh", "-c", "id -u && id -g")
	if err != nil {
		return fmt.Errorf("guestfs: reader identity: %w", err)
	}
	if r != (linux.Result{Stdout: fmt.Sprintf("%d\n%d\n", p.reader.UID, p.reader.GID)}) {
		return fmt.Errorf("guestfs: reader identity %+v, want %s", r, p.reader.spec())
	}
	for _, d := range p.dirs {
		r, err := vm.Exec(ctx, "test", "-d", d.Path)
		if err != nil {
			return fmt.Errorf("guestfs: reader directory %s: %w", d.Path, err)
		}
		if r != (linux.Result{}) {
			return fmt.Errorf("guestfs: reader cannot see directory %s: %+v", d.Path, r)
		}
	}
	check := func(path string, data []byte, reason string) error {
		r, err := vm.Exec(ctx, "cat", path)
		if err != nil {
			return fmt.Errorf("guestfs: reader %s: %w", path, err)
		}
		want := linux.Result{Stdout: string(data)}
		if reason != "" {
			want = linux.Result{ExitCode: 1, Stderr: fmt.Sprintf("cat: can't open '%s': %s\n", path, reason)}
		}
		if r != want {
			return fmt.Errorf("guestfs: reader %s: unexpected read (exit %d, signal %v, stderr %q)", path, r.ExitCode, r.Signal, r.Stderr)
		}
		return nil
	}
	for _, f := range p.files {
		reason := ""
		if f.denied {
			reason = "Permission denied"
		}
		if err := check(f.path, f.data, reason); err != nil {
			return err
		}
	}
	for _, path := range p.clean {
		if err := check(path, nil, "No such file or directory"); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// SHA256 identifies the declarative setup, including owner and reader checks.
// It excludes hook code, external resources and pre-existing guest state.
func (p *Plan) SHA256() [sha256.Size]byte {
	h := sha256.New()
	e := json.NewEncoder(h)
	// The records contain only strings, fixed-size numbers and booleans.
	e.Encode([]any{"guestfs/v1", p.reader, p.unlink, p.hook != nil})
	for _, d := range p.dirs {
		e.Encode([]any{"dir", d})
	}
	for _, f := range p.files {
		e.Encode([]any{"file", f.path, f.want, f.owner, f.denied})
	}
	for _, name := range p.clean {
		e.Encode([]any{"absent", name})
	}
	return [sha256.Size]byte(h.Sum(nil))
}
