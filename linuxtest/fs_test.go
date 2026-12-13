package linuxtest

import (
	"errors"
	"io/fs"
	"maps"
	"math"
	"slices"
	"syscall"
	"testing"
	"testing/fstest"
)

func TestFSConformance(t *testing.T) {
	f := NewFS()
	if err := f.Mkdir("dir", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"a": "hello", "dir/b": "world", "dir/c": ""} {
		if err := f.WriteFile(name, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := fstest.TestFS(f, "a", "dir/b", "dir/c"); err != nil {
		t.Fatal(err)
	}
}

func TestFSFail(t *testing.T) {
	tests := []struct {
		name   string
		ops    Op
		prefix string
		do     func(f *FS) error
		want   error
	}{
		{"write all", OpWrite, "", func(f *FS) error { return f.WriteFile("x", nil, 0o644) }, syscall.EIO},
		{"write prefix hit", OpWrite, "dir/", func(f *FS) error { return f.WriteFile("dir/x", nil, 0o644) }, syscall.EIO},
		{"write prefix miss", OpWrite, "dir/", func(f *FS) error { return f.WriteFile("x", nil, 0o644) }, nil},
		{"rename armed", OpRename, "", func(f *FS) error { return f.Rename("a", "z") }, syscall.EIO},
		{"rename old name matches", OpRename, "a", func(f *FS) error { return f.Rename("a", "z") }, syscall.EIO},
		{"rename not armed", OpWrite, "", func(f *FS) error { return f.Rename("a", "z") }, nil},
		{"remove armed", OpRemove, "", func(f *FS) error { return f.Remove("a") }, syscall.EIO},
		{"mkdir armed", OpMkdir, "", func(f *FS) error { return f.Mkdir("m", 0o755) }, syscall.EIO},
		{"all ops", OpAll, "", func(f *FS) error { return f.Remove("a") }, syscall.EIO},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := NewFS()
			f.Mkdir("dir", 0o755)
			f.WriteFile("a", []byte("data"), 0o644)
			f.Fail(tt.ops, tt.prefix, syscall.EIO)
			err := tt.do(f)
			if !errors.Is(err, tt.want) || (tt.want == nil) != (err == nil) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
			evs := f.Events()
			if last := evs[len(evs)-1]; !errors.Is(last.Err, tt.want) || (tt.want == nil) != (last.Err == nil) {
				t.Fatalf("last event %+v, want Err %v", last, tt.want)
			}
			f.Fail(0, "", nil)
			if err := tt.do(f); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrExist) {
				t.Fatalf("after disarm: %v", err)
			}
		})
	}
}

func TestFSFailedChangeKeepsState(t *testing.T) {
	f := NewFS()
	f.WriteFile("a", []byte("old"), 0o644)
	f.Fail(OpAll, "", syscall.ENOSPC)
	f.WriteFile("a", []byte("new"), 0o644)
	f.Rename("a", "b")
	f.Remove("a")
	got, err := f.ReadFile("a")
	if err != nil || string(got) != "old" {
		t.Fatalf("ReadFile(a) = %q, %v; want old", got, err)
	}
	if _, err := f.Stat("b"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Stat(b) = %v, want not exist", err)
	}
}

func TestFSRenameDir(t *testing.T) {
	f := NewFS()
	f.Mkdir("d", 0o755)
	f.WriteFile("d/x", []byte("x"), 0o644)
	if err := f.Rename("d", "e"); err != nil {
		t.Fatal(err)
	}
	if err := fstest.TestFS(f, "e/x"); err != nil {
		t.Fatal(err)
	}
}

