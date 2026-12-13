package guestfs_test

import (
	"context"
	"fmt"
	"log"

	linux "github.com/goccy/go-linux"
	"github.com/tmc/fuzztape-linux/exp/guestfs"
)

func Example() {
	setup := guestfs.Setup{CleanPaths: []string{"/tmp/result"}}
	_, err := setup.Prepare()
	fmt.Println(err)
	// Output: <nil>
}

func ExampleSetup_Prepare() {
	setup := guestfs.Setup{CleanPaths: []string{"/tmp/./result"}}
	_, err := setup.Prepare()
	fmt.Println(err)
	// Output: guestfs: invalid path "/tmp/./result"
}

func ExamplePlan_Apply() {
	setup := guestfs.Setup{Files: []guestfs.File{{Path: "/tmp/input", Data: []byte("hello")}}}
	plan, err := setup.Prepare()
	if err != nil {
		log.Fatal(err)
	}
	vm, err := linux.New(linux.Config{})
	if err != nil {
		log.Fatal(err)
	}
	defer vm.Close()
	ctx := context.Background()
	if _, err := plan.Apply(ctx, vm); err != nil {
		log.Fatal(err)
	}
	r, err := vm.Exec(ctx, "cat", "/tmp/input")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Stdout)
	// Output: hello
}
