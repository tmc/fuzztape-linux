package linuxtest

import (
	"context"
	"runtime"
	"testing"

	linux "github.com/tmc/go-linux/fuzztapelinux"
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

func TestFixtureJITCache(t *testing.T) {
	if testing.Short() || runtime.GOARCH != "arm64" || runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("requires a guest with native JIT")
	}
	fix, err := NewFixture(t.Context(), linux.Config{CPU: linux.CPUConfig{JIT: linux.RegionJIT}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := fix.Close(); err != nil {
			t.Error(err)
		}
	})
	cache := fix.config.CPU.JITCache
	if cache == nil {
		t.Fatal("no shared JIT cache")
	}
	run := func() {
		vm, err := fix.Restore(linux.Config{})
		if err != nil {
			t.Fatal(err)
		}
		defer vm.Close()
		mustExec(t, vm, "sh", "-c", "dd if=/dev/zero bs=64k count=16 2>/dev/null | sha256sum")
	}
	run()
	hits := cache.Stats().Hits
	run()
	if cache.Stats().Hits == hits {
		t.Errorf("no cache hits across restores: %+v", cache.Stats())
	}
}
