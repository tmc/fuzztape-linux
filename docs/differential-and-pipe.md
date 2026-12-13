---
title: "Differential testing & Pipe"
description: "Compare two commands on identical snapshots with RunPair, or query a persistent line-oriented guest with Pipe."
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

The first guest closes before the second starts. External resources in
`config`, including writable mounts, are shared. To isolate those writes,
supply separate mounts in two calls to `Restore`.

Use `RunPair` when any of these conditions hold.

- Output spans multiple lines or exit codes/stderr matter.
- Either command modifies guest files (each side gets an isolated CoW restore).
- You want to compare two versions of a CLI or tool against the same seeded fixture state.

## `Pipe`: persistent line-oriented reference oracles

For a program that reads one request per line and flushes one answer,
reuse a process. This fragment assumes that setup installed `jq`.

```go
p := fix.Pipe(t, linux.Config{}, "jq", "-c", "--unbuffered", ".")
reply, err := p.Call(ctx, []byte(`{"b":1,"a":2}`))
```

- **Automatic restart:** `Pipe` starts the program on its first `Call`, and restarts it automatically if the process exits or a `Call` is abandoned. `p.Starts()` reports how many times it started.
- Start the pipe after restoring the snapshot. Keep independent cases separate.

## Choosing between them

| Need | Use |
| :--- | :--- |
| Compare two CLIs with multiline output or filesystem side effects | `Fixture.RunPair` |
| High-throughput line-by-line differential oracle (e.g., `jq`, parser) | `Pipe` |
| Custom file setup + per-phase timing across two restores | [`exp/guestpair`](exp.md#guestpair) |
