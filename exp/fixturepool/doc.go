// Package fixturepool bounds concurrent uses of a [linuxtest.Fixture].
// Each call to [Pool.Run] starts at the same snapshot. Idle machines
// remain live until reused or closed. A reset restores guest memory,
// but does not undo changes to host mounts, disks or external services.
//
// [linuxtest.Fixture]: https://pkg.go.dev/github.com/tmc/fuzztape-linux/linuxtest#Fixture
package fixturepool
