---
title: "Quickstart"
description: "Install fuzztape-linux, run your first RunPair smoke test, and exercise all six experimental packages."
---

## Prerequisites

- **Go 1.26 or later**
- **macOS or Linux** (no root, no Docker, no KVM required)
- A Go module for your tests

## 1. Add the module and `go-linux` fork

Go ignores `replace` directives inside dependencies, so add the `go-linux` fork replacement in your own `go.mod`:

```sh
go mod edit -replace=github.com/goccy/go-linux=github.com/tmc/go-linux@v0.1.2-0.20261212023457-f641399627fb
go get github.com/tmc/fuzztape-linux/linuxtest@v0.1.0
```

## 2. Run the `RunPair` smoke test

Create `pair_test.go`:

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

Run it:

```sh
go test -v -run TestPair .
```

## 3. Run the repo's built-in tests

If you have `github.com/tmc/fuzztape-linux` checked out locally, run the WAL recovery pair (failing canary + passing control) and all six `exp/` packages:

```sh
go test -v ./linuxtest -run '^(TestWAL|TestWALFindsTornRecord|TestFSGuestErrors)$'
go test ./exp/...
```

Expected output:

```text
ok  	github.com/tmc/fuzztape-linux/linuxtest	4.027s
ok  	github.com/tmc/fuzztape-linux/exp/cluster	0.774s
ok  	github.com/tmc/fuzztape-linux/exp/crashdisk	0.563s
ok  	github.com/tmc/fuzztape-linux/exp/failnth	0.577s
ok  	github.com/tmc/fuzztape-linux/exp/fixturepool	0.770s
ok  	github.com/tmc/fuzztape-linux/exp/guestfs	0.608s
ok  	github.com/tmc/fuzztape-linux/exp/guestpair	0.674s
```

Next: read [Filesystem & power cuts](filesystem-and-powercut.md) or jump straight to the [WAL crash recovery](examples/wal-recovery.md) walkthrough.
