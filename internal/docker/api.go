package docker

import (
	"fmt"
	"os/exec"

	"github.com/stefanjarina/sda/internal/config"
)

type Api struct {
	path   string
	cfg    *config.Config
	runner Runner
}

// New returns an Api that runs the docker binary found on PATH.
func New(cfg *config.Config) (*Api, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is required")
	}
	path, err := exec.LookPath("docker")
	if err != nil {
		return nil, fmt.Errorf("Docker CLI not found in PATH. Install Docker: https://docs.docker.com/get-docker/")
	}
	return &Api{path: path, cfg: cfg, runner: ExecRunner{}}, nil
}

// NewWithRunner returns an Api that sends every docker invocation to runner
// instead of looking up and executing the real binary. It is meant for tests.
func NewWithRunner(cfg *config.Config, runner Runner) (*Api, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is required")
	}
	if runner == nil {
		return nil, fmt.Errorf("runner is required")
	}
	return &Api{path: "docker", cfg: cfg, runner: runner}, nil
}

func (d *Api) exec(inv Invocation) error {
	r := d.runner
	if r == nil {
		r = ExecRunner{}
	}
	return r.Run(d.path, inv)
}
