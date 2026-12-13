---
title: "Differential testing & Pipe"
description: "Compare two commands on identical snapshots with RunPair, or query a persistent line-oriented guest in tens of microseconds with Pipe."
---

When testing a reimplementation, parser, or CLI against a reference Linux binary, `linuxtest` offers two execution modes depending on whether each check mutates state or is a pure line-oriented filter.

## `Fixture.RunPair`: full-command differential tests

`Fixture.RunPair(ctx, config, left, right)` restores two independent copies of the same snapshot, runs `left` in the first and `right` in the second, and returns `[2]linux.Result` containing stdout, stderr, exit code, and signal for both:

```go
got, err := fix.RunPair(ctx, linux.Config{},
	[]string{"echo", "hello"},
	[]string{"printf", "hello\n"},
)
```

Use `RunPair` when:
- Output spans multiple lines or exit codes/stderr matter.
- Either command modifies guest files (each side gets an isolated CoW restore).
- You want to compare two versions of a CLI or tool against the same seeded fixture state.

## `Pipe`: persistent line-oriented reference oracles

Spawning a new process or restoring a snapshot takes milliseconds per call. If your reference program reads one request per line on stdin and writes one answer per line on stdout (for example `jq -c --unbuffered .`), keep it running with `Pipe`:

```go
p := fix.Pipe(t, linux.Config{}, "jq", "-c", "--unbuffered", ".")
reply, err := p.Call(ctx, []byte(`{"b":1,"a":2}`))
```

- **Speed:** once started, `p.Call` answers in **tens of microseconds** instead of milliseconds.
- **Automatic restart:** `Pipe` starts the program on its first `Call`, and restarts it automatically if the process exits or a `Call` is abandoned. `p.Starts()` reports how many times it started.
- **Snapshot note:** running processes do not survive a `Fixture` snapshot, so call `fix.Pipe(t, cfg, args...)` per test rather than sharing one `Pipe` across snapshots.

## Choosing between them

| Need | Use | Typical latency |
| :--- | :--- | :--- |
| Compare two CLIs with multiline output or filesystem side effects | `Fixture.RunPair` | Milliseconds per pair |
| High-throughput line-by-line differential oracle (e.g., `jq`, parser) | `Pipe` | Tens of microseconds per call |
| Custom file setup + per-phase timing across two restores | [`exp/guestpair`](exp.md#guestpair) | Milliseconds per pair |
