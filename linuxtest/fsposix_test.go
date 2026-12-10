package linuxtest

import (
	"io/fs"
	"maps"
	"testing"
)

// fsPOSIXCases are power-cut scenarios from a comparison of two FS
// durability models. "cut" is a power cut at the latest change,
// dropping every unsynced byte: PowerCut(len(Events()), nil).
//
// want is the POSIX-strict outcome: a name survives only if its
// directory was synced after the name was made or removed, and a file's
// contents survive only if the inode the surviving name refers to was
// synced. A model that keeps more hides a missing fsync; one that keeps
// less reports a failure Linux cannot produce.
var fsPOSIXCases = []struct {
	name  string
	from  string // the table the case comes from: b5c85c8, 0050847, or new
	steps [][3]string
	want  map[string]string
}{
	// b5c85c8 TestFSPowerCut, the cut-at-end keep=nil rows.
	{"unsynced create lost", "b5c85c8", [][3]string{{"write", "a", "x"}, {"cut"}}, map[string]string{}},
	{"file synced, name not", "b5c85c8", [][3]string{{"write", "a", "x"}, {"sync", "a"}, {"cut"}}, map[string]string{}},
	{"name synced, file not", "b5c85c8", [][3]string{{"write", "a", "x"}, {"sync", "."}, {"cut"}}, map[string]string{"a": ""}},
	{"both synced", "b5c85c8", [][3]string{{"write", "a", "x"}, {"sync", "a"}, {"sync", "."}, {"cut"}}, map[string]string{"a": "x"}},
	{"unsynced append lost", "b5c85c8", [][3]string{{"write", "a", "x"}, {"sync", "a"}, {"sync", "."}, {"write", "a", "xyz"}, {"cut"}}, map[string]string{"a": "x"}},
	{"unsynced remove lost", "b5c85c8", [][3]string{{"write", "a", "x"}, {"sync", "a"}, {"sync", "."}, {"remove", "a"}, {"cut"}}, map[string]string{"a": "x"}},
	{"synced remove", "b5c85c8", [][3]string{{"write", "a", "x"}, {"sync", "."}, {"remove", "a"}, {"sync", "."}, {"cut"}}, map[string]string{}},
	{"unsynced rename lost", "b5c85c8", [][3]string{{"write", "a", "x"}, {"sync", "a"}, {"sync", "."}, {"rename", "a", "b"}, {"cut"}}, map[string]string{"a": "x"}},
	{"synced rename", "b5c85c8", [][3]string{{"write", "a", "x"}, {"sync", "a"}, {"sync", "."}, {"rename", "a", "b"}, {"sync", "."}, {"cut"}}, map[string]string{"b": "x"}},
	{"sync after rename reaches old name", "b5c85c8", [][3]string{{"write", "a", "x"}, {"sync", "."}, {"rename", "a", "b"}, {"write", "b", "y"}, {"sync", "b"}, {"cut"}}, map[string]string{"a": "y"}},
	{"unsynced dir loses its files", "b5c85c8", [][3]string{{"mkdir", "d"}, {"write", "d/a", "x"}, {"sync", "d/a"}, {"sync", "d"}, {"cut"}}, map[string]string{}},
	{"synced dir", "b5c85c8", [][3]string{{"mkdir", "d"}, {"sync", "."}, {"write", "d/a", "x"}, {"sync", "d/a"}, {"sync", "d"}, {"cut"}}, map[string]string{"d/a": "x"}},

	// 0050847 TestFSSyncAndPowerCut subtests.
	{"unsynced write reverts", "0050847", [][3]string{{"write", "wal", "v1\n"}, {"sync", "wal"}, {"sync", "."}, {"write", "wal", "v1\nv2\n"}, {"cut"}}, map[string]string{"wal": "v1\n"}},
	{"new file needs parent dir sync", "0050847", [][3]string{{"write", "new", "hello"}, {"sync", "new"}, {"cut"}}, map[string]string{}},
	{"dir sync without file sync yields empty file", "0050847", [][3]string{{"write", "new", "unsynced"}, {"sync", "."}, {"cut"}}, map[string]string{"new": ""}},
	{"atomic rename needs parent dir sync", "0050847", [][3]string{
		{"write", "db", "v1"}, {"sync", "db"}, {"sync", "."},
		{"write", "db.tmp", "v2"}, {"sync", "db.tmp"}, {"rename", "db.tmp", "db"}, {"cut"},
		{"write", "db.tmp", "v2"}, {"sync", "db.tmp"}, {"rename", "db.tmp", "db"}, {"sync", "."}, {"cut"},
	}, map[string]string{"db": "v2"}},
	{"remove needs parent dir sync", "0050847", [][3]string{
		{"write", "a", "keep"}, {"sync", "a"}, {"sync", "."}, {"remove", "a"}, {"cut"},
		{"remove", "a"}, {"sync", "."}, {"cut"},
	}, map[string]string{}},
	{"nested subdir pruning and rename", "0050847", [][3]string{
		{"mkdir", "sub"}, {"write", "sub/x", "ok"}, {"sync", "sub/x"}, {"sync", "sub"}, {"cut"},
		{"mkdir", "sub"}, {"write", "sub/x", "ok"}, {"sync", "sub/x"}, {"sync", "sub"}, {"sync", "."},
		{"rename", "sub", "sub2"}, {"sync", "."}, {"cut"},
	}, map[string]string{"sub2/x": "ok"}},

	// New cases aimed at where the two models were read to differ.
	{"rename over durable name, then fsync the file, not the dir", "new", [][3]string{
		{"write", "db", "v1"}, {"sync", "db"}, {"sync", "."},
		{"write", "tmp", "v2"}, {"sync", "tmp"}, {"rename", "tmp", "db"}, {"sync", "db"}, {"cut"},
	}, map[string]string{"db": "v1"}},
	{"remove and re-create a durable name, fsync the new file only", "new", [][3]string{
		{"write", "j", "old"}, {"sync", "j"}, {"sync", "."},
		{"remove", "j"}, {"write", "j", "new"}, {"sync", "j"}, {"cut"},
	}, map[string]string{"j": "old"}},
	{"renamed dir keeps its synced children", "new", [][3]string{
		{"mkdir", "d"}, {"sync", "."}, {"write", "d/a", "x"}, {"sync", "d/a"}, {"sync", "d"},
		{"rename", "d", "e"}, {"sync", "."}, {"cut"},
	}, map[string]string{"e/a": "x"}},
	{"durable name, later write synced", "new", [][3]string{{"write", "a", "x"}, {"sync", "."}, {"write", "a", "y"}, {"sync", "a"}, {"cut"}}, map[string]string{"a": "y"}},
	{"delete-journal commit, FULL: unlink not dir-synced", "new", [][3]string{
		{"write", "db", "d0"}, {"sync", "db"}, {"sync", "."},
		{"write", "db-journal", "j1"}, {"sync", "db-journal"}, {"sync", "."},
		{"write", "db", "d1"}, {"sync", "db"}, {"remove", "db-journal"}, {"cut"},
	}, map[string]string{"db": "d1", "db-journal": "j1"}},
	{"delete-journal commit, EXTRA: unlink dir-synced", "new", [][3]string{
		{"write", "db", "d0"}, {"sync", "db"}, {"sync", "."},
		{"write", "db-journal", "j1"}, {"sync", "db-journal"}, {"sync", "."},
		{"write", "db", "d1"}, {"sync", "db"}, {"remove", "db-journal"}, {"sync", "."}, {"cut"},
	}, map[string]string{"db": "d1"}},
	{"second journal over unsynced unlink of the first", "new", [][3]string{
		{"write", "db", "d0"}, {"sync", "db"}, {"sync", "."},
		{"write", "db-journal", "j1"}, {"sync", "db-journal"}, {"sync", "."},
		{"write", "db", "d1"}, {"sync", "db"}, {"remove", "db-journal"},
		{"write", "db-journal", "j2"}, {"sync", "db-journal"}, {"cut"},
	}, map[string]string{"db": "d1", "db-journal": "j1"}},
}

func TestFSPowerCutPOSIX(t *testing.T) {
	for _, tt := range fsPOSIXCases {
		t.Run(tt.name, func(t *testing.T) {
			f := NewFS()
			for _, s := range tt.steps {
				var err error
				switch s[0] {
				case "write":
					err = f.WriteFile(s[1], []byte(s[2]), 0o644)
				case "sync":
					err = f.Sync(s[1])
				case "remove":
					err = f.Remove(s[1])
				case "rename":
					err = f.Rename(s[1], s[2])
				case "mkdir":
					err = f.Mkdir(s[1], 0o755)
				case "cut":
					err = f.PowerCut(len(f.Events()), nil)
				}
				if err != nil && s[0] != "remove" { // a remove after a cut that dropped the name may fail
					t.Fatalf("%v: %v", s, err)
				}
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
				t.Errorf("[%s] after cut: %q, want %q", tt.from, got, tt.want)
			} else {
				t.Logf("[%s] ok: %q", tt.from, got)
			}
		})
	}
}
