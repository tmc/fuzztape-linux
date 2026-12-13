---
title: "API reference"
description: "Exported types and functions in github.com/tmc/fuzztape-linux/linuxtest."
---

Import `github.com/tmc/fuzztape-linux/linuxtest`. Start with `NewFixture` and
`RunPair` in the [quickstart](quickstart.md). For all declarations, run
`go doc -all github.com/tmc/fuzztape-linux/linuxtest`.

## `Fixture`

Boots and sets up a Linux machine once, snapshots it, and restores isolated copy-on-write machines per test case. Safe for concurrent use. Call `Close` when done. External mounts can carry state between restores.

```go
func NewFixture(ctx context.Context, config linux.Config,
    setup func(context.Context, *linux.Machine) error) (*Fixture, error)
func (f *Fixture) Init(t TB, config linux.Config) *linux.Machine
func (f *Fixture) Restore(config linux.Config) (*linux.Machine, error)
func (f *Fixture) RunPair(ctx context.Context, config linux.Config,
    left, right []string) ([2]linux.Result, error)
func (f *Fixture) Pipe(t TB, config linux.Config, args ...string) *Pipe
func (f *Fixture) Snapshot() *linux.Snapshot
func (f *Fixture) Close() error
```

## `FS`

Writable in-memory filesystem for `linux.Mount` with error injection, torn/corrupted writes, and POSIX file+directory `fsync` power cuts. Survives `vm.Close()` so a test can remount it after a simulated crash.

```go
func NewFS() *FS
func (f *FS) Fail(ops Op, prefix string, err error)
func (f *FS) Tear(name string, n int) (size int, ok bool)
func (f *FS) Corrupt(name string, n int, mask byte) bool
func (f *FS) PowerCut(n int, keep func(name string, unsynced int) int) error
func (f *FS) Events() []Event
func (f *FS) Sync(name string) error
func (f *FS) Open(name string) (fs.File, error)
func (f *FS) ReadFile(name string) ([]byte, error)
func (f *FS) WriteFile(name string, data []byte, perm fs.FileMode) error
func (f *FS) ReadDir(name string) ([]fs.DirEntry, error)
func (f *FS) Stat(name string) (fs.FileInfo, error)
func (f *FS) Mkdir(name string, perm fs.FileMode) error
func (f *FS) Remove(name string) error
func (f *FS) Rename(oldname, newname string) error
func (f *FS) Chmod(name string, mode fs.FileMode) error
func (f *FS) Chtimes(name string, atime, mtime time.Time) error
```

Operation flags for `FS.Fail`: `OpWrite`, `OpRename`, `OpRemove`, `OpMkdir`, `OpSync`. Use `OpAll` for all five.

## `Dialer` & `Conn`

Wraps guest network connections with `fuzztape/faults.Conn` plus `CloseWrite` passthrough and `Stall`/`Resume` (slow peer without TCP reset).

```go
func (d *Dialer) Arm(f func(*Conn))
func (d *Dialer) Connect(ctx context.Context, to net.Destination) (stdnet.Conn, error)
func (d *Dialer) Intercept(ctx context.Context, _ linux.NetworkDial,
    dial func(context.Context) (stdnet.Conn, error)) (stdnet.Conn, error)
func (d *Dialer) Conns() []*Conn

func (c *Conn) Stall()
func (c *Conn) Resume()
func (c *Conn) CloseWrite() error
func (c *Conn) Read(b []byte) (int, error)
func (c *Conn) Write(b []byte) (int, error)
func (c *Conn) Close() error
```

## `NetQueue`

Intercepts guest-to-guest TCP dials on a `linux.Network`, buffering each message so tests can deterministically deliver or drop them in any order.

```go
func NewNetQueue(network *linux.Network) *NetQueue
func (q *NetQueue) Intercept(ctx context.Context, d linux.NetworkDial,
    dial func(context.Context) (stdnet.Conn, error)) (stdnet.Conn, error)
func (q *NetQueue) Deliver(ctx context.Context, idx int) ([]byte, error)
func (q *NetQueue) Drop(idx int) error
func (q *NetQueue) Messages() []QueuedMessage
func (q *NetQueue) Len() int
func (q *NetQueue) Reset()
```

## `Pipe`

Keeps a line-oriented program running inside a guest machine and restarts it automatically if it exits.

```go
func NewPipe(vm *linux.Machine, args ...string) *Pipe
func (p *Pipe) Call(ctx context.Context, req []byte) ([]byte, error)
func (p *Pipe) Kill()
func (p *Pipe) Starts() int
```

## `txtar` reproducers

```go
func ExportTxtar(spec TxtarSpec) ([]byte, error)
func ReplayTxtar(ctx context.Context, fix *Fixture, config linux.Config, archive []byte) error
```
