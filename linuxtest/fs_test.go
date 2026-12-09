package linuxtest

import (
	"errors"
	"io/fs"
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
