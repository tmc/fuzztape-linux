---
title: Compare two guest commands
description: Install v0.5.0 and check that echo and printf produce the same output from separate restores.
---

## Create a scratch module

- **Go 1.26 or later**
- **macOS or Linux** (no root, no Docker, no KVM required)

```sh
demo=$(mktemp -d)
cd "$demo"
go mod init example.org/pair
```

## Install linuxtest

```sh
go get github.com/tmc/fuzztape-linux/linuxtest@v0.5.0
```

The example uses only `linuxtest` and the standard library. You can also
save the test first and run `go mod tidy` instead of `go get`.
No workspace or replacement directive is required.

The [go-linux fork](https://github.com/tmc/go-linux/blob/9c97594d7e4c30fa6d9dfcbbfeb8ac8cebc46525/README.md#license) links a GPL-2.0-only
Linux kernel into the test binary. This walkthrough runs the test locally.
Review the fork’s license notes before distributing a compiled test
from `go test -c` or another binary that includes the kernel.

## Compare stdout and exit status

Save this as `pair_test.go`.

```go
package pair_test

import (
	"testing"

	"github.com/tmc/fuzztape-linux/linuxtest"
)

func TestPair(t *testing.T) {
	f, err := linuxtest.NewFixture(t.Context(), linuxtest.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	got, err := f.RunPair(t.Context(), linuxtest.Config{},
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

The zero value of [Config](api-reference.md#config) boots the built-in
guest. Each command runs on a separate restore.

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

## Upgrade from v0.3.x

Existing imports of `github.com/tmc/go-linux` still work. For new code,
use `github.com/tmc/go-linux/fuzztapelinux` and its `net` and `oci`
subpackages. Their type aliases let you migrate one file at a time.

```sh
go get github.com/tmc/fuzztape-linux/linuxtest@v0.5.0
go mod tidy
go test ./...
```

## Upgrade from v0.2.0

Change imports of `github.com/goccy/go-linux` and its subpackages to
`github.com/tmc/go-linux/fuzztapelinux` and the matching subpackages. Keep the `linux`
alias. Go treats types from the two paths as distinct, so update code
that passes a configuration, machine or result across package boundaries.

If you added the old replacement for fuzztape-linux, remove it and upgrade
from your module root.

```sh
go mod edit -dropreplace=github.com/goccy/go-linux
go get github.com/tmc/fuzztape-linux/linuxtest@v0.5.0
go mod tidy
go test ./...
```

Check any other dependencies that still need the original import path
before removing a shared replacement. Let fuzztape-linux select its
go-linux revision. Older tags on the fork use the upstream module path.

When upgrading from v0.1.0, change `linux.CPUConfig.JIT` from `true`
to `linux.RegionJIT` or from `false` to `linux.NoJIT`. The zero value
still selects the interpreter.

## Check a development checkout

Run `go test ./...` from the repository root.
Run `scripts/check-consumer.sh` to test the pinned release, fresh installs,
upgrades and local checkout in independent temporary modules.

When updating the fork, push only the intended branch and tag. Avoid
`git push --tags` and mirror pushes. Use `vX.Y.Z-fuzztape.N` for the
guest implementation and `fuzztapelinux/vX.Y.Z` for the alias module.
Run `sh scripts/check-guest-tags.sh` to check the public root tags.
A newer upstream tag can cause `go get -u` to select a release that
declares a different module path.

## Try a failing implementation

The [log recovery walkthrough](examples/wal-recovery.md) checks a deliberate
fault and its repair. Its commands run from the repository root, outside
the scratch module.

```sh
git clone --branch v0.5.0 https://github.com/tmc/fuzztape-linux.git
cd fuzztape-linux
go test -count=1 -v ./linuxtest -run '^(TestWAL|TestWALFindsTornRecord|TestFSGuestErrors)$'
```

All three tests should pass. The log tests reproduce the bug and check
the repaired store. The third checks errors reported to the guest. See [experimental packages](exp.md)
for tests that add partitions, disk faults or fixture pooling.
