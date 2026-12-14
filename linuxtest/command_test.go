package linuxtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func TestRunPair(t *testing.T) {
	f := baseFixture(t)
	left := []string{"sh", "-c", `echo changed >/tmp/left; printf '[\n  {"id":1}\n]\n'; printf 'warning\n' >&2; exit 23`}
	right := []string{"sh", "-c", `test ! -e /tmp/left || exit 1; printf '[]\000'; kill -TERM $$`}
	got, err := f.RunPair(t.Context(), linux.Config{}, left, right)
	if err != nil {
		t.Fatal(err)
	}
	want := [2]linux.Result{
		{Stdout: "[\n  {\"id\":1}\n]\n", Stderr: "warning\n", ExitCode: 23},
		{Stdout: "[]\x00", ExitCode: -1, Signal: linux.SIGTERM},
	}
	if got != want {
		t.Errorf("RunPair = %+v, want %+v", got, want)
	}
}

func TestRunPairErrors(t *testing.T) {
	f := baseFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	echo := []string{"echo", "ok"}
	for _, tt := range []struct {
		name        string
		ctx         context.Context
		left, right []string
		side        string
		want        error
	}{
		{"missing left", t.Context(), nil, echo, "left", nil},
		{"missing right", t.Context(), echo, []string{""}, "right", nil},
		{"canceled", ctx, echo, echo, "left", context.Canceled},
		{"cannot start", t.Context(), []string{"/missing"}, echo, "left", nil},
		{"output limit", t.Context(), echo, []string{"echo", "long"}, "right", linux.ErrOutputLimit},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := linux.Config{Limits: linux.Limits{MaxExecOutputBytes: 3}}
			got, err := f.RunPair(tt.ctx, cfg, tt.left, tt.right)
			if err == nil || !strings.Contains(err.Error(), tt.side) {
				t.Fatalf("RunPair = %+v, %v, want %s error", got, err, tt.side)
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("RunPair error = %v, want %v", err, tt.want)
			}
			if tt.want == linux.ErrOutputLimit && got[0].Stdout != "ok\n" {
				t.Errorf("lost left result: %+v", got)
			}
		})
	}
}
