package guestpair_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/tmc/fuzztape-linux/exp/guestfs"
	"github.com/tmc/fuzztape-linux/exp/guestpair"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func TestInvalid(t *testing.T) {
	cmd := []string{"true"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tt := range []struct {
		name        string
		left, right []string
		setup       guestfs.Setup
		want        string
	}{
		{"left", nil, cmd, guestfs.Setup{}, "left"},
		{"right", cmd, []string{""}, guestfs.Setup{}, "right"},
		{"path", cmd, cmd, guestfs.Setup{CleanPaths: []string{"/f", "/./f"}}, "prepare"},
		{"canceled", cmd, cmd, guestfs.Setup{}, "context canceled"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := guestpair.Run(ctx, nil, linux.Config{}, tt.setup, tt.left, tt.right)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Run error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestRun(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	ctx := t.Context()
	f, err := linuxtest.NewFixture(ctx, linux.Config{}, func(ctx context.Context, vm *linux.Machine) error {
		r, err := vm.Exec(ctx, "sh", "-c", "echo boot >/etc/hosts")
		if err != nil {
			return err
		}
		if r.ExitCode != 0 {
			return fmt.Errorf("write hosts: %+v", r)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	left := []string{"sh", "-c", `test ! -e /etc/hosts || exit 2; touch /tmp/left && cat /tmp/input; echo warning >&2; exit 23`}
	right := []string{"sh", "-c", `test ! -e /etc/hosts && test ! -e /tmp/left || exit 2; cat /tmp/input; kill -KILL $$`}
	setup := guestfs.Setup{CleanPaths: []string{"/etc/hosts"}}
	r, err := guestpair.Run(ctx, f, linux.Config{}, setup, left, right)
	if err == nil || r.Timing[0].Exec != 0 || r.Timing[0].Close == 0 || r.Timing[1].Restore != 0 {
		t.Fatalf("expected setup failure before execution, got %+v, %v", r, err)
	}

	data := []byte("first\nsecond\n")
	want := [2]linux.Result{
		{Stdout: string(data), Stderr: "warning\n", ExitCode: 23},
		{Stdout: string(data), ExitCode: -1, Signal: linux.SIGKILL},
	}
	setup.ForceUnlink = true
	setup.Files = []guestfs.File{{Path: "/tmp/input", Data: data}}
	setup.Hook = func(context.Context, *linux.Machine) error {
		left[0], right[0], data[0] = "/missing", "/missing", 'X'
		return nil
	}
	r, err = guestpair.Run(ctx, f, linux.Config{}, setup, left, right)
	if err != nil {
		t.Fatal(err)
	}
	if r.Results != want {
		t.Errorf("results = %+v, want %+v", r.Results, want)
	}
	for i, tm := range r.Timing {
		if tm.Restore <= 0 || tm.Setup <= 0 || tm.Exec <= 0 || tm.Close <= 0 {
			t.Errorf("missing phase in timing[%d] = %+v", i, tm)
		}
		if r.PreExisting[i]["/etc/hosts"].SHA256 != sha256.Sum256([]byte("boot\n")) {
			t.Errorf("preexisting[%d] = %+v", i, r.PreExisting[i])
		}
	}

	stop := errors.New("stop")
	calls := 0
	setup = guestfs.Setup{Hook: func(context.Context, *linux.Machine) error {
		calls++
		if calls == 2 {
			return stop
		}
		return nil
	}}
	echo := []string{"echo", "left"}
	r, err = guestpair.Run(ctx, f, linux.Config{}, setup, echo, echo)
	if !errors.Is(err, stop) || !strings.Contains(err.Error(), "right") || r.Results[0].Stdout != "left\n" || r.Timing[1].Close <= 0 || r.Timing[1].Exec != 0 {
		t.Fatalf("expected right setup failure with left result, got %+v, %v", r, err)
	}
}
