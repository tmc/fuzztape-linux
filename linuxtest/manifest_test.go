package linuxtest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os/exec"
	"testing"

	"github.com/tmc/fuzztape"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func replayModules(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "go", "list", "-m", "-json",
		"github.com/tmc/fuzztape-linux", "github.com/tmc/fuzztape",
		"github.com/tmc/go-linux",
		"github.com/tmc/go-linux/fuzztapelinux", "github.com/goccy/linuxwasm2go").Output()
}

func ExampleFixture_ReplayManifest() {
	ctx := context.Background()
	f, err := NewFixture(ctx, linux.Config{}, nil)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	modules, err := replayModules(ctx)
	if err != nil {
		panic(err)
	}
	m := fuzztape.Machine[int]{
		Init: func(*fuzztape.T) int { return 0 },
		Ops:  []fuzztape.Op[int]{{Name: "read", Apply: func(*fuzztape.T, int) {}}},
	}
	token := m.EncodeReplayToken("TestRead", []byte{0})
	data, err := f.ReplayManifest(token, linux.Config{}, []byte("#!/bin/sh\ncat /data/log\n"), modules)
	if err != nil {
		panic(err)
	}
	var record struct{ Test, Token string }
	if err := json.Unmarshal(data, &record); err != nil {
		panic(err)
	}
	fmt.Println(record.Test, record.Token == token)
	// Output: TestRead true
}

func TestReplayManifest(t *testing.T) {
	token := fuzztape.Machine[int]{Init: func(*fuzztape.T) int { return 0 }}.EncodeReplayToken("TestRead", nil)
	modules := []byte(`{"Path":"github.com/tmc/fuzztape","Replace":{"Path":"/private/PRIVATE"}}
	{"Path":"github.com/tmc/go-linux/fuzztapelinux","Version":"v0.1.0"}
	{"Path":"github.com/tmc/go-linux","Version":"v1.2.3"}`)
	f := &Fixture{config: linux.Config{System: linux.SystemConfig{Deterministic: true, Seed: 1<<60 + 7}}}
	cfg := linux.Config{
		Process: linux.ProcessConfig{Env: []string{"PRIVATE=value"}, WorkDir: "/tmp"},
		Mounts:  []linux.Mount{{Path: "/data", FS: NewFS()}},
	}
	data, err := f.ReplayManifest(token, cfg, []byte("abc"), modules)
	if err != nil {
		t.Fatal(err)
	}
	var m replayManifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("recipeSHA256")) || m.Test != "TestRead" || m.Token != token || !m.Deterministic || m.Seed != f.config.System.Seed ||
		m.WorkDir != "/tmp" || len(m.Mounts) != 1 || m.Mounts[0] != "/data" ||
		bytes.Contains(data, []byte("PRIVATE")) ||
		m.Program != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" ||
		m.Modules["github.com/tmc/go-linux"] != "v1.2.3" ||
		m.Modules["github.com/tmc/go-linux/fuzztapelinux"] != "v0.1.0" ||
		m.Modules["github.com/tmc/fuzztape"] != "local" {
		t.Fatalf("unexpected manifest: %s", data)
	}
	if _, err := f.ReplayManifest("bad", cfg, []byte("abc"), modules); err == nil {
		t.Error("accepted invalid token")
	}
	if _, err := f.ReplayManifest(token, cfg, nil, modules); err == nil {
		t.Error("accepted empty program")
	}
	for _, bad := range []string{"", "{}", "{"} {
		if _, err := f.ReplayManifest(token, cfg, []byte("abc"), []byte(bad)); err == nil {
			t.Errorf("accepted modules %q", bad)
		}
	}
}

func TestPairReplayManifest(t *testing.T) {
	f := &Fixture{config: linux.Config{System: linux.SystemConfig{Deterministic: true, Seed: 123}, Process: linux.ProcessConfig{User: "setup"}}}
	cfg := linux.Config{System: linux.SystemConfig{Deterministic: true, Seed: 42}, Process: linux.ProcessConfig{User: "reader", WorkDir: "/tmp", Env: []string{"PRIVATE=123"}}}
	modules := []byte(`{"Path":"github.com/tmc/fuzztape","Version":"v0.5.0"}{"Path":"github.com/tmc/go-linux","Version":"v0.1.1"}`)
	token := fuzztape.Machine[int]{Init: func(*fuzztape.T) int { return 0 }}.EncodeReplayToken("TestPair", nil)
	programs := [2][]byte{[]byte("left"), []byte("right")}
	f.recipe = sha256.Sum256([]byte("recipe"))
	digest := sha256.Sum256([]byte("tree"))
	data, err := f.PairReplayManifest(token, cfg, programs, digest, modules)
	if err != nil {
		t.Fatal(err)
	}
	var m replayManifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.Recipe != fmt.Sprintf("%x", f.recipe) || m.Setup.Seed != 123 || m.Seed != 42 || m.Setup.User != "setup" || m.User != "reader" || m.WorkDir != "/tmp" ||
		m.Fixture != fmt.Sprintf("%x", digest) || len(m.Programs) != 2 || m.Program != "" || bytes.Contains(data, []byte("PRIVATE")) {
		t.Fatalf("manifest: %s", data)
	}
	for i, program := range programs {
		if m.Programs[i] != fmt.Sprintf("%x", sha256.Sum256(program)) {
			t.Errorf("wrong program %d", i)
		}
		bad := programs
		bad[i] = nil
		if _, err := f.PairReplayManifest(token, cfg, bad, digest, modules); err == nil {
			t.Errorf("accepted empty program %d", i)
		}
	}
	if _, err := f.PairReplayManifest(token, cfg, programs, [32]byte{}, modules); err == nil {
		t.Error("accepted missing fixture digest")
	}
}

func ExampleFixture_PairReplayManifest() {
	ctx := context.Background()
	f, err := NewFixture(ctx, linux.Config{}, nil)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	modules, err := replayModules(ctx)
	if err != nil {
		panic(err)
	}
	m := fuzztape.Machine[int]{Init: func(*fuzztape.T) int { return 0 }}
	token := m.EncodeReplayToken("TestPair", nil)
	programs := [2][]byte{[]byte("echo hello"), []byte("printf 'hello\\n'")}
	tree := sha256.Sum256([]byte("empty tree"))
	data, err := f.PairReplayManifest(token, linux.Config{}, programs, tree, modules)
	if err != nil {
		panic(err)
	}
	var record struct {
		Programs []string `json:"programsSHA256"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		panic(err)
	}
	fmt.Println(len(record.Programs))
	// Output: 2
}

func ExampleNewRecipeFixture() {
	digest := sha256.Sum256([]byte("guest-exec true\n"))
	f, err := NewRecipeFixture(context.Background(), Config{}, digest, func(ctx context.Context, m *linux.Machine) error {
		r, err := m.Exec(ctx, "true")
		if err == nil && r.ExitCode != 0 {
			return fmt.Errorf("true exited %d", r.ExitCode)
		}
		return err
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	fmt.Println(f.Snapshot() != nil)
	// Output: true
}
