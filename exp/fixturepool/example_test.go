package fixturepool_test

import (
	"context"
	"fmt"
	"log"

	"github.com/tmc/fuzztape-linux/exp/fixturepool"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func ExamplePool_Run() {
	ctx := context.Background()
	f, err := linuxtest.NewFixture(ctx, linux.Config{}, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	p, err := fixturepool.New(f, linux.Config{}, 2)
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	err = p.Run(ctx, func(vm *linux.Machine) error {
		r, err := vm.Exec(ctx, "echo", "hello")
		fmt.Print(r.Stdout)
		return err
	})
	if err != nil {
		log.Fatal(err)
	}
	// Output: hello
}

func exampleFixture() *linuxtest.Fixture {
	f, err := linuxtest.NewFixture(context.Background(), linux.Config{}, nil)
	if err != nil {
		log.Fatal(err)
	}
	return f
}

func Example() {
	f := exampleFixture()
	defer f.Close()
	p, err := fixturepool.New(f, linux.Config{}, 1)
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	ctx := context.Background()
	for range 2 {
		err := p.Run(ctx, func(vm *linux.Machine) error {
			r, err := vm.Exec(ctx, "sh", "-c", "test ! -e /tmp/mark && touch /tmp/mark")
			fmt.Println(r.ExitCode)
			return err
		})
		if err != nil {
			log.Fatal(err)
		}
	}
	// Output:
	// 0
	// 0
}

func ExampleNew() {
	f := exampleFixture()
	defer f.Close()
	_, err := fixturepool.New(f, linux.Config{}, 0)
	fmt.Println(err)
	// Output: fixturepool: limit must be positive
}

func ExamplePool_Close() {
	f := exampleFixture()
	defer f.Close()
	p, err := fixturepool.New(f, linux.Config{}, 2)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(p.Close(), p.Close())
	// Output: <nil> <nil>
}
