package linuxtest

import "testing"

// TestCutOracle checks each cut after the last sync. A history
// optionally truncates the synced file, then appends one byte at a time.
// Keeping even one appended byte must also keep the truncation.
func TestCutOracle(t *testing.T) {
	for _, tt := range []struct {
		name     string
		states   []string
		lastSync int
	}{
		{"append", []string{"abc", "abcX", "abcXY"}, 0},
		{"truncate-rewrite", []string{"abc", "", "X", "XY"}, 0},
		{"shorten-rewrite", []string{"abc", "a", "aX", "aXY"}, 0},
		{"regrow-identical", []string{"abc", "", "a", "ab", "abc"}, 0},
		{"synced-truncate", []string{"abc", "", "X", "XY"}, 1},
		{"synced-rewrite", []string{"abc", "", "abc", "abcX", "abcXY"}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			states := tt.states[tt.lastSync:]
			first := 0
			if len(states) > 1 && len(states[1]) < len(states[0]) {
				first = 1 // the truncate adds no bytes
			}
			for cut := range states {
				for keep := 0; keep <= len(states); keep++ {
					got := cutImage(t, tt.states, tt.lastSync, cut, keep)
					want := states[0]
					if cut > first && keep > 0 {
						want = states[min(cut, first+keep)]
					}
					if got != want {
						t.Errorf("cut=%d keep=%d got=%q want=%q", cut, keep, got, want)
					}
				}
			}
		})
	}
}

// A tear can shorten a write even after a sync. The next power cut
// must treat the torn length as a truncation if the file grows again.
func TestCutOracleTear(t *testing.T) {
	f := NewFS()
	if err := f.WriteFile("log", []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"log", "."} {
		if err := f.Sync(name); err != nil {
			t.Fatal(err)
		}
	}
	if n, ok := f.Tear("log", 0); !ok || n != 1 {
		t.Fatalf("Tear = %d, %t, want 1, true", n, ok)
	}
	if err := f.WriteFile("log", []byte("aX"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.PowerCut(len(f.Events()), func(_ string, n int) int { return n }); err != nil {
		t.Fatal(err)
	}
	if got, err := f.ReadFile("log"); err != nil || string(got) != "aX" {
		t.Fatalf("ReadFile = %q, %v, want aX, nil", got, err)
	}
}

func cutImage(t *testing.T, states []string, lastSync, cut, keep int) string {
	t.Helper()
	f := NewFS()
	var base int
	for i, data := range states {
		if err := f.WriteFile("log", []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if i == 0 || i == lastSync {
			if err := f.Sync("log"); err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				if err := f.Sync("."); err != nil {
					t.Fatal(err)
				}
			}
			base = len(f.Events())
		}
	}
	if err := f.PowerCut(base+cut, func(_ string, n int) int { return min(n, keep) }); err != nil {
		t.Fatal(err)
	}
	data, err := f.ReadFile("log")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
