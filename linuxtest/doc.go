// Package linuxtest runs fuzztape property tests against programs in a
// Linux machine of the test's own process, using
// [github.com/goccy/go-linux].
//
// A [Fixture] boots and sets up a machine once and saves it; each test
// case restores a fresh copy, so cases share no state:
//
//	fix, err := linuxtest.NewFixture(ctx, linux.Config{}, setup)
//	m := fuzztape.Machine[*linux.Machine]{
//		Init: func(t *fuzztape.T) *linux.Machine { return fix.Init(t, linux.Config{}) },
//		...
//	}
//
// The machine's processor is emulated (64-bit ARM, whatever the host's),
// so its programs compute many times slower than on the host; restoring
// a machine takes milliseconds.
//
// Every test binary that imports this package contains go-linux's Linux
// kernel, which is under the GNU General Public License, version 2.
package linuxtest
