package guestfs

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"strings"
	"testing"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func TestPrepare(t *testing.T) {
	for _, name := range []string{"", "/", "/.", "f", "/tmp/./f", "/tmp//f", "/tmp/../f", "/f\x00", "/f/", "/tmp/f"} {
		s := Setup{CleanPaths: []string{"/tmp/f"}, Files: []File{{Path: name}}}
		if _, err := s.Prepare(); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	mode := fs.ModeDir
	if _, err := (Setup{Files: []File{{Path: "/x", Mode: &mode}}}).Prepare(); err == nil {
		t.Error("accepted directory mode")
	}
}

func TestApply(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	ctx := t.Context()
	vm, err := linux.New(linux.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer vm.Close()
	run := func(script string) string {
		t.Helper()
		r, err := vm.Exec(ctx, "sh", "-c", script)
		if err != nil || r.ExitCode != 0 {
			t.Fatalf("%s: %+v, %v", script, r, err)
		}
		return r.Stdout
	}
	prepare := func(s Setup) *Plan {
		t.Helper()
		p, err := s.Prepare()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	run("printf old >/tmp/boot && printf stale >/tmp/input && chmod 644 /tmp/input")
	want := Digest{0o644, 3, sha256.Sum256([]byte("old"))}
	s := Setup{CleanPaths: []string{"/tmp/boot"}}
	old, err := prepare(s).Apply(ctx, vm)
	if err == nil || !strings.Contains(err.Error(), "sha256") || old["/tmp/boot"] != want {
		t.Fatalf("preexisting file: %v, %v", old, err)
	}
	mode := fs.FileMode(0)
	data := []byte("new")
	s.Files = []File{{Path: "/tmp/input", Data: data, Mode: &mode}}
	s.ForceUnlink = true
	p := prepare(s)
	mode = 0o755
	data[0] = 'x'
	s.CleanPaths[0] = "/tmp/other"
	old, err = p.Apply(ctx, vm)
	if err != nil || old["/tmp/boot"] != want {
		t.Fatalf("unlink: %v, %v", old, err)
	}
	if got := run("test ! -e /tmp/boot && stat -c %a /tmp/input && cat /tmp/input"); got != "0\nnew" {
		t.Fatalf("mode and contents = %q", got)
	}
	run("echo testreader:x:1234:1234::/tmp:/bin/sh >>/etc/passwd")
	cmd := vm.Command("cat", "/tmp/input")
	cmd.User = "testreader"
	if out, err := cmd.CombinedOutput(ctx); err == nil || !strings.Contains(string(out), "Permission denied") {
		t.Fatalf("non-root read of mode 0000: %q, %v", out, err)
	}
	for _, script := range []string{"printf bad >/tmp/input", "chmod 777 /tmp/input", "touch /tmp/missing"} {
		p := prepare(Setup{Files: []File{{Path: "/tmp/input", Data: []byte("new")}}, CleanPaths: []string{"/tmp/missing"},
			Hook: func(context.Context, *linux.Machine) error { run(script); return nil },
		})
		if _, err := p.Apply(ctx, vm); err == nil {
			t.Errorf("missed change from %q", script)
		}
	}
	run("ln -s /tmp/input /tmp/link")
	if _, err := prepare(Setup{Files: []File{{Path: "/tmp/link"}}}).Apply(ctx, vm); err == nil {
		t.Error("accepted symlink")
	}
}

func TestCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := new(Plan).Apply(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Apply: %v", err)
	}
}

func TestVerifyLargeFile(t *testing.T) {
	ctx := t.Context()
	vm, err := linux.New(linux.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer vm.Close()
	data := make([]byte, readChunk+1)
	data[readChunk] = 1
	plan, err := (Setup{Files: []File{
		{Path: "/tmp/large", Data: data},
		{Path: "/tmp/small", Data: []byte("small")},
	}}).Prepare()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Apply(ctx, vm); err != nil {
		t.Fatal(err)
	}
}
