package linuxtest

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"runtime"

	"github.com/tmc/fuzztape"
)

type replayManifest struct {
	Test     string        `json:"test"`
	Token    string        `json:"token"`
	Program  string        `json:"programSHA256,omitempty"`
	Programs []string      `json:"programsSHA256,omitempty"`
	Fixture  string        `json:"fixtureSHA256,omitempty"`
	Recipe   string        `json:"recipeSHA256,omitempty"`
	Setup    guestSettings `json:"setup"`
	guestSettings
	Go      string            `json:"go"`
	Host    string            `json:"host"`
	Modules map[string]string `json:"modules"`
}

type guestSettings struct {
	Deterministic bool     `json:"deterministic"`
	Seed          int64    `json:"seed,string"`
	CustomClock   bool     `json:"customClock"`
	CustomRand    bool     `json:"customRand"`
	User          string   `json:"user"`
	WorkDir       string   `json:"workDir"`
	Mounts        []string `json:"mounts,omitempty"`
}

func settings(c Config) guestSettings {
	s := guestSettings{
		Deterministic: c.System.Deterministic, Seed: c.System.Seed,
		CustomClock: c.System.Clock != nil, CustomRand: c.System.Rand != nil,
		User: c.Process.User, WorkDir: c.Process.WorkDir,
	}
	for _, m := range c.Mounts {
		s.Mounts = append(s.Mounts, m.Path)
	}
	return s
}

// ReplayManifest returns an indented JSON record of a fuzztape replay token,
// the SHA-256 of the guest program or script, and selected restore settings.
// Pass the token for the minimized input and the exact bytes installed in
// the guest. The token contains the tape. Treat it as test data.
//
// The manifest records guest mount paths and omits file contents and environment
// variables. Recreate the fixture, callbacks and external state in the test.
// Pass the output of go list -m -json for the modules used to build the
// test, including github.com/tmc/fuzztape and github.com/tmc/go-linux.
// Local replacements are marked local without recording host paths.
func (f *Fixture) ReplayManifest(token string, config Config, program, modules []byte) ([]byte, error) {
	if len(program) == 0 {
		return nil, fmt.Errorf("linuxtest: empty guest program")
	}
	m, err := f.manifest(token, config, modules)
	if err != nil {
		return nil, err
	}
	m.Program = fmt.Sprintf("%x", sha256.Sum256(program))
	return json.MarshalIndent(m, "", "  ")
}

// PairReplayManifest is like [Fixture.ReplayManifest] for two programs.
// Programs are in left, right order. Pass the SHA-256 of the input tree,
// such as the digest returned by guestfs.Plan.SHA256.
func (f *Fixture) PairReplayManifest(token string, config Config, programs [2][]byte, fixture [sha256.Size]byte, modules []byte) ([]byte, error) {
	if fixture == [sha256.Size]byte{} {
		return nil, fmt.Errorf("linuxtest: missing fixture digest")
	}
	m, err := f.manifest(token, config, modules)
	if err != nil {
		return nil, err
	}
	for i, program := range programs {
		if len(program) == 0 {
			return nil, fmt.Errorf("linuxtest: empty %s program", [2]string{"left", "right"}[i])
		}
		m.Programs = append(m.Programs, fmt.Sprintf("%x", sha256.Sum256(program)))
	}
	m.Fixture = fmt.Sprintf("%x", fixture)
	return json.MarshalIndent(m, "", "  ")
}

func (f *Fixture) manifest(token string, config Config, modules []byte) (*replayManifest, error) {
	test, _, err := fuzztape.DecodeReplayToken(token)
	if err != nil {
		return nil, fmt.Errorf("linuxtest: replay token: %w", err)
	}
	m := &replayManifest{
		Test: test, Token: token,
		Setup:         settings(f.config),
		guestSettings: settings(f.restoreConfig(config)),
		Go:            runtime.Version(), Host: runtime.GOOS + "/" + runtime.GOARCH,
		Modules: make(map[string]string),
	}
	if f.recipe != ([sha256.Size]byte{}) {
		m.Recipe = fmt.Sprintf("%x", f.recipe)
	}
	// Test binaries may omit dependencies from runtime/debug.ReadBuildInfo.
	dec := json.NewDecoder(bytes.NewReader(modules))
	type module struct {
		Path, Version string
		Replace       *module
	}
	for {
		var mod module
		if err := dec.Decode(&mod); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("linuxtest: decode module list: %w", err)
		}
		switch mod.Path {
		case "github.com/tmc/fuzztape-linux", "github.com/tmc/fuzztape", "github.com/tmc/go-linux",
			"github.com/tmc/go-linux/fuzztapelinux", "github.com/goccy/linuxwasm2go":
			version := mod.Version
			if r := mod.Replace; r != nil {
				version = ""
				if r.Version != "" {
					version = r.Path + "@" + r.Version
				}
			}
			if version == "" {
				version = "local"
			}
			m.Modules[mod.Path] = version
		}
	}
	for _, path := range []string{"github.com/tmc/fuzztape", "github.com/tmc/go-linux"} {
		if m.Modules[path] == "" {
			return nil, fmt.Errorf("linuxtest: missing module %s", path)
		}
	}
	return m, nil
}
