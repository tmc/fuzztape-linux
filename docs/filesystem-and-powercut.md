---
title: "Filesystem & power cuts"
description: "Inject EIO/ENOSPC errors, tear or corrupt writes, simulate POSIX fsync power cuts, and export txtar reproducers."
---

`linuxtest.FS` is a writable in-memory filesystem mounted into a guest via `linux.Mount{Path: "/data", FS: fs}`. Because `FS` lives in host memory, it survives when a guest `linux.Machine` is closed—so a test can cut power, damage the filesystem, and mount the same `FS` onto a freshly restored machine to check recovery.

## Fault injection (`FS.Fail`)

Arm errors on specific operations (`OpWrite`, `OpRename`, `OpRemove`, `OpMkdir`) matching a path prefix:

```go
fs := linuxtest.NewFS()
fs.Fail(linuxtest.OpWrite|linuxtest.OpRename, "wal/", syscall.ENOSPC)
```

The guest receives the exact errno (`EIO`, `ENOSPC`, etc.) from its own `write(2)`, `rename(2)`, `unlink(2)`, or `mkdir(2)` syscall. `TestFSGuestErrors` verifies all five paths (`create_EIO`, `append_ENOSPC`, `rename_EIO`, `remove_EIO`, `mkdir_ENOSPC`).

## Torn writes and corruption (`Tear`, `Corrupt`)

- `fs.Tear(name, n)` truncates the latest write to `name` after `n` bytes, simulating a crash mid-append. Returns `(size, true)` if the file was shortened.
- `fs.Corrupt(name, n, mask)` XORs byte `n` of the latest write with `mask`, simulating silent bit corruption before a checksum check.

```go
s.vm.Close()
if _, torn := s.fs.Tear("log", n); torn {
	s.model[s.last] = s.prev
}
s.vm = s.fix.Init(t, linux.Config{Mounts: []linux.Mount{{Path: "/data", FS: s.fs}}})
```

## POSIX durability and `PowerCut`

`go-linux` translates each guest `write(2)` into `WriteFile` and each `fsync(2)` into `Sync`. `FS` tracks durable state separately from unsynced state:

- `fsync` on a **file** makes its contents durable.
- `fsync` on a **directory** makes creates, removes, and renames in that directory durable.
- `fs.PowerCut(n, keep)` rolls the filesystem back to event `n` (from `fs.Events()`), discarding unsynced data and directory entries (optionally retaining a prefix chosen by `keep(name, unsynced)`).

If your guest writes a new WAL file and calls `fsync` on the file but forgets to `fsync` the parent directory, `PowerCut` drops the newly created file—catching a real POSIX durability bug.

## Self-contained `txtar` reproducers

When a stateful test fails, `ExportTxtar` packages the surviving `FS` tree, op trace, guest shell commands, and expected output into a single `txtar` archive that `ReplayTxtar` can execute on a fresh machine:

```go
archive, err := linuxtest.ExportTxtar(linuxtest.TxtarSpec{
	Comment:  "torn WAL tail after power cut",
	FS:       s.fs,
	Mount:    "/data",
	Commands: []string{"wal recover", "wal get a"},
	Expected: "",
})
```
