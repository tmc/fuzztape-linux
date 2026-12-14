package guestpair_test

import (
	"context"
	"fmt"
	"log"

	"github.com/tmc/fuzztape-linux/exp/guestfs"
	"github.com/tmc/fuzztape-linux/exp/guestpair"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func fixture() *linuxtest.Fixture {
	f, err := linuxtest.NewFixture(context.Background(), linux.Config{}, nil)
	if err != nil {
		log.Fatal(err)
	}
	return f
}

func Example() {
	f := fixture()
	defer f.Close()
	left, right := []string{"true"}, []string{"false"}
	r, err := guestpair.Run(context.Background(), f, linux.Config{}, guestfs.Setup{}, left, right)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Results[0].ExitCode, r.Results[1].ExitCode)
	// Output: 0 1
}

func ExampleRun() {
	f := fixture()
	defer f.Close()
	setup := guestfs.Setup{Files: []guestfs.File{{Path: "/tmp/input", Data: []byte("hello\n")}}}
	r, err := guestpair.Run(context.Background(), f, linux.Config{}, setup,
		[]string{"cat", "/tmp/input"}, []string{"echo", "hello"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Results[0] == r.Results[1])
	// Output: true
}
