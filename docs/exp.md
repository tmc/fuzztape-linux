---
title: "Experimental packages"
description: "Six experimental packages under exp/ for guest file plans, differential pairs, deterministic failure sweeps, partitions, crash disks, and fixture pooling."
---

The six packages under `exp/` live in the same `github.com/tmc/fuzztape-linux` module and share its dependencies. Their APIs may change between releases. Run all six against the built-in guest with:

```sh
go test ./exp/...
```

Each package passed on macOS in the recorded run. Timings vary by host.

| Package | Verified run | Purpose |
| :--- | ---: | :--- |
| [`exp/guestfs`](#guestfs) | `0.61s` | Declaratively install files and assert contents, permissions, and absent paths before or after a command |
| [`exp/guestpair`](#guestpair) | `0.67s` | Apply one `guestfs` plan to two independent restores and time each phase |
| [`exp/failnth`](#failnth) | `0.58s` | Fail successive filesystem operations, one per run, and report which runs failed |
| [`exp/cluster`](#cluster) | `0.77s` | Isolate and reconnect guests on a `linux.Network`, then drop or reorder queued messages |
| [`exp/crashdisk`](#crashdisk) | `0.56s` | Interrupt block writes and reboot with a partially durable disk image |
| [`exp/fixturepool`](#fixturepool) | `0.77s` | Bound concurrent fixture uses and reset machines between calls |

## `guestfs`

Install fixture files and verify guest filesystem assertions cleanly without writing shell one-liners. See [exp/guestfs/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/guestfs/example_test.go).

### Prepare a tree and check the reader

List new directories explicitly. The plan
creates parents before children and copies file bytes, modes and IDs.
An empty directory and a missing parent can produce different results.

```go
reader := guestfs.Identity{UID: 4567, GID: 4567}
mode := fs.FileMode(0o600)
setup := guestfs.Setup{
    Reader: &reader,
    Directories: []guestfs.Directory{
        {Path: "/tmp/empty", Mode: 0o755, Empty: true},
    },
    Files: []guestfs.File{
        {Path: "/tmp/input", Data: []byte("a\x00b"), Owner: &reader},
        {Path: "/tmp/private", Mode: &mode,
            Owner: &guestfs.Identity{}, Denied: true},
    },
    CleanPaths: []string{"/tmp/missing", "/tmp/empty/input"},
}
plan, err := setup.Prepare()
```

Set `config.Process.User = "4567:4567"` and `config.Process.WorkDir = "/tmp"`.
The numeric pair works without `/etc/passwd` or `/etc/group`. The reader
check verifies both IDs. A failed identity lookup stops setup. The check
for a denied file requires the BusyBox English permission diagnostic.
Ownership uses native `Lchown` and `Lstat`. Use a quiescent guest with
trusted parents.

Use `plan.Apply(ctx, vm)` to install and verify the tree. To check a
snapshot without repairing it, use `plan.Verify(ctx, vm)` after restore.
It skips the setup hook and checks the actual command user's identity and
reads when `Reader` is set. For a tree installed as root before snapshot,
prepare a separate verification plan with the reader and expected denials.
Pass `guestfs.Setup{Hook: plan.Verify}` to `guestpair.Run` to check both
restores before the commands run.

## `guestpair`

Apply a single `guestfs` setup plan to two independent restores of a `Fixture`, run a pair of commands, and inspect per-phase timings alongside outputs. See [exp/guestpair/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/guestpair/example_test.go).

### Run a bounded batch

Prepare the setup once and reuse it across pairs.
Each command gets a fresh restore. A limit of one preserves execution
order. Higher limits require concurrency-safe host resources and hooks.

```go
pairs := []guestpair.Pair{
    {Left: left, Right: right, Plan: plan},
    {Left: otherLeft, Right: otherRight, Plan: plan},
}
for i, item := range guestpair.Batch(ctx, fixture, config, pairs, 2) {
    if item.Err != nil {
        t.Errorf("pair %d started=%t completed=%v: %v",
            i, item.Started, item.Result.Completed, item.Err)
        continue
    }
    compare(item.Result.Results[0], item.Result.Results[1])
}
```

Results stay in input order. Each side records stdout, stderr, exit code,
signal and phase timings. Nonzero exits and signals are command outcomes.
Cancellation and setup errors appear on the affected items. Use a context
deadline to bound command time. Compare boot and snapshot cost, `RunPair`
and batches of eight on your host with

```sh
GOWORK=off go test ./exp/guestpair -run '^$' -bench BenchmarkPairs
```

For batches, `ns/pair` measures elapsed time divided by pairs. Phase
metrics sum time spent on both sides per pair, so they overlap across
workers. The benchmark uses `true` to measure harness overhead.

## `failnth`

Systematically fail the 1st, 2nd, ..., Nth filesystem operation across repeated runs to find unhandled error paths without relying on random fault timing. See [exp/failnth/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/failnth/example_test.go).

## `cluster`

Layer node-level network partitions (`Isolate`, `Reconnect`) on top of `linuxtest.NetQueue` for multi-guest distributed systems tests. See [exp/cluster/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/cluster/example_test.go).

## `crashdisk`

Simulate interrupted block-device writes and reboot a fresh guest machine against the partially durable disk image. See [exp/crashdisk/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/crashdisk/example_test.go).

## `fixturepool`

Cap concurrent `Fixture` restores in parallel tests and reset machines between calls. See [exp/fixturepool/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/fixturepool/example_test.go).

The default regression compares eight resets of one previously used machine
with eight fresh restores. It samples time first on each tape, before
other commands can affect the guest clock. It checks guest files, random output,
host program and filesystem events, environment and working directory.
The test replaces the host filesystem and clears program logs between cases.

To run the longer comparison from the repository root, use

```sh
GOWORK=off LINUXTEST_POOL_CAMPAIGN=1 go test -count=1 -v \
  ./exp/fixturepool -run '^TestDiff'
```

The campaign compares 20 pairs of fresh restores and 200 fresh restores
against pooled resets. It also compares clocks after intervening commands.
Under heavy load with the race detector, those later readings have differed
by several milliseconds even without a reported scheduling fallback.
Run the full campaign without race instrumentation to measure these differences.

The campaign also plants five differences and checks that each
shrinks to a single operation. Any reported scheduling fallback fails the
comparison, even when both guests fall back.

The pinned guest advances its monotonic clock by 20 µs per read. Fresh
and pooled runs have differed by up to 13 reads. The test allows up to
15 whole steps (300 µs) on each clock and logs the largest difference.
This tolerance applies only to the clock observations in these tests.
A malformed reading fails.

Running the Consumer workflow manually also runs this campaign on Linux
and macOS. Pushes and pull requests run the shorter regression.
