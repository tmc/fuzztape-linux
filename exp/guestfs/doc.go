// Package guestfs installs and verifies files and directories in a go-linux guest.
// Prepare a [Setup] once and apply the resulting [Plan] to each restore
// before running the command under test.
//
// Ownership uses native Lchown and Lstat. Reader checks use id, test and
// BusyBox cat with English diagnostics. Paths are absolute Linux paths.
// Use a quiescent guest with trusted parent directories.
// Changes are in place, including on writable mounts,
// and an error can leave a partially applied setup.
package guestfs
