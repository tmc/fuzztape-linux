package linuxtest_test

import (
	"context"
	"fmt"
	"log"

	"github.com/tmc/fuzztape-linux/linuxtest"
)

func ExampleFixture_RunPair() {
	ctx := context.Background()
	f, err := linuxtest.NewFixture(ctx, linuxtest.Config{}, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	left := []string{"echo", "hello"}
	right := []string{"printf", "hello\n"}
	results, err := f.RunPair(ctx, linuxtest.Config{}, left, right)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(results[0] == results[1])
	// Output: true
}

func ExampleConfig() {
	var cfg linuxtest.Config
	cfg.Process.WorkDir = "/tmp"
	fmt.Println(cfg.Process.WorkDir)
	// Output: /tmp
}
