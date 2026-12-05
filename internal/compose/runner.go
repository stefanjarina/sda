package compose

import (
	"io"
	"os/exec"
)

// Invocation is one run of the docker binary: its arguments (without the
// binary itself), its environment and the streams to attach. A nil Env
// inherits sda's environment; a nil stream is not attached (os/exec
// semantics: stdin reads from the null device, output is dropped).
type Invocation struct {
	Args   []string
	Env    []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Runner runs the docker binary at path. It returns a non-nil error when the
// process could not be started or exited unsuccessfully. Engine uses
// ExecRunner by default; tests substitute dockertest.FakeRunner.
type Runner interface {
	Run(path string, inv Invocation) error
}

// ExecRunner runs commands with os/exec. It is the only place sda starts the
// docker binary.
type ExecRunner struct{}

func (ExecRunner) Run(path string, inv Invocation) error {
	cmd := exec.Command(path, inv.Args...)
	cmd.Env = inv.Env
	cmd.Stdin = inv.Stdin
	cmd.Stdout = inv.Stdout
	cmd.Stderr = inv.Stderr
	return cmd.Run()
}
