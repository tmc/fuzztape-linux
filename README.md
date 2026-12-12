# fuzztape-linux

Package `linuxtest` runs [fuzztape](https://github.com/tmc/fuzztape)
property tests against programs in a Linux machine inside the test's own
process, using [go-linux](https://github.com/goccy/go-linux). The programs
can be any linux/arm64 binary or OCI image, written in any language. The
test needs no root, no Docker and no KVM, and runs on macOS and Linux.

**License warning.** go-linux links a Linux kernel, under GPL-2.0-only,
into every test binary that imports this module. Running such a binary
is fine. Distributing one puts it under the GPL's terms. See go-linux's
README, "License". This module's own code is MIT.

## What it gives

- `Fixture` boots a machine once, sets it up (installs a program, starts
  a server), and snapshots it. Each fuzztape case then restores its own
  copy in milliseconds. Use it in `Machine.Init`:

  ```go
  Init: func(t *fuzztape.T) *linux.Machine { return fix.Init(t, linux.Config{}) },
  ```

- `FS` is an in-memory file system to mount in the machine.
  - Its changes can fail on demand: `Fail(OpWrite|OpRename, "wal/", syscall.ENOSPC)`. The guest sees the errno from its own write, rename, unlink or mkdir.
  - `Tear` and `Corrupt` damage the latest write to a file, as a power cut would. A test then mounts the same `FS` on a freshly restored machine to check recovery.
- `Dialer` makes the host's end of the machine's network connections
  (`linux.NetworkConfig.Connect`). Each is a `Conn` with the faults of
  fuzztape's `faults.Conn`, and two changes go-linux's network stack needs:
  - `CloseWrite` passes a guest's half-close through.
  - `Stall` delays traffic without an error. go-linux turns any read error other than EOF into a TCP reset, so a "timeout" fault is a reset to the guest.
- `Pipe` keeps a program running in the machine and sends it requests,
  a line each, reading a line back, restarting the program if it exits.
  A stateless filter such as `jq -c .` then answers in tens of
  microseconds instead of the milliseconds of a restore or an `Exec`,
  which makes it a reference implementation for a differential test.

## Limits

- The guest's processor is emulated arm64: guest code runs about 40–200
  times slower than the host.
- A fixture's restores map its memory copy-on-write. Restoring a small
  machine, running `true` in it and closing it takes about 5 ms on an
  arm64 Linux server (`BenchmarkFixtureRestore`); with a full copy of
  the memory it took 12 ms.
- go-linux v0.1.x passes no fsync through to a mounted `FS`; the
  `github.com/tmc/go-linux` fork pinned in `go.mod` adds fsync
  passthrough, which `FS.PowerCut` needs. Without it nothing is ever
  durable, and `Tear` models only the in-flight last write.
- A shared writable mmap of a file on a mount fails, so SQLite's WAL
  mode needs `PRAGMA locking_mode=EXCLUSIVE` there.
- Connections between machines on one `linux.Network` do not pass
  through `NetworkConfig.Connect`, so a `Dialer` does not see them.
- A machine is not deterministic across restores: its clock is the
  host's and its random numbers are reseeded. Single-process,
  request/response programs replay exactly; racy ones may not.
- go-linux is at v0.1.x.

## Name

The package is `linuxtest`, not `linuxmachine`. It holds test fixtures
for go-linux machines, as `net/http/httptest` does for HTTP servers.
"Machine" already names both fuzztape's `Machine` and go-linux's.

## Dependencies

The only dependencies are go-linux and fuzztape. `go.mod` replaces
`github.com/goccy/go-linux` with the
`github.com/tmc/go-linux` fork (for guest fsync passthrough,
deterministic machines, copy-on-write restores and
`Network.SetIntercept`) until those land upstream, and
replaces `github.com/tmc/fuzztape` with a local checkout at `../fuzztape`
until fuzztape v0.6.0 is published.

## Tests

```
go test ./...                      # unit tests, examples, guest tests (~1 min)
go test -short ./...               # no guest machines but the examples
LINUXTEST_REDIS=1 go test ./...    # also redis:7-alpine (pulled from Docker Hub)
LINUXTEST_JQ=1 go test ./...       # also jq 1.7.1 differential tests (ghcr.io/jqlang/jq)
LINUXTEST_SQLITE=1 go test ./...   # also sqlite3 power-cut tests (alpine:3.21)
LINUXTEST_ITERS=200 go test ./...  # more cases for the passing machines
```

The tests that expect a failure run the failing machine in a child
process. They then check that it shrank and that the shrunk input
replays the same failure 10 times out of 10.
