package crashdisk

import (
	"strings"
	"testing"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func TestGuest(t *testing.T) {
	if testing.Short() {
		t.Skip("boots guest machines")
	}
	d, err := New(make([]byte, 4<<20))
	if err != nil {
		t.Fatal(err)
	}
	run := func(script string, success bool) string {
		t.Helper()
		vm, err := linux.New(linux.Config{Disks: []linux.Disk{d.Device()}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := vm.Close(); err != nil {
				t.Error(err)
			}
		}()
		r, err := vm.Exec(t.Context(), "sh", "-c", script)
		if err != nil || r.Signal != 0 || (r.ExitCode == 0) != success {
			t.Fatalf("%s: exit %d stderr %q err %v", script, r.ExitCode, r.Stderr, err)
		}
		if !success && !strings.Contains(r.Stderr, "I/O error") {
			t.Fatalf("expected I/O error, got %q", r.Stderr)
		}
		return r.Stdout
	}
	const dd = " | dd of=/dev/wda bs=4096 count=1 conv=fsync"
	run("printf good"+dd, true)
	if string(d.Image()[:4]) != "good" {
		t.Fatal("guest fsync did not commit write")
	}
	if err := d.Arm(1, Cut{}); err != nil {
		t.Fatal(err)
	}
	run("printf lost"+dd, false)
	if res, ok := d.Disarm(); !ok || res.Pending != 1 {
		t.Fatalf("cut = %+v, fired = %t", res, ok)
	}
	if got := run("dd if=/dev/wda bs=4 count=1", true); got != "good" {
		t.Fatalf("after reboot got %q, want good", got)
	}
}
