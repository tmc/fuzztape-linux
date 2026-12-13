---
title: "WAL crash recovery"
description: "Catch a torn trailing WAL record in 3 operations with FS.Tear, then verify the fix with a passing control."
---

This story comes directly from [linuxtest/wal_test.go](https://github.com/tmc/fuzztape-linux/blob/main/linuxtest/wal_test.go). It tests a minimal shell key-value store running inside the built-in Linux guest against a mounted `linuxtest.FS`.

## System under test

The guest script `/usr/bin/wal` appends `key=val` lines to `/data/log` and reads the latest value for a key:

```sh
#!/bin/sh
L=/data/log
case $1 in
put) echo "$2=$3" >> $L ;;
get) grep "^$2=" $L 2>/dev/null | tail -n1 | cut -d= -f2- ;;
recover) RECOVER ;;
esac
```

The test installs one of two recovery implementations.

- **Buggy (`buggy = true`):** `:` (no-op that leaves a torn trailing line in `/data/log`).
- **Fixed (`buggy = false`):** drops the last line if the file does not end with a newline:
  ```sh
  if [ -s $L ] && [ -n "$(tail -c1 $L)" ]; then sed '$d' $L > $L.tmp && mv $L.tmp $L; fi
  ```

## State machine (`put`, `get`, `powercut`)

Each `fuzztape.Machine` case boots from a cached `Fixture` snapshot with a fresh `linuxtest.FS` mounted at `/data`:

- **`put(key, val)`** runs `wal put <key> <val>` in the guest and updates the reference `model[key]`.
- **`get(key)`** runs `wal get <key>` and asserts it equals `model[key]`.
- **`powercut(n)`** closes the guest machine (`s.vm.Close()`), calls `s.fs.Tear("log", n)` to truncate the latest write, rolls `model[last]` back to `prev` if torn, and boots a fresh machine on the same `FS` (`wal recover`).

## Failing run (buggy recovery)

Run the canary from the [repository checkout](../quickstart.md#try-a-failing-implementation).

```sh
go test -v ./linuxtest -run '^TestWALFindsTornRecord$'
```

Excerpt from a macOS run. Timings and generated cases can vary.

```text
=== RUN   TestWALFindsTornRecord
    … shrunk to 3 ops [{put  applied } {powercut  applied } {get  failed }], replayed 10/10: …
    … get a = "0", want ""
--- PASS: TestWALFindsTornRecord (2.19s)
```

`fuzztape` finds a torn-write failure, shrinks it to a three-operation sequence (`put` → `powercut` → `get`), and reproduces the failure ten times. The test passes because the faulty store returned a partial value.

## Passing control (fixed recovery)

Run the fixed implementation:

```sh
go test -v ./linuxtest -run '^TestWAL$'
```

Excerpt from the same run.

```text
=== RUN   TestWAL
    … health: 30 cases: 30 valid, 0 rejected (0 with no op enabled), 0 overrun; ops: 463 selected, 0 rejected
--- PASS: TestWAL (1.24s)
```

All 30 cases (463 operations, including repeated `powercut` tears and recoveries) pass with zero rejections.
