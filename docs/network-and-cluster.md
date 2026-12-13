---
title: "Network & clusters"
description: "Intercept host-guest and guest-guest TCP connections with Dialer, Conn.Stall, NetQueue, and exp/cluster."
---

`linuxtest` provides two complementary layers for deterministic network testing across Linux guests: `Dialer`/`Conn` for stream-level faults and `NetQueue` for message-level drop and reordering.

## Host–guest and stream faults (`Dialer` & `Conn`)

Attach a `Dialer` to a guest's `linux.NetworkConfig.Connect` (for guest-to-host connections) or to a `linux.Network` via `network.SetIntercept(d.Intercept)` (for guest-to-guest connections):

```go
var d linuxtest.Dialer
d.Arm(func(c *linuxtest.Conn) {
	c.Stall() // hold traffic without returning an error
})
```

Each `linuxtest.Conn` embeds `fuzztape/faults.Conn` (short reads/writes, delayed errors, drops) and adds two behaviors required by `go-linux`'s TCP stack:

1. **`CloseWrite` passthrough:** forwards a guest's `shutdown(SHUT_WR)` as EOF to the host peer so half-closed request/response protocols do not hang.
2. **`Stall` / `Resume`:** `go-linux` converts any read error other than `io.EOF` into a TCP `RST`, so `faults.Conn.TimeoutRead` appears as a connection reset to the guest. Use `c.Stall()` to simulate a genuinely slow or blackholed peer, and `c.Resume()` to unstick it.

## Deterministic message reordering (`NetQueue`)

`NetQueue` intercepts guest-to-guest TCP dials on a `linux.Network` and buffers each connection's payload as a `QueuedMessage` instead of forwarding it immediately:

```go
var net linux.Network
q := linuxtest.NewNetQueue(&net)
```

- When a guest connects, writes a message, and closes its write half, `NetQueue` buffers the bytes and returns `io.EOF` to the sender so it does not block.
- Your `fuzztape.Machine` then draws from the tape to call:
  - `q.Deliver(ctx, idx)` — opens the real destination connection, delivers message `idx`, and returns the reply.
  - `q.Drop(idx)` — discards message `idx`.
  - `q.Messages()` / `q.Len()` — inspects the pending queue.
- Set `q.Match = func(d linux.NetworkDial) bool { ... }` to queue only selected routes while letting control/health traffic pass straight through.

## Multi-guest partitions (`exp/cluster`)

For multi-node tests where you want node-level isolation (`Isolate` / `Reconnect`) layered on top of `NetQueue`, see [`exp/cluster`](exp.md#cluster).
