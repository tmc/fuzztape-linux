---
title: "Polyglot microservices (recorded local demo)"
description: "Recorded local demonstration of unified fuzztape coverage across 3 Go Linux guest services, 1 C Linux guest service, and headless Brave."
---

> **Status: Recorded local demo.** The `microshop` scratch module is not yet published as a standalone public repository. The architecture and numbers below come from a verified local run (`darwin/arm64`, `gotest-lock.sh test -p 2 -v -count=1 ./...`, 32s total) and are documented here to show what `linuxtest` supports across multi-process, multi-language stacks.

## Architecture

One `linuxtest.Fixture` VM runs **4 independent Linux `arm64` processes** sharing a `linuxtest.FS` at `/data` over loopback TCP, driven from the host by **headless Brave** over CDP:

1. **`gateway :8080` (Go, `linux/arm64`):** HTTP orchestrator + web frontend (`/`, `/app.js`), built with `go build -cover -covermode=atomic`.
2. **`inventory :8081` (Go, `linux/arm64`):** Stock reservation service persisting `/data/inventory.wal` with file + parent-dir `fsync`.
3. **`orders :8082` (Go, `linux/arm64`):** Order commit service persisting `/data/orders.wal` and calling `pricing-c`.
4. **`pricing-c :8083` (C, `aarch64-linux-musl`):** Compiled with `zig cc -fsanitize-coverage=trace-pc-guard` and exposing `/__cov/drain`.
5. **Headless Brave (V8 / JS):** Drives real clicks on the web UI and exports V8 precise coverage via CDP `Profiler.takePreciseCoverage`.

After each operation, the host harness drains per-op coverage from all 5 layers without restarting the services and reports every hit block to a single `fuzztape.Machine` via `t.Feature("svc:<name>", id)`.

## Recorded local results (Mac, 32s total)

| Test | Duration | Outcome / Bug Caught | Unified Coverage |
| :--- | ---: | :--- | :--- |
| `TestMicroshopCleanMultiServiceCoverage` | `10.76s` | **PASS** — 25 cases / 125 ops (`4/25` kept for new code) | `gateway` 75.0%, `inventory` 73.6%, `orders` 79.0% |
| `TestMicroshopCanaryRetryLeak` | `1.84s` | **PASS** — caught `inventory.reserved=2 != orders.total_qty=1` | `gateway` 76.2%, `inventory` 58.1%, `orders` 65.0% |
| `TestMicroshopCanaryCrashSplitBrain` | `1.88s` | **PASS** — caught `inventory.reserved=1 != orders.total_qty=0` after `PowerCut` | `gateway` 68.8%, `inventory` 69.8%, `orders` 67.1% |
| `TestMicroshopCanaryDeepSaga` | `1.57s` | **PASS** — caught `negative order total: min_total=-2000` | `gateway` 68.8%, `inventory` 56.6%, `orders` 66.4% |
| `TestMicroshopPolyglotWebE2E` | `8.70s` | **PASS** — 12 cases / 44 ops (`3/12` kept across all 5 layers) | `gateway` 81.2%, `inventory` 65.1%, `orders` 76.9%, Brave V8 33.3% (`3/9`), C sancov 10.0% (`5/50`) |
| `TestMicroshopWebTriggersCPricingBug` | `3.78s` | **PASS** — caught `Browser -> Go -> C`: `min_total=-2000` | `gateway` 77.5%, `inventory` 56.6%, `orders` 70.6%, Brave V8 50.0% (`3/6`), C sancov 4.0% (`2/50`) |

## Why `linuxtest` made this fast

With `go-linux`'s `JITCache` and copy-on-write snapshot restores (`PrepareCoW`), booting 4 Linux processes once and restoring per case kept the entire 3-package suite (including guest fault-mesh tests for `timeout`, `drop`, `half`, and `rst`) to **32 seconds** on macOS.
