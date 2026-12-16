package compose_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/compose/dockertest"
)

func TestStartStreams(t *testing.T) {
	for _, tc := range []struct {
		name           string
		json           bool
		stdout, stderr string
	}{
		{"text", false, "progress\n", "warning\n"},
		{"json", true, "", "progress\nwarning\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viper.Set("json", tc.json)
			t.Cleanup(viper.Reset)
			e := newEnv(t)
			p := e.prepare("redis", nil)
			var stdout, stderr bytes.Buffer
			e.engine.Stdout, e.engine.Stderr = &stdout, &stderr
			e.fake.On("start").Returns("progress\n").Fails("warning\n")
			if err := e.engine.Start(p); !errors.Is(err, dockertest.ErrExit) {
				t.Fatalf("Start: %v", err)
			}
			if stdout.String() != tc.stdout || stderr.String() != tc.stderr {
				t.Errorf("stdout=%q, stderr=%q, want %q and %q", stdout.String(), stderr.String(), tc.stdout, tc.stderr)
			}
		})
	}
}

func TestLogsStreamsJSON(t *testing.T) {
	viper.Set("json", true)
	t.Cleanup(viper.Reset)
	e := newEnv(t)
	p := e.prepare("redis", nil)
	failure := "docker " + strings.Join(p.Args("logs"), " ") + ": exit status 1"
	for _, tc := range []struct {
		name, diagnostic, wantError string
	}{
		{"success", "", ""},
		{"daemon", daemonDown, compose.ErrDaemonNotRunning.Error()},
		{"old compose", "unknown flag: --timestamps", failure + " (" + compose.ComposeVersionHint + ")"},
		{"ordinary", "permission denied", failure},
		{"marker beyond cap", strings.Repeat("x", 4096) + daemonDown, failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			e.engine.Stdout, e.engine.Stderr = &stdout, &stderr
			stub := e.fake.On("logs").Returns("log line\n").Times(1)
			if tc.diagnostic != "" {
				stub.Fails(tc.diagnostic)
			}
			err := e.engine.Logs(p, compose.LogsOptions{Tail: -1})
			if stdout.String() != "log line\n" || stderr.String() != tc.diagnostic {
				t.Errorf("stdout=%q, stderr length=%d, want log line and full diagnostic (%d bytes)", stdout.String(), stderr.Len(), len(tc.diagnostic))
			}
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantError {
				t.Fatalf("Logs: got %v, want %q", err, tc.wantError)
			}
			cause := dockertest.ErrExit
			if tc.diagnostic == daemonDown {
				cause = compose.ErrDaemonNotRunning
			}
			if !errors.Is(err, cause) {
				t.Errorf("Logs: %v does not wrap %v", err, cause)
			}
		})
	}
}

func TestExecStreamsJSON(t *testing.T) {
	viper.Set("json", true)
	t.Cleanup(viper.Reset)
	e := newEnv(t)
	p := e.prepare("redis", nil)
	stdin := strings.NewReader("ping\n")
	var stdout, stderr bytes.Buffer
	e.engine.Stdin, e.engine.Stdout, e.engine.Stderr = stdin, &stdout, &stderr
	e.fake.On("exec").Do(func(inv compose.Invocation) {
		if inv.Stdin != stdin || inv.Stdout != &stdout || inv.Stderr != &stderr {
			t.Error("exec did not pass through the interactive streams")
		}
	}).Fails(daemonDown)
	if err := e.engine.Exec(p, "redis", []string{"redis-cli"}, true); err != dockertest.ErrExit {
		t.Fatalf("Exec: got %v, want original runner error", err)
	}
}
