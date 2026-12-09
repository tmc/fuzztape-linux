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

## Limits

- The guest's processor is emulated arm64: guest code runs about 40–200
  times slower than the host.
- Restore is a full copy of the machine's memory. A small machine takes
  about 2 ms on an Apple-silicon Mac and 7–10 ms on an arm64 Linux
  server. The cost grows with the memory the guest uses.
- go-linux passes no fsync through to a mounted `FS`. `Tear` models the
  in-flight last write, not what an fsync made durable.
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

The only dependencies are go-linux v0.1.1 and fuzztape. fuzztape
v0.6.0 is not yet published, so `go.mod` replaces it with a local
checkout at `../fuzztape`. That replace goes away, and the require moves
to v0.6.0, once v0.6.0 is tagged.

## Tests

```
go test ./...                      # unit tests, examples, guest tests (~1 min)
go test -short ./...               # no guest machines but the examples
LINUXTEST_REDIS=1 go test ./...    # also redis:7-alpine (pulled from Docker Hub)
LINUXTEST_ITERS=200 go test ./...  # more cases for the passing machines
```

The tests that expect a failure run the failing machine in a child
process. They then check that it shrank and that the shrunk input
replays the same failure 10 times out of 10.
