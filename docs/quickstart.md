---
title: Compare two guest commands
description: Install v0.1.0 and check that echo and printf produce the same output from separate restores.
---

## Create a scratch module

- **Go 1.26 or later**
- **macOS or Linux** (no root, no Docker, no KVM required)

```sh
demo=$(mktemp -d)
cd "$demo"
export GOWORK=off
go mod init example.org/pair
```

## Add the module and `go-linux` fork

Go ignores `replace` directives inside dependencies, so add the `go-linux` fork replacement in your own `go.mod`.

```sh
go mod edit -replace=github.com/goccy/go-linux=github.com/tmc/go-linux@v0.1.2-0.20261212023457-f641399627fb
go get github.com/tmc/fuzztape-linux/linuxtest@v0.1.0
```

When upgrading, match the fork revision in the new release’s `go.mod`.

The [go-linux fork](https://github.com/tmc/go-linux) links a GPL-2.0-only
Linux kernel into the test binary. This walkthrough runs the test locally.
Review the fork’s license notes before distributing a compiled test
from `go test -c` or another binary that includes the kernel.

## Compare stdout and exit status

Save this as `pair_test.go`.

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

Run just this test.

```sh
go test -count=1 -v -run '^TestPair$'
```

Look for these lines. The elapsed time varies.

```text
=== RUN   TestPair
--- PASS: TestPair (0.05s)
```

Both programs wrote `hello` followed by a newline and exited successfully.
Try removing `\n` from the format string. The test should fail even
though both commands exit successfully. Restore it and rerun the test.

## Try a failing implementation

The [log recovery walkthrough](examples/wal-recovery.md) checks a deliberate
fault and its repair. Its commands run from the repository root, outside
the scratch module. Use a fresh shell or run `unset GOWORK` first.

```sh
git clone --branch v0.1.0 https://github.com/tmc/fuzztape-linux.git
cd fuzztape-linux
go test -count=1 -v ./linuxtest -run '^(TestWAL|TestWALFindsTornRecord|TestFSGuestErrors)$'
```

All three tests should pass. The log tests reproduce the bug and check
the repaired store. The third checks errors reported to the guest. See [experimental packages](exp.md)
for tests that add partitions, disk faults or fixture pooling.
