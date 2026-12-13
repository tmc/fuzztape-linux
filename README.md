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

## Install

Use Go 1.26 or later. Run these commands in the module containing your
tests. Go ignores replacements in dependencies, so your module needs
the same [go-linux fork](https://github.com/tmc/go-linux) as this one.
It supplies guest fsync, deterministic execution, copy-on-write restores
and network interception. The replacement applies to the entire module.

```sh
go mod edit -replace=github.com/goccy/go-linux=github.com/tmc/go-linux@v0.1.2-0.20261212023457-f641399627fb
go get github.com/tmc/fuzztape-linux/linuxtest@v0.1.0
```

Save this as `pair_test.go` and run `go test -run TestPair`. Both commands
start from the same snapshot of the built-in guest.

```go
package pair_test

import (
	"testing"

	linux "github.com/goccy/go-linux"
	"github.com/tmc/fuzztape-linux/linuxtest"
)

func TestPair(t *testing.T) {
	f, err := linuxtest.NewFixture(t.Context(), linux.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	left := []string{"echo", "hello"}
	right := []string{"printf", "hello\n"}
	got, err := f.RunPair(t.Context(), linux.Config{}, left, right)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != got[1] || got[0].ExitCode != 0 || got[0].Stdout != "hello\n" {
		t.Fatalf("unexpected results: %+v", got)
	}
}
```

## What it gives

- `Fixture` boots a machine once, sets it up (installs a program, starts
  a server), and snapshots it. Each fuzztape case then restores its own
  copy in milliseconds. Use it in `Machine.Init`:

  ```go
  Init: func(t *fuzztape.T) *linux.Machine { return fix.Init(t, linux.Config{}) },
  ```

  A fixture made with `linux.SystemConfig{Deterministic: true}` restores
  deterministic machines: the same clock and random numbers in each, and
  the same scheduling of the guest's processes. To vary the random
  numbers by case, draw the seed from the tape:
  `linux.SystemConfig{Deterministic: true, Seed: int64(t.Uint64())}`.

- `Fixture.RunPair` runs two commands on separate restores of the same
  snapshot. It returns both programs' stdout, stderr, exit codes and
  signals. Use it for differential tests with multiline output or
  programs that change guest files. Put fixtures in the guest after
  boot, before taking the snapshot. Writable host mounts can carry
  changes from one run to the next.
- `FS` is an in-memory file system to mount in the machine.
  - Its changes can fail on demand: `Fail(OpWrite|OpRename, "wal/", syscall.ENOSPC)`. The guest sees the errno from its own write, rename, unlink or mkdir.
  - `Tear` and `Corrupt` damage the latest write to a file, as a power cut would. A test then mounts the same `FS` on a freshly restored machine to check recovery.
- `Dialer` makes the host's end of the machine's network connections
  (`linux.NetworkConfig.Connect`), and of connections between machines
  on a `linux.Network` (`Network.SetIntercept(d.Intercept)`). Each is a
  `Conn` with the faults of fuzztape's `faults.Conn`, and two changes
  go-linux's network stack needs:
  - `CloseWrite` passes a guest's half-close through.
  - `Stall` delays traffic without an error. go-linux turns any read error other than EOF into a TCP reset, so a "timeout" fault is a reset to the guest.
- `NetQueue` buffers one message per guest TCP connection. The sender
  closes its write side and receives EOF. The test can drop messages or
  deliver them in any order and inspect the replies. Use it for one-way
  messages where a sender can continue without the reply.
- `Pipe` keeps a program running in the machine and sends it requests,
  a line each, reading a line back, restarting the program if it exits.
  A stateless filter such as `jq -c .` then answers in tens of
  microseconds instead of the milliseconds of a restore or an `Exec`,
  which makes it a reference implementation for a differential test.

## Experimental packages

The packages under `exp/` use the same module and dependencies. Their
APIs may change between releases. Each link opens runnable examples.

| Package | Use |
| --- | --- |
| [guestfs](exp/guestfs/example_test.go) | Install files and check contents, permissions and absent paths before a command. |
| [guestpair](exp/guestpair/example_test.go) | Apply one guestfs plan to two independent restores and time each phase. |
| [failnth](exp/failnth/example_test.go) | Fail successive operations, one per run, and report which runs failed. |
| [cluster](exp/cluster/example_test.go) | Isolate and reconnect guests, then drop or reorder queued messages. |
| [crashdisk](exp/crashdisk/example_test.go) | Interrupt block writes and reboot with a partially durable disk image. |
| [fixturepool](exp/fixturepool/example_test.go) | Bound concurrent fixture uses and reset machines between calls. |

Run `go test ./exp/...` to exercise all six packages with the built-in guest.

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
- A machine is deterministic across restores only with
  `System.Deterministic`. Without it its clock is the host's and its
  random numbers are reseeded; single-process, request/response
  programs replay exactly, racy ones do not.
- A deterministic machine keeps to lockstep with the host only while
  each command finishes or idles within a second of host time. A guest
  that keeps busy longer, as on a loaded host, goes on in a way that
  depends on timing; `System.OnFallback` reports it. A `Pipe` is not in
  lockstep at all: its first request waits that second, and every
  request falls back.
- A deterministic machine's clock starts at a fixed date and advances
  20 µs each time the guest reads it, not with the host's time.
- go-linux is at v0.1.x.

## Name

The package is `linuxtest`, not `linuxmachine`. It holds test fixtures
for go-linux machines, as `net/http/httptest` does for HTTP servers.
"Machine" already names both fuzztape's `Machine` and go-linux's.

## Tests

From a clone, `go test ./...` uses the fork pinned in `go.mod` and
[fuzztape v0.5.0](https://github.com/tmc/fuzztape/tree/v0.5.0).
Use `GOWORK=off` to test those versions if a local workspace is active.

```
go test ./...                      # unit tests, examples, guest tests
go test -short ./...               # short tests and examples
LINUXTEST_REDIS=1 go test ./...    # also redis:7-alpine (pulled from Docker Hub)
LINUXTEST_JQ=1 go test ./...       # also jq 1.7.1 differential tests (ghcr.io/jqlang/jq)
LINUXTEST_SQLITE=1 go test ./...   # also sqlite3 power-cut tests (alpine:3.21)
LINUXTEST_ITERS=200 go test ./...  # more cases for the passing machines
```

The tests that expect a failure run the failing machine in a child
process. They then check that it shrank and that the shrunk input
replays the same failure 10 times out of 10.
