package linuxtest_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"syscall"

	linux "github.com/goccy/go-linux"
	"github.com/tmc/fuzztape-linux/linuxtest"
)

// Each machine restored from a Fixture starts from the saved state, not
// from what an earlier one did.
func Example() {
	ctx := context.Background()
	fix, err := linuxtest.NewFixture(ctx, linux.Config{}, func(ctx context.Context, vm *linux.Machine) error {
		_, err := vm.Exec(ctx, "sh", "-c", "echo saved > /tmp/state")
		return err
	})
	if err != nil {
		log.Fatal(err)
	}
	for i := range 2 {
		vm, err := fix.Restore(linux.Config{})
		if err != nil {
			log.Fatal(err)
		}
		res, err := vm.Exec(ctx, "sh", "-c", fmt.Sprintf("cat /tmp/state; echo case%d >> /tmp/state", i))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Print(res.Stdout)
		vm.Close()
	}
	// Output:
	// saved
	// saved
}

func ExampleFS_Fail() {
	fsys := linuxtest.NewFS()
	fsys.Fail(linuxtest.OpWrite, "wal/", syscall.ENOSPC)
	fmt.Println(fsys.WriteFile("other", []byte("x"), 0o644))
	fsys.Mkdir("wal", 0o755)
	err := fsys.WriteFile("wal/1", []byte("x"), 0o644)
	fmt.Println(errors.Is(err, syscall.ENOSPC))
	for _, ev := range fsys.Events() {
		fmt.Println(ev.Op, ev.Name, ev.Err)
	}
	// Output:
	// <nil>
	// true
	// write other <nil>
	// mkdir wal <nil>
	// write wal/1 no space left on device
}

func ExampleFS_Tear() {
	fsys := linuxtest.NewFS()
	fsys.WriteFile("log", []byte("a=1\n"), 0o644)
	fsys.WriteFile("log", []byte("a=1\nb=2\n"), 0o644)
	fsys.Tear("log", 1)
	data, _ := fsys.ReadFile("log")
	fmt.Printf("%q\n", data)
	// Output:
	// "a=1\nb="
}

func ExampleFS_mount() {
	ctx := context.Background()
	fsys := linuxtest.NewFS()
	vm, err := linux.New(linux.Config{Mounts: []linux.Mount{{Path: "/data", FS: fsys}}})
	if err != nil {
		log.Fatal(err)
	}
	defer vm.Close()
	fsys.Fail(linuxtest.OpWrite, "", syscall.EIO)
	res, err := vm.Exec(ctx, "sh", "-c", "echo x > /data/f")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.ExitCode, res.Stderr)
	// Output:
	// 1 sh: can't create /data/f: I/O error
}
