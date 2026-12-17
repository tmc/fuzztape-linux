---
title: Test Linux programs from Go
description: Boot a Linux guest once, restore it for each case and see how a program handles a torn write or a delayed reply.
---

![fuzztape-linux](docs/assets/brand/signature-linux-cobalt.svg)

What happens if a program reads half a record after a restart?
With `linuxtest`, a Go test runs the program in a Linux machine inside
the test process. Supply a Linux arm64 binary or an OCI image. The built-in
guest is enough for the first test.

**[Compare two commands](docs/quickstart.md)** · [How snapshots work](docs/how-it-works.md) · [Source](https://github.com/tmc/fuzztape-linux)

## Can a missing newline change a value?

A shell program appends a line to a log. Cut the write short and
restart the guest with the same files. The faulty program reads a value
from the unfinished line. The repaired program discards it.

```text
put → powercut → get
get a = "0", want ""
```

The [recovery test](docs/examples/wal-recovery.md) reduced the failure
to those three operations and reproduced it ten times. See how the
test distinguishes a lost write from a partially applied one.

## Choose a test boundary

- [Filesystem](docs/filesystem-and-powercut.md) for failed writes, damaged records and lost directory updates.
- [Network](docs/network-and-cluster.md) for slow peers and reordered messages.
- [Commands and pipes](docs/differential-and-pipe.md) to compare programs or query a long-running reference.
- [Microshop](docs/examples/polyglot-microservices.md) for a recorded checkout across a browser and four guest services.

## Before you start

Version v0.5.0 requires Go 1.26 or later on macOS or Linux. You can run
the built-in guest without root, Docker or KVM. From a Go module, run

```sh
go get github.com/tmc/fuzztape-linux/linuxtest@v0.5.0
```

The [quickstart](docs/quickstart.md) includes a runnable test and
[upgrade instructions](docs/quickstart.md#upgrade-from-v0-3-x).
Start with `linuxtest.Config{}` for the built-in guest.

This module's code is MIT licensed. The [go-linux fork](https://github.com/tmc/go-linux/blob/9c97594d7e4c30fa6d9dfcbbfeb8ac8cebc46525/README.md#license)
links a GPL-2.0-only Linux kernel into the test binary. Review its license
notes before distributing compiled tests.

[API reference](docs/api-reference.md) · [Experimental packages](docs/exp.md) · [Fuzztape](https://github.com/tmc/fuzztape) · [Writing guide](docs/style.md)