func TestFSTear(t *testing.T) {
	tests := []struct {
		name     string
		prev     string
		next     string
		n        int
		want     string
		wantTorn bool
	}{
		{"append tear first byte", "ab", "abcdef", 0, "abc", true},
		{"append tear wraps", "ab", "abcdef", 3, "abc", true},
		{"append tear last strict prefix", "ab", "abcdef", 2, "abcde", true},
		{"one byte appended", "ab", "abc", 0, "abc", false},
		{"rewrite not append", "abcd", "xyzwvu", 0, "xyzwvu", false},
		{"shrink", "abcdef", "ab", 0, "ab", false},
		{"new file", "", "abcd", 1, "ab", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := NewFS()
			if tt.prev != "" {
				f.WriteFile("w", []byte(tt.prev), 0o644)
			}
			f.WriteFile("w", []byte(tt.next), 0o644)
			size, ok := f.Tear("w", tt.n)
			got, _ := f.ReadFile("w")
			if ok != tt.wantTorn || string(got) != tt.want || ok && size != len(tt.want) {
				t.Fatalf("Tear = %d, %v; file %q; want %v, %q", size, ok, got, tt.wantTorn, tt.want)
			}
		})
	}
}

func TestFSCorrupt(t *testing.T) {
	f := NewFS()
	f.WriteFile("w", []byte("ab"), 0o644)
	f.WriteFile("w", []byte("abcd"), 0o644)
	if !f.Corrupt("w", 1, 0x01) {
		t.Fatal("Corrupt reported false")
	}
	got, _ := f.ReadFile("w")
	if want := []byte("abce"); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if f.Corrupt("missing", 0, 0) {
		t.Fatal("Corrupt of a missing file reported true")
	}
}

