package linuxtest

import (
	"bytes"
	"context"
	"crypto/sha256"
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
	const workload = "dd if=/dev/zero bs=64k count=16 2>/dev/null | sha256sum"
	fix, err := NewFixture(t.Context(), linux.Config{CPU: linux.CPUConfig{JIT: linux.RegionJIT}}, func(ctx context.Context, vm *linux.Machine) error {
		mustExec(t, vm, "sh", "-c", workload)
		return nil
	})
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
	// Setup itself must warm the shared JIT cache before any Restore runs.
	setupStats := cache.Stats()
	if setupStats.Entries == 0 {
		t.Fatalf("setup did not warm JIT cache: %+v", setupStats)
	}
	run := func(cfg linux.Config) {
		vm, err := fix.Restore(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer vm.Close()
		mustExec(t, vm, "sh", "-c", workload)
	}
	// First restore must hit entries compiled during setup.
	run(linux.Config{})
	afterFirst := cache.Stats()
	if afterFirst.Hits <= setupStats.Hits {
		t.Errorf("first restore had no cache hits from setup: setup=%+v afterFirst=%+v", setupStats, afterFirst)
	}
	// RestoreSnapshot must also inherit the fixture's JIT cache.
	vm, err := fix.RestoreSnapshot(fix.Snapshot(), linux.Config{})
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, vm, "sh", "-c", workload)
	vm.Close()
	afterSnap := cache.Stats()
	if afterSnap.Hits <= afterFirst.Hits {
		t.Errorf("RestoreSnapshot had no cache hits: before=%+v after=%+v", afterFirst, afterSnap)
	}
	// Non-zero CPU with matching JIT and nil JITCache must still inherit cache.
	if got := fix.restoreConfig(linux.Config{CPU: linux.CPUConfig{JIT: linux.RegionJIT}}); got.CPU.JITCache != cache {
		t.Errorf("restoreConfig did not inherit JITCache for matching JIT mode")
	}
	if got := fix.restoreConfig(linux.Config{CPU: linux.CPUConfig{JIT: linux.BasicBlockJIT}}); got.CPU.JITCache != nil {
		t.Errorf("restoreConfig attached RegionJIT cache to BasicBlockJIT")
	}
}

func TestNewSnapshotFixture(t *testing.T) {
	if _, err := NewSnapshotFixture(linux.Config{}, [sha256.Size]byte{}, nil); err == nil {
		t.Fatal("NewSnapshotFixture(nil) succeeded, want error")
	}
	orig := baseFixture(t)
	var buf bytes.Buffer
	if _, err := orig.Snapshot().WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	snap, err := linux.ReadSnapshot(&buf)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("test-recipe"))
	fix, err := NewSnapshotFixture(linux.Config{CPU: linux.CPUConfig{JIT: linux.RegionJIT}}, digest, snap)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := fix.Close(); err != nil {
			t.Error(err)
		}
	})
	if fix.recipe != digest {
		t.Fatalf("recipe digest mismatch: got %x want %x", fix.recipe, digest)
	}
	if fix.cache == nil || fix.config.CPU.JITCache != fix.cache {
		t.Fatal("NewSnapshotFixture did not allocate shared JITCache")
	}
	if _, err := fix.RestoreSnapshot(nil, Config{}); err == nil {
		t.Fatal("RestoreSnapshot(nil) succeeded")
	}
	vm, err := fix.Restore(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer vm.Close()
	if got := mustExec(t, vm, "echo", "cached"); got != "cached\n" {
		t.Fatalf("exec returned %q, want %q", got, "cached\n")
	}
}
