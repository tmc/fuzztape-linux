package failnth

import (
	"io/fs"
	"strings"
	"syscall"

	"github.com/tmc/fuzztape-linux/linuxtest"
)

// FS returns a file system for a linux.Mount. It calls [Fault.Hit] for
// each attempted change in ops whose mount-relative name starts with prefix.
// Either name of a rename can match. If Hit returns true, the call fails
// with errno (EIO if zero) before reaching base, so that attempt does not
// appear in base.Events. Calls directly to base bypass the fault.
func (f *Fault) FS(base *linuxtest.FS, ops linuxtest.Op, prefix string, errno syscall.Errno) fs.FS {
	if errno == 0 {
		errno = syscall.EIO
	}
	return &mount{base, f, ops, prefix, errno}
}

type mount struct {
	*linuxtest.FS
	fault  *Fault
	ops    linuxtest.Op
	prefix string
	errno  syscall.Errno
}

func (m *mount) fail(op linuxtest.Op, name string) bool {
	return m.ops&op != 0 && strings.HasPrefix(name, m.prefix) && m.fault.Hit()
}

func (m *mount) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if m.fail(linuxtest.OpWrite, name) {
		return m.errno
	}
	return m.FS.WriteFile(name, data, perm)
}

func (m *mount) Mkdir(name string, perm fs.FileMode) error {
	if m.fail(linuxtest.OpMkdir, name) {
		return m.errno
	}
	return m.FS.Mkdir(name, perm)
}

func (m *mount) Rename(oldname, newname string) error {
	name := newname
	if strings.HasPrefix(oldname, m.prefix) {
		name = oldname
	}
	if m.fail(linuxtest.OpRename, name) {
		return m.errno
	}
	return m.FS.Rename(oldname, newname)
}

func (m *mount) Remove(name string) error {
	if m.fail(linuxtest.OpRemove, name) {
		return m.errno
	}
	return m.FS.Remove(name)
}

func (m *mount) Sync(name string) error {
	if m.fail(linuxtest.OpSync, name) {
		return m.errno
	}
	return m.FS.Sync(name)
}