func TestFSPowerCut(t *testing.T) {
	type step struct {
		op        string // write, sync, remove, rename, mkdir
		name, arg string
	}
	all := func(_ string, n int) int { return n }
	tests := []struct {
		name  string
		steps []step
		cut   int // changes kept; -1 is all of them
		keep  func(string, int) int
		want  map[string]string // files after the cut
	}{
		{"unsynced create lost", []step{{"write", "a", "x"}}, -1, nil, map[string]string{}},
		{"file synced, name not", []step{{"write", "a", "x"}, {"sync", "a", ""}}, -1, nil, map[string]string{}},
		{"name synced, file not", []step{{"write", "a", "x"}, {"sync", ".", ""}}, -1, nil, map[string]string{"a": ""}},
		{"both synced", []step{{"write", "a", "x"}, {"sync", "a", ""}, {"sync", ".", ""}}, -1, nil, map[string]string{"a": "x"}},
		{"unsynced append lost", []step{{"write", "a", "x"}, {"sync", "a", ""}, {"sync", ".", ""}, {"write", "a", "xyz"}}, -1, nil, map[string]string{"a": "x"}},
		{"unsynced append kept", []step{{"write", "a", "x"}, {"sync", "a", ""}, {"sync", ".", ""}, {"write", "a", "xyz"}}, -1, all, map[string]string{"a": "xyz"}},
		{"unsynced append torn", []step{{"write", "a", "x"}, {"sync", "a", ""}, {"sync", ".", ""}, {"write", "a", "xyz"}}, -1, func(string, int) int { return 1 }, map[string]string{"a": "xy"}},
		{"overwrite torn", []step{{"write", "a", "abcd"}, {"sync", "a", ""}, {"sync", ".", ""}, {"write", "a", "aXYd"}}, -1, func(string, int) int { return 1 }, map[string]string{"a": "aXcd"}},
		{"unsynced remove lost", []step{{"write", "a", "x"}, {"sync", "a", ""}, {"sync", ".", ""}, {"remove", "a", ""}}, -1, nil, map[string]string{"a": "x"}},
		{"synced remove", []step{{"write", "a", "x"}, {"sync", ".", ""}, {"remove", "a", ""}, {"sync", ".", ""}}, -1, nil, map[string]string{}},
		{"unsynced rename lost", []step{{"write", "a", "x"}, {"sync", "a", ""}, {"sync", ".", ""}, {"rename", "a", "b"}}, -1, nil, map[string]string{"a": "x"}},
		{"synced rename", []step{{"write", "a", "x"}, {"sync", "a", ""}, {"sync", ".", ""}, {"rename", "a", "b"}, {"sync", ".", ""}}, -1, nil, map[string]string{"b": "x"}},
		{"sync after rename reaches old name", []step{{"write", "a", "x"}, {"sync", ".", ""}, {"rename", "a", "b"}, {"write", "b", "y"}, {"sync", "b", ""}}, -1, nil, map[string]string{"a": "y"}},
		{"unsynced dir loses its files", []step{{"mkdir", "d", ""}, {"write", "d/a", "x"}, {"sync", "d/a", ""}, {"sync", "d", ""}}, -1, nil, map[string]string{}},
		{"synced dir", []step{{"mkdir", "d", ""}, {"sync", ".", ""}, {"write", "d/a", "x"}, {"sync", "d/a", ""}, {"sync", "d", ""}}, -1, nil, map[string]string{"d/a": "x"}},
		{"renamed dir keeps its synced files", []step{{"mkdir", "d", ""}, {"sync", ".", ""}, {"write", "d/a", "x"}, {"sync", "d/a", ""}, {"sync", "d", ""}, {"rename", "d", "e"}, {"sync", ".", ""}}, -1, nil, map[string]string{"e/a": "x"}},
		{"renamed dir, rename unsynced", []step{{"mkdir", "d", ""}, {"sync", ".", ""}, {"write", "d/a", "x"}, {"sync", "d/a", ""}, {"sync", "d", ""}, {"rename", "d", "e"}}, -1, nil, map[string]string{"d/a": "x"}},
		{"renamed dir keeps its synced subdirs", []step{{"mkdir", "d", ""}, {"mkdir", "d/s", ""}, {"sync", ".", ""}, {"sync", "d", ""}, {"write", "d/s/a", "x"}, {"sync", "d/s/a", ""}, {"sync", "d/s", ""}, {"rename", "d", "e"}, {"sync", ".", ""}}, -1, nil, map[string]string{"e/s/a": "x"}},
		{"renamed dir, cut before a later sync", []step{{"mkdir", "d", ""}, {"sync", ".", ""}, {"write", "d/a", "x"}, {"sync", "d/a", ""}, {"sync", "d", ""}, {"rename", "d", "e"}, {"sync", ".", ""}, {"write", "e/a", "y"}, {"sync", "e/a", ""}}, 8, nil, map[string]string{"e/a": "x"}},
		{"cut before sync", []step{{"write", "a", "x"}, {"sync", "a", ""}, {"sync", ".", ""}}, 2, nil, map[string]string{}},
		{"cut between syncs", []step{{"write", "a", "x"}, {"sync", ".", ""}, {"sync", "a", ""}}, 2, nil, map[string]string{"a": ""}},
		{"cut keeps write before it", []step{{"write", "a", "x"}, {"sync", ".", ""}, {"write", "a", "xy"}, {"write", "a", "xyz"}}, 3, all, map[string]string{"a": "xy"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := NewFS()
			for _, s := range tt.steps {
				var err error
				switch s.op {
				case "write":
					err = f.WriteFile(s.name, []byte(s.arg), 0o644)
				case "sync":
					err = f.Sync(s.name)
				case "remove":
					err = f.Remove(s.name)
				case "rename":
					err = f.Rename(s.name, s.arg)
				case "mkdir":
					err = f.Mkdir(s.name, 0o755)
				}
				if err != nil {
					t.Fatalf("%v: %v", s, err)
				}
			}
			cut := tt.cut
			if cut < 0 {
				cut = len(f.Events())
			}
			if err := f.PowerCut(cut, tt.keep); err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			fs.WalkDir(f, ".", func(name string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					b, _ := f.ReadFile(name)
					got[name] = string(b)
				}
				return err
			})
			if !maps.Equal(got, tt.want) {
				t.Fatalf("after cut: %q, want %q", got, tt.want)
			}
			// What survived is durable: a second cut changes nothing.
			if err := f.PowerCut(len(f.Events()), nil); err != nil {
				t.Fatal(err)
			}
			var names []string
			fs.WalkDir(f, ".", func(name string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					names = append(names, name)
				}
				return err
			})
			if len(names) != len(tt.want) {
				t.Fatalf("second cut left %q, want %q", names, tt.want)
			}
		})
	}
}

