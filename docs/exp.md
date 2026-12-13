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

## `guestpair`

Apply a single `guestfs` setup plan to two independent restores of a `Fixture`, run a pair of commands, and inspect per-phase timings alongside outputs. See [exp/guestpair/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/guestpair/example_test.go).

## `failnth`

Systematically fail the 1st, 2nd, ..., Nth filesystem operation across repeated runs to find unhandled error paths without relying on random fault timing. See [exp/failnth/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/failnth/example_test.go).

## `cluster`

Layer node-level network partitions (`Isolate`, `Reconnect`) on top of `linuxtest.NetQueue` for multi-guest distributed systems tests. See [exp/cluster/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/cluster/example_test.go).

## `crashdisk`

Simulate interrupted block-device writes and reboot a fresh guest machine against the partially durable disk image. See [exp/crashdisk/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/crashdisk/example_test.go).

## `fixturepool`

Cap concurrent `Fixture` restores in parallel tests and reset machines between calls. See [exp/fixturepool/example_test.go](https://github.com/tmc/fuzztape-linux/blob/main/exp/fixturepool/example_test.go).
