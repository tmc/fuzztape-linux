---
title: "API reference"
description: "Exported types and functions in github.com/tmc/fuzztape-linux/linuxtest."
---

Import `github.com/tmc/fuzztape-linux/linuxtest`. Start with `NewFixture` and
`RunPair` in the [quickstart](quickstart.md). For all declarations, run
`go doc -all github.com/tmc/fuzztape-linux/linuxtest`.

## `Config`

Use `linuxtest.Config{}` for the built-in guest. For a custom setup, import
`github.com/tmc/go-linux/fuzztapelinux` as `linux`. The two packages use
the same configuration type.

```go
type Config = linux.Config
```

The guest package aliases the types in the underlying fork. See the
[configuration fields](https://pkg.go.dev/github.com/tmc/go-linux@v0.1.2-fuzztape.1#Config),
[machine methods](https://pkg.go.dev/github.com/tmc/go-linux@v0.1.2-fuzztape.1#Machine),
[command results](https://pkg.go.dev/github.com/tmc/go-linux@v0.1.2-fuzztape.1#Result),
[network policies](https://pkg.go.dev/github.com/tmc/go-linux@v0.1.2-fuzztape.1/net)
and [OCI images](https://pkg.go.dev/github.com/tmc/go-linux@v0.1.2-fuzztape.1/oci).
To inspect the implementation selected by your module, run the following
after installing `linuxtest`.

```sh
go doc github.com/tmc/go-linux.Config
go doc github.com/tmc/go-linux.Machine.Close
```

## `Fixture`

Boots and sets up a Linux machine once, snapshots it, and restores isolated copy-on-write machines per test case. Safe for concurrent use. Call `Close` when done. External mounts can carry state between restores.

```go
func NewFixture(ctx context.Context, config Config,
    setup func(context.Context, *linux.Machine) error) (*Fixture, error)
func NewRecipeFixture(ctx context.Context, config Config, digest [32]byte,
    setup func(context.Context, *linux.Machine) error) (*Fixture, error)
func NewSnapshotFixture(config Config, digest [32]byte,
    snap *linux.Snapshot) (*Fixture, error)
func (f *Fixture) RestoreSnapshot(snap *linux.Snapshot,
    config Config) (*linux.Machine, error)
func (f *Fixture) Init(t TB, config Config) *linux.Machine
func (f *Fixture) Restore(config Config) (*linux.Machine, error)
func (f *Fixture) RunPair(ctx context.Context, config Config,
    left, right []string) ([2]linux.Result, error)
func (f *Fixture) Pipe(t TB, config Config, args ...string) *Pipe
func (f *Fixture) Snapshot() *linux.Snapshot
func (f *Fixture) Close() error
```

To reuse a saved guest across runs, write its snapshot with
`f.Snapshot().WriteTo(w)` and load it with `linux.ReadSnapshot(r)`.
Pass the snapshot and original boot configuration to `NewSnapshotFixture`.
Use `f.RestoreSnapshot` for an intermediate checkpoint that shares the
fixture’s restore defaults. Close restored machines before the fixture.

When setup depends on a recipe, pass its SHA-256 digest to
`NewRecipeFixture` or `NewSnapshotFixture`. Both replay manifests include
`recipeSHA256` for nonzero digests. Keep the original recipe and inputs
for replay. The fixture trusts the digest supplied by the caller.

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
func ReplayTxtar(ctx context.Context, fix *Fixture, config Config,
    archive []byte) error
```

## Replay manifests

Added in v0.2.0.

```go
func (f *Fixture) ReplayManifest(token string, config Config,
    program, modules []byte) ([]byte, error)
```

Use the minimized replay token, the restore configuration, and the exact
guest program or script bytes. For `modules`, capture the output of this
command in the same module and workspace used to build the test.

```sh
go list -m -json github.com/tmc/fuzztape-linux github.com/tmc/fuzztape \
  github.com/tmc/go-linux github.com/tmc/go-linux/fuzztapelinux github.com/goccy/linuxwasm2go
```

The JSON manifest carries the tape inside the token, the guest program's
SHA-256, selected guest settings, the Go version, host platform and module
versions. Local modules show as `local`. Save their revisions separately.
Keep the original fixture and program for replay. The manifest omits
environment variables, mount contents and host callbacks. Review the tape
and guest paths before sharing. Use `ExportTxtar` to save mounted files
and shell commands alongside the manifest.

### Record both sides of a comparison

```go
func (f *Fixture) PairReplayManifest(token string, config Config,
    programs [2][]byte, fixture [32]byte, modules []byte) ([]byte, error)
```

Pass the exact left and right program bytes, in that order, and the
[prepared tree](exp.md#guestfs) digest from `plan.SHA256()`. The manifest
records `programsSHA256` and `fixtureSHA256`. The digest covers declared
files, directories, modes, ownership, absence and reader expectations.
It excludes hook code, pre-existing guest state and external resources.
Record those separately if they affect replay.

Both manifest methods put boot settings under `setup` and effective restore
settings at the top level. They record the configured user, working
directory, mount paths, deterministic flag, seed and presence of custom
clock and random sources. Verify the reader on each restore before
comparing output. The caller chooses how to compare volatile fields.

### Replay the log recovery example

From the repository root, save the [WAL test](examples/wal-recovery.md)
artifact and extract the token with `jq`.

```sh
export GOWORK=off
out=$(mktemp -d)
go test -count=1 -artifacts -outputdir "$out" ./linuxtest \
  -run '^TestWALFindsTornRecord$'
token=$(jq -er .token "$(find "$out" -name wal.json)")
LINUXTEST_CHILD=TestWALBuggy go test -count=1 ./linuxtest \
  -run '^TestWALBuggy$' -args -fuzztape.replay="$token"
```

The first test passes when it finds and reproduces a torn record.
The second runs the deliberately faulty implementation directly.
Expect a failing read and a line confirming the token's operation sequence.
