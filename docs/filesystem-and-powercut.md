---
title: "Filesystem & power cuts"
description: "Inject EIO/ENOSPC errors, tear or corrupt writes, simulate POSIX fsync power cuts, and export txtar reproducers."
---

`linuxtest.FS` is a writable in-memory filesystem mounted into a guest via `linux.Mount{Path: "/data", FS: fs}`. Because `FS` lives in host memory, it survives when a guest `linux.Machine` is closed, so a test can cut power, damage the filesystem, and mount the same `FS` onto a freshly restored machine to check recovery.

## Fault injection (`FS.Fail`)

Choose operations with `OpWrite`, `OpRename`, `OpRemove`, `OpMkdir` or
`OpSync`. Use `OpAll` to match all five under a path prefix.

```go
fs := linuxtest.NewFS()
fs.Fail(linuxtest.OpWrite|linuxtest.OpRename, "wal/", syscall.ENOSPC)
```

The guest receives the exact errno (`EIO`, `ENOSPC`, etc.) from its own `write(2)`, `rename(2)`, `unlink(2)`, or `mkdir(2)` syscall. `TestFSGuestErrors` verifies all five paths (`create_EIO`, `append_ENOSPC`, `rename_EIO`, `remove_EIO`, `mkdir_ENOSPC`).

## Torn writes and corruption (`Tear`, `Corrupt`)

Check the return value before counting a fault. Both methods require
a strict append. The new contents must start with all the old bytes
and be longer. An in-place overwrite or truncation leaves the file
unchanged by fault injection. In that case `Tear` returns `(0, false)`
and `Corrupt` returns `false`. Use `PowerCut` below to test whether an
unsynced overwrite survives a crash.

- `fs.Tear(name, n)` truncates the latest write to `name` to a nonempty, strict prefix of the appended bytes chosen by `n`, simulating a crash mid-append. Returns `(size, true)` if the file was shortened. An append shorter than two bytes cannot be torn.
- `fs.Corrupt(name, n, mask)` uses `n` to select one byte appended by the latest write and XORs it with `mask` (zero selects `0x55`), simulating silent bit corruption before a checksum check.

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
- `fs.PowerCut(n, keep)` models a cut after the first `n` changes in `fs.Events()`, discarding unsynced data and directory entries (optionally retaining a prefix chosen by `keep(name, unsynced)`).

If your guest writes a new WAL file and calls `fsync` on the file but forgets to `fsync` the parent directory, `PowerCut` drops the newly created file in this model. This is one possible crash outcome.

## Save a reproducer

The following fragment saves files and commands. Supply a fixture with
the same `wal` program installed when replaying the archive. Include
`TxtarSpec.Records` if the operation trace should accompany the files.

```go
archive, err := linuxtest.ExportTxtar(linuxtest.TxtarSpec{
	Comment:  "torn WAL tail after power cut",
	FS:       s.fs,
	Mount:    "/data",
	Commands: []string{"wal recover", "wal get a"},
	Expected: "",
})
```
