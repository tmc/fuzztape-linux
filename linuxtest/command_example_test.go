package linuxtest_test

import (
	"context"
	"fmt"
	"log"

	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func ExampleFixture_RunPair() {
	ctx := context.Background()
	f, err := linuxtest.NewFixture(ctx, linux.Config{}, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	left := []string{"echo", "hello"}
	right := []string{"printf", "hello\n"}
	results, err := f.RunPair(ctx, linux.Config{}, left, right)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(results[0] == results[1])
	// Output: true
}
