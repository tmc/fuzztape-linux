package failnth_test

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"

	"github.com/tmc/fuzztape-linux/exp/failnth"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func Example() {
	f := &failnth.Fault{N: 2}
	for _, name := range []string{"first", "second", "third"} {
		if f.Hit() {
			fmt.Println("fail", name)
		}
	}
	// Output: fail second
}

func ExampleSweep() {
	r, err := failnth.Sweep(10, func(f *failnth.Fault) error {
		for _, step := range []string{"prepare", "commit"} {
			if f.Hit() {
				return errors.New(step)
			}
		}
		return nil
	})
	fmt.Println(r.Runs, r.Exhausted, err)
	for _, failure := range r.Failures {
		fmt.Println(failure.N, failure.Err)
	}
	// Output:
	// 3 true <nil>
	// 1 prepare
	// 2 commit
}

func ExampleFault_Hit() {
	f := &failnth.Fault{N: 2}
	fmt.Println(f.Hit(), f.Hit(), f.Hit())
	// Output: false true false
}

func ExampleFault_FS() {
	f := &failnth.Fault{N: 2}
	m := linux.Mount{
		Path: "/data",
		FS:   f.FS(linuxtest.NewFS(), linuxtest.OpMkdir, "wal", syscall.ENOSPC),
	}
	dirs := m.FS.(interface {
		Mkdir(string, fs.FileMode) error
	})
	for _, dir := range []string{"tmp", "wal1", "wal2", "wal3"} {
		if errors.Is(dirs.Mkdir(dir, 0o755), syscall.ENOSPC) {
			fmt.Println(dir)
		}
	}
	// Output: wal2
}
