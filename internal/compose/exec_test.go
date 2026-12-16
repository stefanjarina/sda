package compose

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestHeadBuffer(t *testing.T) {
	for name, chunks := range map[string][]string{
		"oversized":  {strings.Repeat("x", 4097), "after"},
		"straddling": {strings.Repeat("x", 4094), "abcd", "after"},
	} {
		t.Run(name, func(t *testing.T) {
			h := headBuffer{limit: stderrHeadLimit}
			for _, chunk := range chunks {
				if n, err := h.Write([]byte(chunk)); n != len(chunk) || err != nil {
					t.Fatalf("Write = %d, %v, want %d, nil", n, err, len(chunk))
				}
			}
			if h.buf.String() != strings.Join(chunks, "")[:4096] {
				t.Errorf("expected first 4096 bytes, retained %d bytes", h.buf.Len())
			}
		})
	}
}

func TestFormatExecError(t *testing.T) {
	args := []string{"compose", "config"}
	cause := errors.New("exit status 1")
	for _, stderr := range []string{
		"Cannot connect to the Docker daemon at unix:///var/run/docker.sock",
		"Failed to connect to the Docker API",
		"Is the Docker daemon running?",
		"Docker daemon is not running",
		"error during connect: connection refused",
	} {
		if err := formatExecError(args, stderr, cause); !errors.Is(err, ErrDaemonNotRunning) {
			t.Errorf("%q: got %v, want daemon error", stderr, err)
		}
	}
	for _, stderr := range []string{
		"Unknown flag: --format",
		"unknown shorthand flag: 'f'",
		"unknown command: compose",
		"'compose' is not a docker command",
	} {
		err := formatExecError(args, stderr, cause)
		want := "docker compose config: " + stderr + " (" + ComposeVersionHint + ")"
		if err.Error() != want || !errors.Is(err, cause) {
			t.Errorf("got %v, want %q wrapping cause", err, want)
		}
	}
	err := formatExecError(args, " \n", cause)
	if err.Error() != "docker compose config: exit status 1" || errors.Unwrap(err) != cause {
		t.Errorf("empty stderr: got %v, want command wrapping cause", err)
	}
}

func TestExitCode(t *testing.T) {
	// Without starting a process, a nil ProcessState reports -1.
	exit := &exec.ExitError{}
	wrapped := formatExecError([]string{"compose", "config"}, "invalid config", exit)
	for _, err := range []error{exit, wrapped} {
		if code, ok := ExitCode(err); !ok || code != -1 {
			t.Errorf("ExitCode(%T) = %d, %t, want -1, true", err, code, ok)
		}
	}
	for _, err := range []error{nil, errors.New("exit status 1")} {
		if code, ok := ExitCode(err); ok || code != 0 {
			t.Errorf("ExitCode(%v) = %d, %t, want 0, false", err, code, ok)
		}
	}
}
