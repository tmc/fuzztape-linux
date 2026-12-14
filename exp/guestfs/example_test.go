package guestfs_test

import (
	"context"
	"fmt"
	"log"

	"github.com/tmc/fuzztape-linux/exp/guestfs"
	linux "github.com/tmc/go-linux/fuzztapelinux"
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

func ExamplePlan_SHA256() {
	s := guestfs.Setup{Files: []guestfs.File{{Path: "/tmp/input", Data: []byte("one")}}}
	p, err := s.Prepare()
	if err != nil {
		log.Fatal(err)
	}
	s.Files[0].Data = []byte("two")
	q, err := s.Prepare()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(p.SHA256() == q.SHA256())
	// Output: false
}

func ExamplePlan_Verify() {
	p, err := (guestfs.Setup{Directories: []guestfs.Directory{{Path: "/tmp/data", Mode: 0755, Empty: true}}, CleanPaths: []string{"/tmp/data/result"}}).Prepare()
	if err != nil {
		log.Fatal(err)
	}
	vm, err := linux.New(linux.Config{})
	if err != nil {
		log.Fatal(err)
	}
	defer vm.Close()
	ctx := context.Background()
	if _, err := p.Apply(ctx, vm); err != nil {
		log.Fatal(err)
	}
	fmt.Println(p.Verify(ctx, vm))
	// Output: <nil>
}
