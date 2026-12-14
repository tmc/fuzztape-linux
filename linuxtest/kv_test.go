package linuxtest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/tmc/fuzztape"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// kvScript is a log-structured key-value store in busybox sh. Every
// fifth line compacts the log; the buggy compaction keeps the first
// record of a key, not the last.
const kvScript = `#!/bin/sh
L=/kv/log
case $1 in
put) echo "$2=$3" >> $L
     n=$(wc -l < $L)
     if [ $((n % 5)) -eq 0 ]; then COMPACT > $L.tmp && mv $L.tmp $L; fi ;;
get) grep "^$2=" $L 2>/dev/null | tail -n1 | cut -d= -f2- ;;
esac
`

var kvCompact = map[bool]string{
	true:  "sort -t= -k1,1 -s -u $L",
	false: "tac $L | sort -t= -k1,1 -s -u",
}

var (
	fixturesMu sync.Mutex
	kvFixtures = map[bool]*Fixture{}
)

// kvFixture saves a machine with the kv program installed.
func kvFixture(t TB, buggy bool) *Fixture {
	fixturesMu.Lock()
	defer fixturesMu.Unlock()
	if f := kvFixtures[buggy]; f != nil {
		return f
	}
	script := strings.Replace(kvScript, "COMPACT", kvCompact[buggy], 1)
	f, err := NewFixture(context.Background(), linux.Config{}, func(ctx context.Context, vm *linux.Machine) error {
		return install(ctx, vm, "usr/bin/kv", script)
	})
	if err != nil {
		t.Fatalf("%v", err)
	}
	kvFixtures[buggy] = f
	return f
}

// install writes an executable file into vm.
func install(ctx context.Context, vm *linux.Machine, name, script string) error {
	fsys, err := vm.FS(ctx)
	if err != nil {
		return err
	}
	defer fsys.Close()
	if err := fsys.WriteFile(name, []byte(script), 0o755); err != nil {
		return err
	}
	_, err = vm.Exec(ctx, "mkdir", "-p", "/kv")
	return err
}

type kvState struct {
	vm    *linux.Machine
	model map[string]string
}

type putArg struct {
	key string
	val int
}

var (
	keyGen = fuzztape.Map(fuzztape.IntRange(0, 2), func(i int) string { return string(rune('a' + i)) })
	putGen = fuzztape.Map(fuzztape.IntRange(0, 29), func(i int) putArg { return putArg{string(rune('a' + i%3)), i / 3} })
)

func kvMachine(buggy bool) fuzztape.Machine[*kvState] {
	return fuzztape.Machine[*kvState]{
		Name: "FuzzKV",
		Init: func(t *fuzztape.T) *kvState {
			return &kvState{vm: kvFixture(t, buggy).Init(t, linux.Config{}), model: map[string]string{}}
		},
		Ops: []fuzztape.Op[*kvState]{
			fuzztape.NewOp("put", putGen, func(t *fuzztape.T, s *kvState, p putArg) {
				mustExec(t, s.vm, "kv", "put", p.key, fmt.Sprint(p.val))
				s.model[p.key] = fmt.Sprint(p.val)
			}),
			fuzztape.NewOp("get", keyGen, func(t *fuzztape.T, s *kvState, k string) {
				if got := strings.TrimSuffix(mustExec(t, s.vm, "kv", "get", k), "\n"); got != s.model[k] {
					t.Fatalf("get %s = %q, want %q", k, got, s.model[k])
				}
			}),
		},
		MaxOps: 24,
	}
}

func TestKV(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	kvMachine(false).Run(t, iters(30))
}

func TestKVFindsCompactionBug(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a machine")
	}
	// put a 0 ×4, put a 1, get a is the shortest failure.
	checkFinds(t, "TestKVBuggy", kvMachine(true), ops(6))
}

func TestKVBuggy(t *testing.T) {
	if !isChild("TestKVBuggy") {
		t.Skip("run by TestKVFindsCompactionBug")
	}
	kvMachine(true).Run(t, 100)
}
