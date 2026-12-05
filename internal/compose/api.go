// Package compose drives `docker compose` for sda v2: every lifecycle
// operation of a service is a compose invocation built from its folder
// (see spec/02-compose-engine.md). Every process goes through the Runner
// seam, so tests use dockertest.FakeRunner.
package compose

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/stefanjarina/sda/internal/config"
)

// Engine runs docker / docker compose for one config directory.
type Engine struct {
	path   string
	global *config.Global
	runner Runner

	// CacheDir holds the generated overrides: <CacheDir>/<project>/sda.compose.yaml.
	CacheDir string
	// Environ returns the process environment compose inherits (os.Environ).
	Environ func() []string
	// HostPortInUse probes for a non-docker listener on a host port. Nil
	// skips the probe: NewWithRunner leaves it nil so tests do not depend on
	// the machine.
	HostPortInUse func(ip string, port int) bool
	// FreePort asks the OS for a free TCP port (the random strategy).
	FreePort func() (int, error)
	// DockerIsLocal reports whether published ports land on this machine.
	DockerIsLocal func() bool

	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// New returns an Engine that runs the docker binary found on PATH.
func New(global *config.Global) (*Engine, error) {
	if global == nil {
		return nil, fmt.Errorf("config is required")
	}
	path, err := exec.LookPath("docker")
	if err != nil {
		return nil, fmt.Errorf("Docker CLI not found in PATH. Install Docker: https://docs.docker.com/get-docker/")
	}
	e := newEngine(global, path, ExecRunner{})
	e.CacheDir = defaultCacheDir(global.Dir)
	if dockerIsLocal() {
		e.HostPortInUse = probeHostPort
	}
	return e, nil
}

// NewWithRunner returns an Engine that sends every docker invocation to
// runner. Meant for tests: the cache dir is under the config dir, the
// environment is empty, the host is never probed, FreePort hands out
// 49152, 49153, ... without opening a socket, and streams are discarded (set
// Stdout/Stderr to capture them).
func NewWithRunner(global *config.Global, runner Runner) (*Engine, error) {
	if global == nil {
		return nil, fmt.Errorf("config is required")
	}
	if runner == nil {
		return nil, fmt.Errorf("runner is required")
	}
	e := newEngine(global, "docker", runner)
	e.CacheDir = filepath.Join(global.Dir, ".cache", "sda")
	e.Environ = func() []string { return nil }
	e.DockerIsLocal = func() bool { return true }
	next := 49152
	e.FreePort = func() (int, error) {
		next++
		return next - 1, nil
	}
	e.Stdin = strings.NewReader("")
	e.Stdout = io.Discard
	e.Stderr = io.Discard
	return e, nil
}

func newEngine(global *config.Global, path string, runner Runner) *Engine {
	return &Engine{
		path:          path,
		global:        global,
		runner:        runner,
		Environ:       os.Environ,
		FreePort:      freePort,
		DockerIsLocal: dockerIsLocal,
		Stdin:         os.Stdin,
		Stdout:        os.Stdout,
		Stderr:        os.Stderr,
	}
}

// Global returns the global config the engine was built with.
func (e *Engine) Global() *config.Global {
	return e.global
}

// defaultCacheDir is <os.UserCacheDir()>/sda, or <configDir>/.cache/sda.
func defaultCacheDir(configDir string) string {
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "sda")
	}
	return filepath.Join(configDir, ".cache", "sda")
}

func (e *Engine) exec(inv Invocation) error {
	return e.runner.Run(e.path, inv)
}
