---
title: "How fuzztape-linux works"
description: "In-process Linux execution, copy-on-write snapshot restores, deterministic guest scheduling, and where faults attach."
---

`fuzztape-linux` puts a real Linux kernel inside your `go test` process so `fuzztape` can drive arbitrary `linux/arm64` binaries—written in Go, C, Rust, Python, or shell—under deterministic fault injection.

## Boot once, restore per case

Booting a Linux machine from scratch takes hundreds of milliseconds. `linuxtest.Fixture` pays that cost once:

1. `NewFixture(ctx, config, setup)` boots the built-in guest (or your OCI image), runs `setup` (install binaries, seed files, start a daemon), and takes a `linux.Snapshot`.
2. Each `fuzztape` case calls `fix.Init(t, config)` inside `Machine.Init`.
3. `Fixture.Init` restores a copy-on-write clone of the snapshot in milliseconds and registers `t.Cleanup` to close it when the case ends.

Because every case starts from an identical memory and filesystem snapshot, cases share no state unless you deliberately mount a persistent `linuxtest.FS` across a reboot.

## Deterministic guests

Configure `linux.SystemConfig{Deterministic: true}` on the fixture to fix the guest's clock, random numbers, and process scheduling across restores. To vary guest randomness per fuzz case while keeping every failure 100% replayable from its `fuzztape` tape, draw the guest seed from the tape:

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

Faults attach at the host–guest boundary, so they work identically regardless of what language the guest binary is written in:

| Boundary | Type | What it controls |
| :--- | :--- | :--- |
| Mounted filesystem | `linuxtest.FS` | `Fail` (`EIO`, `ENOSPC` on write/rename/remove/mkdir), `Tear`, `Corrupt`, `PowerCut` (POSIX file + dir `fsync` model) |
| Host–guest TCP | `linuxtest.Dialer` / `Conn` | All `fuzztape/faults.Conn` faults plus `CloseWrite` passthrough and `Stall` (slow peer without TCP reset) |
| Guest–guest TCP | `linuxtest.NetQueue` | Intercepts guest-to-guest dials on a `linux.Network` so the test can drop or reorder messages |
| Reproducer export | `ExportTxtar` / `ReplayTxtar` | Saves failing filesystem state + shell commands into a self-contained `txtar` archive |

## Limits and performance

- **Emulated arm64 CPU:** Guest instructions are emulated in software (`40–200×` slower than native host execution). Keep guest per-op work small, or use a persistent [Pipe](differential-and-pipe.md) (`tens of µs` per line) instead of spawning a new process on every op.
- **Processes do not survive snapshots:** A `Fixture` snapshots memory and filesystem state, not host-attached `Pipe` streams. Use `fix.Pipe(t, cfg, args...)` to attach a `Pipe` to a freshly restored machine.
- **License boundary:** Every test binary importing `linuxtest` links `go-linux`'s GPL-2.0-only Linux kernel. Running tests internally does not distribute the binary; distributing a compiled test binary invokes GPL-2.0.
