// Package linuxtest runs fuzztape property tests against programs in a
// Linux machine of the test's own process, using
// [github.com/tmc/go-linux/fuzztapelinux].
//
// Start with an empty [Config] to use the built-in guest. For a setup
// callback, import github.com/tmc/go-linux/fuzztapelinux as linux.
// The [machine reference] describes the methods of *linux.Machine.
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
// Faults reach the machine's programs at its edges, whatever language
// they are written in:
//
//   - [FS] is a file system to mount in the machine whose changes can
//     be made to fail (EIO, ENOSPC, a failed rename) and whose last
//     write can be torn or corrupted, as by a power cut.
//   - [Dialer] makes the host's end of the machine's network
//     connections, each a [Conn] with the faults of
//     [github.com/tmc/fuzztape/faults.Conn].
//   - [NetQueue] intercepts guest-to-guest connections on a
//     [linux.Network] so a test can deterministically reorder or drop
//     messages.
//   - [ExportTxtar] and [ReplayTxtar] export a failing filesystem state
//     and guest commands as a self-contained txtar reproducer and replay
//     it on a fresh machine.
//
// [Fixture.RunPair] runs two commands on separate restores and returns
// their complete results for comparison. Use it for programs with
// multiline output or programs that modify the guest filesystem.
//
// A [Pipe] keeps a program running in a machine to answer requests a
// line at a time, such as a reference implementation in a differential
// test: jq -c . answers in tens of microseconds, where a restore takes
// milliseconds.
//
// The machine's processor is emulated (64-bit ARM, whatever the host's),
// so its programs compute many times slower than on the host; restoring
// a machine takes milliseconds.
//
// Every test binary that imports this package contains go-linux's Linux
// kernel, which is under the GNU General Public License, version 2.
//
// [machine reference]: https://pkg.go.dev/github.com/tmc/go-linux@v0.1.2-fuzztape.1#Machine
package linuxtest
