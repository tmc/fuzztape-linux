package linuxtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// Install the input after boot. An image may populate /etc/hosts at startup.
func TestRunPairInputs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping guest test in -short mode")
	}
	for _, tt := range []struct {
		name, setup, output, diagnostic string
	}{
		{"first", "echo '192.0.2.1 first' > /etc/hosts", "192.0.2.1 first\n", ""},
		{"second", "echo '192.0.2.2 second' > /etc/hosts", "192.0.2.2 second\n", ""},
		{"missing", "rm -f /etc/hosts", "", "No such file or directory"},
		{"denied", "echo private > /etc/hosts && chmod 600 /etc/hosts", "", "Permission denied"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			fix, err := NewFixture(ctx, linux.Config{}, func(ctx context.Context, vm *linux.Machine) error {
				// The base image resolves even numeric users through /etc/passwd.
				const addUser = "echo oracle:x:4567:4567::/tmp:/bin/sh >> /etc/passwd && "
				r, err := vm.Exec(ctx, "sh", "-c", addUser+tt.setup)
				if err != nil {
					return err
				}
				if r.ExitCode != 0 {
					return fmt.Errorf("setup exited %d: %s", r.ExitCode, r.Stderr)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			cfg := linux.Config{Process: linux.ProcessConfig{User: "oracle", WorkDir: "/tmp"}}
			cmd := []string{"cat", "/etc/hosts"}
			got, err := fix.RunPair(ctx, cfg, cmd, cmd)
			if err != nil {
				t.Fatal(err)
			}
			for i, r := range got {
				if r.Stdout != tt.output || r.Signal != 0 {
					t.Errorf("command %d: %+v", i, r)
				}
				if tt.diagnostic == "" {
					if r.ExitCode != 0 || r.Stderr != "" {
						t.Errorf("command %d: %+v", i, r)
					}
				} else if r.ExitCode != 1 || !strings.Contains(r.Stderr, tt.diagnostic) {
					t.Errorf("command %d: %+v, want exit 1 and %q", i, r, tt.diagnostic)
				}
			}
		})
	}
}
