package guestfs

import (
	"context"
	"io/fs"
	"strings"
	"testing"

	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func TestTree(t *testing.T) {
	ctx := t.Context()
	user := Identity{4567, 4567}
	mode := fs.FileMode(0600)
	s := Setup{
		Directories: []Directory{{Path: "/tmp/tree/empty", Mode: 0755, Empty: true}, {Path: "/tmp/tree", Mode: 0750, Owner: &user}},
		Files:       []File{{Path: "/tmp/tree/a $", Data: []byte("a\x00b"), Mode: &mode, Owner: &user}, {Path: "/tmp/tree/secret", Data: []byte("x"), Mode: &mode, Owner: &Identity{}, Denied: true}},
		CleanPaths:  []string{"/tmp/tree/missing", "/tmp/tree/empty/file"}, Reader: &user,
	}
	p, err := s.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	digest := p.SHA256()
	user.GID = 12
	other, err := s.Prepare()
	if err != nil || digest != p.SHA256() || digest == other.SHA256() {
		t.Fatalf("mutable or incomplete digest: %v", err)
	}
	f, err := linuxtest.NewFixture(ctx, linux.Config{}, func(ctx context.Context, vm *linux.Machine) error {
		return vm.Command("sh", "-c", "echo reader:x:4567:4567::/tmp:/bin/sh >>/etc/passwd").Run(ctx)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg := linux.Config{Process: linux.ProcessConfig{User: "reader", WorkDir: "/tmp"}}
	for _, script := range []string{"mkdir /tmp/tree/missing", "touch /tmp/tree/empty/extra", "chmod 644 /tmp/tree/secret", "chown 0:0 '/tmp/tree/a $'"} {
		vm, err := f.Restore(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer vm.Close()
		if _, err := p.Apply(ctx, vm); err != nil {
			t.Fatal(err)
		}
		if err := p.Verify(ctx, vm); err != nil {
			t.Fatal(err)
		}
		cmd := vm.Command("sh", "-c", script)
		cmd.User = "root"
		if out, err := cmd.CombinedOutput(ctx); err != nil {
			t.Fatalf("%s: %s: %v", script, out, err)
		}
		if err := p.Verify(ctx, vm); err == nil {
			t.Fatalf("missed %s", script)
		}
	}
}

func TestMissingPasswd(t *testing.T) {
	ctx := t.Context()
	f, err := linuxtest.NewFixture(ctx, linux.Config{}, func(ctx context.Context, vm *linux.Machine) error {
		p, err := (Setup{CleanPaths: []string{"/etc/passwd", "/etc/group"}, ForceUnlink: true}).Prepare()
		if err != nil {
			return err
		}
		_, err = p.Apply(ctx, vm)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	mode := fs.FileMode(0600)
	reader := Identity{4567, 4567}
	plan, err := (Setup{
		Reader:     &reader,
		CleanPaths: []string{"/etc/passwd", "/etc/group"},
		Files: []File{
			{Path: "/tmp/owned", Data: []byte("ok"), Mode: &mode, Owner: &reader},
			{Path: "/tmp/private", Data: []byte("private"), Mode: &mode, Owner: &Identity{}, Denied: true},
		},
	}).Prepare()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		vm, err := f.Restore(linux.Config{Process: linux.ProcessConfig{User: "4567:4567", WorkDir: "/tmp"}})
		if err != nil {
			t.Fatal(err)
		}
		defer vm.Close()
		if _, err := plan.Apply(ctx, vm); err != nil {
			t.Fatal(err)
		}
		r, err := vm.Exec(ctx, "id", "-G")
		if err != nil || r != (linux.Result{Stdout: "4567\n"}) {
			t.Fatalf("groups: %+v %v", r, err)
		}
	}
}

func TestInvalidTree(t *testing.T) {
	for _, s := range []Setup{
		{Reader: &Identity{UID: ^uint32(0)}},
		{Files: []File{{Path: "/tmp/file", Owner: &Identity{GID: ^uint32(0)}}}},
		{Directories: []Directory{{Path: "/tmp", Mode: fs.ModeDir}}},
		{Directories: []Directory{{Path: "/tmp", Empty: true}}, Files: []File{{Path: "/tmp/f"}}},
		{CleanPaths: []string{"/tmp/no"}, Directories: []Directory{{Path: "/tmp/no/sub"}}},
		{Files: []File{{Path: "/tmp/x", Denied: true}}},
		{Files: []File{{Path: "/tmp/x"}, {Path: "/tmp/x/sub"}}},
	} {
		if _, err := s.Prepare(); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

func TestReaderAfterRestore(t *testing.T) {
	ctx := t.Context()
	cfg := linux.Config{System: linux.SystemConfig{Deterministic: true, Seed: 42}}
	mode := fs.FileMode(0600)
	s := Setup{Files: []File{{Path: "/tmp/private", Data: []byte("x"), Mode: &mode, Owner: &Identity{}}}}
	install, err := s.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	f, err := linuxtest.NewFixture(ctx, cfg, func(ctx context.Context, vm *linux.Machine) error {
		if err := vm.Command("sh", "-c", "echo reader:x:4567:4567::/tmp:/bin/sh >>/etc/passwd").Run(ctx); err != nil {
			return err
		}
		_, err := install.Apply(ctx, vm)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.Files[0].Denied = true
	s.Reader = &Identity{4567, 4567}
	check, err := s.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"reader", "reader", "root"} {
		vm, err := f.Restore(linux.Config{Process: linux.ProcessConfig{User: user, WorkDir: "/tmp"}})
		if err != nil {
			t.Fatal(err)
		}
		defer vm.Close()
		err = check.Verify(ctx, vm)
		if user == "reader" && err != nil {
			t.Fatal(err)
		}
		if user == "reader" {
			// Keep root metadata identical while changing the expected reader result.
			wrong := s
			wrong.Files = []File{s.Files[0]}
			wrong.Files[0].Denied = false
			bad, err := wrong.Prepare()
			if err != nil {
				t.Fatal(err)
			}
			if err := bad.Verify(ctx, vm); err == nil || !strings.Contains(err.Error(), "unexpected read") {
				t.Fatalf("accepted inaccessible file as readable: %v", err)
			}
		}
		if user == "root" && (err == nil || !strings.Contains(err.Error(), "reader identity")) {
			t.Fatalf("root: %v", err)
		}
	}
}
