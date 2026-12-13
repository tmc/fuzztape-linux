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
