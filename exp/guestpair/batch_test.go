package guestpair_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmc/fuzztape-linux/exp/guestfs"
	"github.com/tmc/fuzztape-linux/exp/guestpair"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func ExampleBatch() {
	f := fixture()
	defer f.Close()
	echo := []string{"echo", "ok"}
	pairs := []guestpair.Pair{{Left: echo, Right: echo}}
	for _, item := range guestpair.Batch(context.Background(), f, linux.Config{}, pairs, 1) {
		fmt.Println(item.Err, item.Result.Results[0].Stdout == "ok\n")
	}
	// Output: <nil> true
}

func TestBatchIsolation(t *testing.T) {
	f := fixture()
	defer f.Close()
	marker := []string{"touch", "/tmp/marker"}
	check := []string{"sh", "-c", "test ! -e /tmp/marker"}
	dirty, err := (guestfs.Setup{Files: []guestfs.File{{Path: "/tmp/marker"}}}).Prepare()
	if err != nil {
		t.Fatal(err)
	}
	pairs := []guestpair.Pair{{Left: marker, Right: check}, {Left: check, Right: check}, {Left: check, Right: check, Plan: dirty}}
	out := guestpair.Batch(t.Context(), f, linux.Config{}, pairs, 1)
	if len(out) != len(pairs) {
		t.Fatal(len(out))
	}
	for i, o := range out {
		if !o.Started || o.Err != nil || o.Result.Completed != [2]bool{true, true} {
			t.Fatalf("pair %d: %+v", i, o)
		}
		for side, r := range o.Result.Results {
			want := 0
			if i == 2 {
				want = 1
			}
			if r != (linux.Result{ExitCode: want}) {
				t.Fatalf("pair %d side %d: %+v, want exit %d", i, side, r, want)
			}
		}
	}
}

func TestBatchAccounting(t *testing.T) {
	f := fixture()
	defer f.Close()
	ok := []string{"true"}
	both := guestpair.Pair{Left: ok, Right: ok}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	plan, err := (guestfs.Setup{Hook: func(context.Context, *linux.Machine) error { cancel(); return context.Canceled }}).Prepare()
	if err != nil {
		t.Fatal(err)
	}
	abort := both
	abort.Plan = plan
	out := guestpair.Batch(ctx, f, linux.Config{}, []guestpair.Pair{{}, both, abort, both}, 1)
	if len(out) != 4 || out[0].Started || out[0].Err == nil || !out[1].Started || out[1].Err != nil || !out[2].Started || !errors.Is(out[2].Err, context.Canceled) || out[3].Started || !errors.Is(out[3].Err, context.Canceled) {
		t.Fatalf("accounting: %+v", out)
	}
	if got := guestpair.Batch(t.Context(), f, linux.Config{}, []guestpair.Pair{both}, 0); len(got) != 1 || got[0].Started || got[0].Err == nil {
		t.Fatal(got)
	}
}

func TestBatchBound(t *testing.T) {
	f := fixture()
	defer f.Close()
	var active, peak atomic.Int32
	ready := make(chan struct{})
	plan, err := (guestfs.Setup{Hook: func(ctx context.Context, _ *linux.Machine) error {
		n := active.Add(1)
		defer active.Add(-1)
		if n == 2 && peak.CompareAndSwap(0, 2) {
			close(ready)
		}
		if n > 2 {
			return fmt.Errorf("active=%d", n)
		}
		select {
		case <-ready:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}).Prepare()
	if err != nil {
		t.Fatal(err)
	}
	pair := guestpair.Pair{Left: []string{"sh", "-c", "echo out; echo err >&2; exit 3"}, Right: []string{"sh", "-c", "kill -KILL $$"}, Plan: plan}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out := guestpair.Batch(ctx, f, linux.Config{}, []guestpair.Pair{pair, pair, pair}, 2)
	for _, item := range out {
		if item.Err != nil || item.Result.Results != [2]linux.Result{{Stdout: "out\n", Stderr: "err\n", ExitCode: 3}, {ExitCode: -1, Signal: linux.SIGKILL}} {
			t.Fatal(item)
		}
	}
}

func BenchmarkPairs(b *testing.B) {
	cfg := linux.Config{}
	cmd := []string{"true"}
	b.Run("BootSnapshot", func(b *testing.B) {
		for b.Loop() {
			f, err := linuxtest.NewFixture(b.Context(), cfg, nil)
			if err != nil {
				b.Fatal(err)
			}
			if err := f.Close(); err != nil {
				b.Fatal(err)
			}
		}
	})
	f, err := linuxtest.NewFixture(b.Context(), cfg, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	b.Run("RunPair", func(b *testing.B) {
		for b.Loop() {
			if r, err := f.RunPair(b.Context(), cfg, cmd, cmd); err != nil || r != [2]linux.Result{} {
				b.Fatal(r, err)
			}
		}
	})
	for _, limit := range []int{1, 2} {
		b.Run(fmt.Sprintf("Batch%d", limit), func(b *testing.B) {
			pairs := make([]guestpair.Pair, 8)
			for i := range pairs {
				pairs[i] = guestpair.Pair{Left: cmd, Right: cmd}
			}
			var restore, exec, closeTime time.Duration
			for b.Loop() {
				for _, o := range guestpair.Batch(b.Context(), f, cfg, pairs, limit) {
					if o.Err != nil || o.Result.Results != [2]linux.Result{} || o.Result.Completed != [2]bool{true, true} {
						b.Fatal(o)
					}
					for _, tm := range o.Result.Timing {
						restore += tm.Restore
						exec += tm.Exec
						closeTime += tm.Close
					}
				}
			}
			n := float64(b.N * len(pairs))
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/n, "ns/pair")
			b.ReportMetric(float64(restore)/n, "restore-ns/pair")
			b.ReportMetric(float64(exec)/n, "exec-ns/pair")
			b.ReportMetric(float64(closeTime)/n, "close-ns/pair")
		})
	}
}

func TestBatchPartial(t *testing.T) {
	f := fixture()
	defer f.Close()
	stop := errors.New("right setup failed")
	calls := 0
	plan, err := (guestfs.Setup{Hook: func(context.Context, *linux.Machine) error {
		calls++
		if calls == 2 {
			return stop
		}
		return nil
	}}).Prepare()
	if err != nil {
		t.Fatal(err)
	}
	cmd := []string{"echo", "first"}
	pairs := []guestpair.Pair{{Left: cmd, Right: cmd, Plan: plan}, {Left: cmd, Right: cmd}}
	out := guestpair.Batch(t.Context(), f, linux.Config{}, pairs, 1)
	if len(out) != 2 || !out[0].Started || !errors.Is(out[0].Err, stop) ||
		out[0].Result.Completed != [2]bool{true, false} || out[0].Result.Results[0].Stdout != "first\n" ||
		out[1].Err != nil || out[1].Result.Completed != [2]bool{true, true} {
		t.Fatalf("partial batch: %+v", out)
	}
}
