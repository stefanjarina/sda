package docker

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/stefanjarina/sda/internal/utils"
)

// ErrDaemonNotRunning is returned (wrapped) by every docker invocation that
// failed because the Docker CLI could not reach the daemon. Callers can test
// for it with errors.Is.
var ErrDaemonNotRunning = errors.New("Docker is not running. Start Docker and try again")

// daemonDownMarkers are lowercase fragments of the messages the Docker CLI
// prints when it cannot reach the daemon (unix socket, Windows named pipe,
// Docker Desktop and remote DOCKER_HOST variants).
var daemonDownMarkers = []string{
	"cannot connect to the docker daemon",
	"failed to connect to the docker api",
	"is the docker daemon running",
	"docker daemon is not running",
	"error during connect",
}

// isDaemonDown reports whether docker's stderr output says the daemon is
// unreachable.
func isDaemonDown(stderr string) bool {
	s := strings.ToLower(stderr)
	for _, m := range daemonDownMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// stderrHeadLimit caps how much of a streamed command's stderr is kept for
// error classification. Daemon connection errors are printed immediately, so
// the head of the stream is enough, and the cap keeps `logs --follow` bounded.
const stderrHeadLimit = 4096

// headBuffer keeps the first limit bytes written to it and discards the rest,
// while always reporting a full write so it never breaks an io.MultiWriter.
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

// capture runs `docker <args...>` and returns its trimmed stdout. If the
// command fails, the error includes any output written to stderr.
func (d *Api) capture(args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	if err := d.exec(Invocation{Args: args, Stdout: &stdout, Stderr: &stderr}); err != nil {
		return "", formatExecError(args, stderr.String(), err)
	}

	return strings.TrimSpace(stdout.String()), nil
}

// run runs `docker <args...>` with stdout/stderr attached to sda's own, so
// Docker's native progress output (image pulls, compose) is shown live.
func (d *Api) run(args ...string) error {
	var stdout io.Writer = os.Stdout
	if utils.JSONMode() {
		stdout = os.Stderr
	}
	head := &headBuffer{limit: stderrHeadLimit}
	inv := Invocation{Args: args, Stdout: stdout, Stderr: io.MultiWriter(os.Stderr, head)}

	if err := d.exec(inv); err != nil {
		return classifyStreamedError(args, head.buf.String(), err)
	}

	return nil
}

// runInteractive is run with stdin also attached, for interactive commands
// such as `docker exec -it`. Stderr stays the real terminal so docker's TTY
// handling is unaffected.
func (d *Api) runInteractive(args ...string) error {
	inv := Invocation{Args: args, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	if err := d.exec(inv); err != nil {
		return formatExecError(args, "", err)
	}

	return nil
}

// ExitCode returns the exit status of a docker process that ran but exited
// non-zero (e.g. the command run by `docker exec`); ok is false for any
// other error.
func ExitCode(err error) (code int, ok bool) {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), true
	}
	return 0, false
}

// classifyStreamedError is formatExecError for commands whose stderr was
// already shown to the user: the output is used only to detect a daemon
// that is down, never repeated in the error text.
func classifyStreamedError(args []string, stderr string, err error) error {
	if isDaemonDown(stderr) {
		return ErrDaemonNotRunning
	}
	return formatExecError(args, "", err)
}

func formatExecError(args []string, stderr string, err error) error {
	if isDaemonDown(stderr) {
		return ErrDaemonNotRunning
	}
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return fmt.Errorf("docker %s: %w", strings.Join(args, " "), err)
	}
	return fmt.Errorf("docker %s: %s", strings.Join(args, " "), stderr)
}
