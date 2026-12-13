// Package guestpair runs two commands on independent restores of a Linux
// fixture. It checks the same file setup before each command and reports
// how much host time each phase took.
//
// Use [linuxtest.Fixture.RunPair] when no setup or timing is needed.
//
// [linuxtest.Fixture.RunPair]: https://pkg.go.dev/github.com/tmc/fuzztape-linux/linuxtest#Fixture.RunPair
package guestpair
