package linuxtest

import (
	"context"
	"testing"

	linux "github.com/goccy/go-linux"
)

// BenchmarkFixtureRestore measures a test case's machine: restore, run
// one program, close.
func BenchmarkFixtureRestore(b *testing.B) {
	fix := baseFixture(b)
	for b.Loop() {
		vm, err := fix.Restore(linux.Config{})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := vm.Exec(context.Background(), "true"); err != nil {
			b.Fatal(err)
		}
		vm.Close()
	}
}
