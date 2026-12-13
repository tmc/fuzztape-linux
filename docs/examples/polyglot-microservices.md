---
title: "Polyglot microservices (recorded local demo)"
description: "Recorded local demonstration of unified fuzztape coverage across 3 Go Linux guest services, 1 C Linux guest service, and headless Brave."
---

A customer retries checkout. Inventory reserves two units, but the order
contains only one. Which service applied the retry twice?

This is a recorded local demo on macOS arm64. The `microshop` module
is unpublished. For a runnable example, try [log recovery](wal-recovery.md).

## Architecture

One `linuxtest.Fixture` VM runs **4 independent Linux `arm64` processes** sharing a `linuxtest.FS` at `/data` over loopback TCP, driven from the host by **headless Brave** over CDP:

1. **`gateway :8080` (Go, `linux/arm64`):** HTTP orchestrator + web frontend (`/`, `/app.js`), built with `go build -cover -covermode=atomic`.
2. **`inventory :8081` (Go, `linux/arm64`):** Stock reservation service persisting `/data/inventory.wal` with file + parent-dir `fsync`.
3. **`orders :8082` (Go, `linux/arm64`):** Order commit service persisting `/data/orders.wal` and calling `pricing-c`.
4. **`pricing-c :8083` (C, `aarch64-linux-musl`):** Compiled with `zig cc -fsanitize-coverage=trace-pc-guard` and exposing `/__cov/drain`.
5. **Headless Brave (V8 / JS):** Drives real clicks on the web UI and exports V8 precise coverage via CDP `Profiler.takePreciseCoverage`.

After each operation, the host harness drains per-op coverage from all 5 layers without restarting the services and reports every hit block to a single `fuzztape.Machine` via `t.Feature("svc:<name>", id)`.

## Recorded local results (Mac, 32s total)

The clean service test ran 25 cases and 125 operations. Four cases
reached new code. Three tests then checked deliberate faults.

- **Retry.** Inventory reserved two units for an order of one.
- **Power cut.** Inventory retained one reservation, while the orders
  service had no matching order.
- **Pricing.** A sequence of purchases produced a negative total of
  `-2000`. A separate browser test also reached the C pricing bug.

The browser run completed 12 cases and 44 operations. Three cases added
coverage. The host reported 81.2% for the gateway, 65.1% for inventory
and 76.9% for orders. V8 recorded 3 of 9 and the C instrumentation
recorded 5 of 50. These counters describe different code and cannot
be added together.

## What the timing covers

The local suite took 32 seconds including guest network tests.
It used a JIT cache and copy-on-write restores. No baseline was measured
here. A passing canary means its check detected the planted bug.
