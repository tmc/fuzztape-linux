---
title: "How fuzztape-linux works"
description: "In-process Linux execution, copy-on-write snapshot restores, deterministic guest scheduling, and where faults attach."
---

A fixture saves a running Linux guest so every case can start from the same point.

## Boot once, restore per case

A test separates setup from the steps it wants to vary.

1. `NewFixture(ctx, config, setup)` boots the built-in guest (or your OCI image), runs `setup` (install binaries, seed files, start a daemon), and takes a `linux.Snapshot`.
2. Each `fuzztape` case calls `fix.Init(t, config)` inside `Machine.Init`.
3. `Fixture.Init` restores a copy-on-write clone of the snapshot and registers `t.Cleanup` to close it when the case ends.

Guest writes disappear on restore. Resources supplied by the host can
outlive a machine. Reuse a mounted `linuxtest.FS` to test recovery, or
allocate a fresh one for each independent case.

## Deterministic guests

Use deterministic mode to control the guest clock, randomness and
scheduling. In a machine's initialization function, draw a seed from
the tape to vary the guest between cases. External services and host
callbacks can still change the result. Check the observed failure on replay.

```go
cfg := linux.Config{
	System: linux.SystemConfig{
		Deterministic: true,
		Seed:          int64(t.Uint64()),
	},
}
vm := fix.Init(t, cfg)
```

## Fault boundaries

Choose the boundary the program uses.

| Boundary | Type | What it controls |
| :--- | :--- | :--- |
| Mounted filesystem | `linuxtest.FS` | `Fail` (`EIO`, `ENOSPC` on write/rename/remove/mkdir/sync), `Tear`, `Corrupt`, `PowerCut` (POSIX file + dir `fsync` model) |
| Host–guest TCP | `linuxtest.Dialer` / `Conn` | All `fuzztape/faults.Conn` faults plus `CloseWrite` passthrough and `Stall` (slow peer without TCP reset) |
| Guest–guest TCP | `linuxtest.NetQueue` | Intercepts guest-to-guest dials on a `linux.Network` so the test can drop or reorder messages |
| Reproducer export | `ExportTxtar` / `ReplayTxtar` | Saves failing filesystem state + shell commands into a self-contained `txtar` archive |

## What survives a snapshot?

Install files during setup. A server must detach before the snapshot.
Processes attached through `Exec` or `linux.Cmd`, active connections
and open files on external mounts do not survive. Start a fresh
[pipe](differential-and-pipe.md) after restoring the guest.

For a concrete example, [restart a store with a torn log](examples/wal-recovery.md).

## Keep cases independent

A fresh restore and a pooled reset both return the guest to the saved
snapshot. The host owns everything passed through the configuration.
Choose what to share before starting the next case.

| State | What happens between cases |
| :--- | :--- |
| Guest memory, root filesystem writes and `/tmp` | Each case starts from the snapshot. Install common inputs before taking it. |
| Deterministic clock and random stream | A zero `System` inherits the fixture settings. A nonzero `System` replaces the whole group. Set both `Deterministic` and `Seed` to select a new seed. |
| Host mounts and disks | Writes to shared storage persist. Give each independent case fresh backing storage. Reuse it deliberately for recovery tests. |
| Host programs, callback logs, custom clocks and random readers | Their Go state persists. Reset it separately or allocate it per case. |
| Network peers and queues | A guest reset leaves external peers and queued messages alone. Close connections and drain or replace queues. |

Both sides of `RunPair` use the supplied host resources. For identical
guest file setup, use [guestpair with guestfs](exp.md#guestpair).
For independent writable host mounts, restore twice with separate filesystems.

A [fixture pool](exp.md#fixturepool) shares its configuration across slots.
Finish all work with a machine before the callback returns. A callback
error or panic discards the machine. Cancellation can stop a wait for a
slot, but cannot interrupt a running callback. Close the pool before
closing its fixture.
