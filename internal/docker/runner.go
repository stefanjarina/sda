package docker

import (
	"io"
	"os/exec"
)

// Invocation is one run of the docker binary: its arguments (without the
// binary itself) and the streams to attach. A nil stream is not attached
// (os/exec semantics: stdin reads from the null device, output is dropped).
type Invocation struct {
	Args   []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Runner runs the docker binary at path. It returns a non-nil error when the
// process could not be started or exited unsuccessfully. Api uses ExecRunner
// by default; tests substitute a fake to script docker's output without a
// live daemon.
type Runner interface {
	Run(path string, inv Invocation) error
}

// ExecRunner runs commands with os/exec.
type ExecRunner struct{}

func (ExecRunner) Run(path string, inv Invocation) error {
	cmd := exec.Command(path, inv.Args...)
	cmd.Stdin = inv.Stdin
	cmd.Stdout = inv.Stdout
	cmd.Stderr = inv.Stderr
	return cmd.Run()
}
