package linuxtest

import (
	"slices"
	"testing"
)

// TestCutHistory enumerates three changes to a synced file. A change
// appends one byte or shortens the file. Even a torn append must leave
// an image from the history up to the cut, never a later image.
func TestCutHistory(t *testing.T) {
	var histories, cuts int
	var visit func([]string)
	visit = func(states []string) {
		if len(states) < 4 {
			s := states[len(states)-1]
			for i := range len(s) {
				visit(append(states, s[:i]))
			}
			for _, b := range []string{"a", "b"} {
				visit(append(states, s+b))
			}
			return
		}
		histories++
		for cut := range states {
			for keep := 0; keep <= len(states[cut]); keep++ {
				cuts++
				got := cutImage(t, states, 0, cut, keep)
				if !slices.Contains(states[:cut+1], got) || keep == 0 && got != states[0] {
					t.Fatalf("history %q cut=%d keep=%d got %q", states, cut, keep, got)
				}
			}
		}
	}
	visit([]string{"ab"})
	t.Logf("%d histories, %d cuts with retention choices", histories, cuts)
}