func TestFSPowerCutRange(t *testing.T) {
	f := NewFS()
	f.WriteFile("a", []byte("x"), 0o644)
	f.WriteFile("a", []byte("xy"), 0o644)
	for _, n := range []int{-1, 3} {
		if err := f.PowerCut(n, nil); err == nil {
			t.Errorf("PowerCut(%d) succeeded with 2 changes", n)
		}
	}
	if err := f.PowerCut(1, nil); err != nil {
		t.Fatal(err)
	}
	f.WriteFile("b", []byte("z"), 0o644)
	if err := f.PowerCut(1, nil); err == nil {
		t.Error("PowerCut before the previous cut succeeded")
	}
	if err := f.PowerCut(2, nil); err != nil {
		t.Fatal(err)
	}
}

func TestFSSyncFail(t *testing.T) {
	f := NewFS()
	f.WriteFile("a", []byte("x"), 0o644)
	f.Sync(".")
	f.Fail(OpSync, "a", syscall.EIO)
	if err := f.Sync("a"); !errors.Is(err, syscall.EIO) {
		t.Fatalf("Sync = %v, want EIO", err)
	}
	f.PowerCut(len(f.Events()), nil)
	if got, _ := f.ReadFile("a"); len(got) != 0 {
		t.Fatalf("a = %q after a failed sync and a cut, want empty", got)
	}
}

func TestFSTearCorruptMinInt(t *testing.T) {
	f := NewFS()
	if err := f.WriteFile("a", []byte("ab"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteFile("a", []byte("abcdef"), 0o644); err != nil {
		t.Fatal(err)
	}
	if size, ok := f.Tear("a", math.MinInt); !ok || size <= 2 || size >= 6 {
		t.Fatalf("Tear(math.MinInt) = (%d, %v), want size in (2, 6) and ok=true", size, ok)
	}
	if err := f.WriteFile("b", []byte("ab"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteFile("b", []byte("abcdef"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok := f.Corrupt("b", math.MinInt, 0xff); !ok {
		t.Fatal("Corrupt(math.MinInt) = false, want true")
	}
	got, err := f.ReadFile("b")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) == "abcdef" {
		t.Fatalf("Corrupt(math.MinInt) left contents unchanged: %q", got)
	}
}

func TestRenameTree(t *testing.T) {
	f := NewFS()
	for _, dir := range []string{"a", "b"} {
		if err := f.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.WriteFile("a/log", []byte("abcd"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		from, to string
		want     error
	}{
		{"a", "a/sub", syscall.EINVAL}, {"b", "a", syscall.ENOTEMPTY}, {"a/log", "b", syscall.EISDIR}, {"b", "a/log", syscall.ENOTDIR},
	} {
		if err := f.Rename(tt.from, tt.to); !errors.Is(err, tt.want) {
			t.Fatalf("Rename(%s,%s) = %v, want %v", tt.from, tt.to, err, tt.want)
		}
	}
	for _, pair := range [][2]string{{"a/log", "a/log"}, {"a", "b"}} {
		if err := f.Rename(pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	if n, ok := f.Tear("b/log", 0); !ok || n != 1 {
		t.Fatalf("Tear = %d, %v", n, ok)
	}
	for _, path := range []string{"b/log", "b", "."} {
		if err := f.Sync(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.PowerCut(len(f.Events()), nil); err != nil {
		t.Fatal(err)
	}
	if data, err := f.ReadFile("b/log"); err != nil || string(data) != "a" {
		t.Fatalf("after cut: %q, %v", data, err)
	}
	if f.Corrupt("b/log", 0, 1) {
		t.Fatal("write history survived cut")
	}
}
