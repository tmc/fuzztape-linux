package linuxtest_test

import (
	"context"
	"fmt"
	"log"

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
