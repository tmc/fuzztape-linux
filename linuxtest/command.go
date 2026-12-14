package linuxtest

import (
	"context"
	"errors"
	"fmt"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// RunPair runs left and right in order, each on a fresh [Fixture.Restore]
// with config. Each argument list starts with the program name.
// The results are in the same order and include stdout and stderr verbatim.
// A nonzero exit or a signal is a result. An error stops the pair and
// identifies the failed side. Use the results only for diagnostics then.
//
// The first machine closes before the second starts. Changes to guest
// files disappear with it, but both machines use the same external
// resources in config, including any writable mounts.
func (f *Fixture) RunPair(ctx context.Context, config linux.Config, left, right []string) ([2]linux.Result, error) {
	var results [2]linux.Result
	if len(left) == 0 || left[0] == "" {
		return results, errors.New("linuxtest: missing left program")
	}
	if len(right) == 0 || right[0] == "" {
		return results, errors.New("linuxtest: missing right program")
	}
	for i, args := range [2][]string{left, right} {
		side := [2]string{"left", "right"}[i]
		if err := ctx.Err(); err != nil {
			return results, fmt.Errorf("linuxtest: %s: %w", side, err)
		}
		vm, err := f.Restore(config)
		if err != nil {
			return results, fmt.Errorf("%s: %w", side, err)
		}
		results[i], err = vm.Exec(ctx, args[0], args[1:]...)
		if err := errors.Join(err, vm.Close()); err != nil {
			return results, fmt.Errorf("linuxtest: %s %s: %w", side, args[0], err)
		}
	}
	return results, nil
}
