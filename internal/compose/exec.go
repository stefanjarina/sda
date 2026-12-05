package compose

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/stefanjarina/sda/internal/utils"
)

// ErrDaemonNotRunning is returned (wrapped) by every docker invocation that
// failed because the Docker CLI could not reach the daemon.
var ErrDaemonNotRunning = errors.New("Docker is not running. Start Docker and try again")

// ComposeVersionHint is appended to errors that look like an old Compose.
const ComposeVersionHint = "sda requires Docker Compose 2.21 or newer (docker compose version)"

// daemonDownMarkers are lowercase fragments of the messages the Docker CLI
// prints when it cannot reach the daemon.
var daemonDownMarkers = []string{
	"cannot connect to the docker daemon",
	"failed to connect to the docker api",
	"is the docker daemon running",
	"docker daemon is not running",
	"error during connect",
}

// oldComposeMarkers are fragments of the errors an older Compose prints for
// flags or subcommands sda relies on.
var oldComposeMarkers = []string{
	"unknown flag",
	"unknown shorthand flag",
	"unknown command",
	"is not a docker command",
}

func isDaemonDown(stderr string) bool {
	return containsAny(strings.ToLower(stderr), daemonDownMarkers)
}

func isOldCompose(stderr string) bool {
	return containsAny(strings.ToLower(stderr), oldComposeMarkers)
}

func containsAny(s string, fragments []string) bool {
	for _, f := range fragments {
		if strings.Contains(s, f) {
			return true
		}
	}
	return false
}

// stderrHeadLimit caps how much of a streamed command's stderr is kept for
// error classification (daemon and version errors come first).
const stderrHeadLimit = 4096

// headBuffer keeps the first limit bytes written to it.
type headBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (h *headBuffer) Write(p []byte) (int, error) {
	if room := h.limit - h.buf.Len(); room > 0 {
		if len(p) > room {
			h.buf.Write(p[:room])
		} else {
			h.buf.Write(p)
		}
	}
	return len(p), nil
}

// capture runs docker silently and returns its trimmed stdout. A failure
// includes stderr in the error.
func (e *Engine) capture(env []string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	if err := e.exec(Invocation{Args: args, Env: env, Stdout: &stdout, Stderr: &stderr}); err != nil {
		return "", formatExecError(args, stderr.String(), err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// run runs docker with stdout/stderr attached (stdout goes to stderr in JSON
// mode, so the JSON document stays clean), for Compose's progress output.
func (e *Engine) run(env []string, args ...string) error {
	var stdout io.Writer = e.Stdout
	if utils.JSONMode() {
		stdout = e.Stderr
	}
	head := &headBuffer{limit: stderrHeadLimit}
	inv := Invocation{Args: args, Env: env, Stdout: stdout, Stderr: io.MultiWriter(e.Stderr, head)}
	if err := e.exec(inv); err != nil {
		return classifyStreamedError(args, head.buf.String(), err)
	}
	return nil
}

// runInteractive also attaches stdin (connect, exec, forward --attach).
// Errors keep the process exit status (see ExitCode).
func (e *Engine) runInteractive(env []string, args ...string) error {
	inv := Invocation{Args: args, Env: env, Stdin: e.Stdin, Stdout: e.Stdout, Stderr: e.Stderr}
	return e.exec(inv)
}

// ExitCode returns the exit status of a docker process that ran but exited
// non-zero; ok is false for any other error.
func ExitCode(err error) (code int, ok bool) {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), true
	}
	return 0, false
}

// classifyStreamedError is for commands whose stderr the user already saw:
// it is used only to classify, never repeated.
func classifyStreamedError(args []string, stderr string, err error) error {
	switch {
	case isDaemonDown(stderr):
		return ErrDaemonNotRunning
	case isOldCompose(stderr):
		return fmt.Errorf("docker %s: %w (%s)", strings.Join(args, " "), err, ComposeVersionHint)
	}
	return fmt.Errorf("docker %s: %w", strings.Join(args, " "), err)
}

func formatExecError(args []string, stderr string, err error) error {
	if isDaemonDown(stderr) {
		return ErrDaemonNotRunning
	}
	stderr = strings.TrimSpace(stderr)
	msg := fmt.Sprintf("docker %s", strings.Join(args, " "))
	if stderr == "" {
		msg += ": " + err.Error()
	} else {
		msg += ": " + stderr
	}
	if isOldCompose(stderr) {
		msg += " (" + ComposeVersionHint + ")"
	}
	return &execError{msg: msg, err: err}
}

// execError keeps the underlying error (e.g. *exec.ExitError) for errors.As.
type execError struct {
	msg string
	err error
}

func (e *execError) Error() string { return e.msg }
func (e *execError) Unwrap() error { return e.err }
