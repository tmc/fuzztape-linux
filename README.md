---
title: "fuzztape-linux"
description: "Run fuzztape property tests against real Linux programs in-process — no root, no Docker, no KVM — with copy-on-write snapshots, power-cut filesystems, and deterministic network faults."
---

![fuzztape-linux](docs/assets/brand/linux-beak.svg)

Go 1.26+ · v0.1.0 · macOS & Linux · [GitHub](https://github.com/tmc/fuzztape-linux) · [fuzztape](https://github.com/tmc/fuzztape)

Package `linuxtest` runs [fuzztape](https://github.com/tmc/fuzztape) stateful tests against programs inside an in-process Linux machine using [go-linux](https://github.com/tmc/go-linux). Guests can be any `linux/arm64` binary or OCI image, in any language. A `Fixture` boots once and snapshots the machine; each fuzz case restores a fresh copy-on-write clone in milliseconds.

> **License boundary:** `go-linux` links a Linux kernel (GPL-2.0-only) into every test binary that imports this module. Running tests is fine; distributing a compiled test binary puts it under GPL-2.0 terms. `fuzztape-linux`'s own code is MIT.

## Install

Go ignores `replace` directives in dependencies, so your test module needs the same `go-linux` fork that provides guest `fsync`, deterministic scheduling, copy-on-write restores, and network interception:

```sh
go mod edit -replace=github.com/goccy/go-linux=github.com/tmc/go-linux@v0.1.2-0.20261212023457-f641399627fb
go get github.com/tmc/fuzztape-linux/linuxtest@v0.1.0
```

## 1. Smoke test: compare two commands with `RunPair`

Save this as `pair_test.go` and run `go test -run TestPair`. Both commands run on separate restores of the built-in guest snapshot:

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

	got, err := f.RunPair(t.Context(), linux.Config{},
		[]string{"echo", "hello"},
		[]string{"printf", "hello\n"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != got[1] || got[0].ExitCode != 0 || got[0].Stdout != "hello\n" {
		t.Fatalf("unexpected results: %+v", got)
	}
}
```

## 2. Catch a torn WAL record after a power cut

In [linuxtest/wal_test.go](https://github.com/tmc/fuzztape-linux/blob/main/linuxtest/wal_test.go), a tiny shell key-value store appends `key=val` lines to `/data/log` on a mounted `linuxtest.FS`. Each `powercut` op closes the guest, calls `fs.Tear("log", n)` to truncate the latest write, and boots a fresh machine from the snapshot to run `wal recover`.

- **Buggy recovery (no-op `:`):** leaves the partial line in `/data/log`. `TestWALFindsTornRecord` finds the failure and shrinks it to 3 operations in 2.19s:
  ```text
  wal_test.go:118: shrunk to 3 ops [{put  applied } {powercut  applied } {get  failed }], replayed 10/10: apply (op 2): get a = "0", want ""
  --- PASS: TestWALFindsTornRecord (2.19s)
  ```
- **Fixed recovery (passing control):** drops any trailing line missing its newline before accepting reads:
  ```text
  machine.go:500: fuzztape: health: 30 cases: 30 valid, 0 rejected (0 with no op enabled), 0 overrun; ops: 463 selected, 0 rejected
  --- PASS: TestWAL (1.24s)
  ```

See [WAL crash recovery](docs/examples/wal-recovery.md) for the full walkthrough.

## Where to go next

- **[How it works](docs/how-it-works.md)** — CoW snapshots, deterministic execution, fault boundaries, and emulation limits.
- **[Quickstart](docs/quickstart.md)** — install, verify `RunPair`, and run `go test ./exp/...`.
- **[Filesystem & power cuts](docs/filesystem-and-powercut.md)** — `FS`, `Fail`, `Tear`, `Corrupt`, `PowerCut`, and `txtar` reproducers.
- **[Network & clusters](docs/network-and-cluster.md)** — `Dialer`, `Conn.Stall`, `NetQueue`, and `exp/cluster`.
- **[Differential & Pipe](docs/differential-and-pipe.md)** — `RunPair` vs persistent `Pipe` (`jq` in tens of microseconds).
- **[Experimental packages](docs/exp.md)** — `guestfs`, `guestpair`, `failnth`, `cluster`, `crashdisk`, and `fixturepool`.
- **[API reference](docs/api-reference.md)** — exported types and methods in `linuxtest`.
