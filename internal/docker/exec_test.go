package docker

import (
	"errors"
	"strings"
	"testing"
)

func TestFormatExecError_DaemonNotRunning(t *testing.T) {
	cases := map[string]string{
		"windows npipe (docker 27+)": "failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: The system cannot find the file specified.",
		"unix socket":                "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?",
		"docker desktop legacy":      "error during connect: this error may indicate that the docker daemon is not running: Get \"http://%2F%2F.%2Fpipe%2Fdocker_engine/v1.24/containers/json\": open //./pipe/docker_engine: The system cannot find the file specified.",
	}
	for name, stderr := range cases {
		t.Run(name, func(t *testing.T) {
			err := formatExecError([]string{"ps", "--all"}, stderr, errors.New("exit status 1"))
			if !errors.Is(err, ErrDaemonNotRunning) {
				t.Fatalf("expected ErrDaemonNotRunning, got %v", err)
			}
			if strings.Contains(err.Error(), "npipe") || strings.Contains(err.Error(), "docker ps") {
				t.Errorf("error should be concise, got %q", err.Error())
			}
		})
	}
}

func TestFormatExecError_OtherErrorsKeepStderr(t *testing.T) {
	err := formatExecError([]string{"start", "sda-x"}, "Error response from daemon: No such container: sda-x\n", errors.New("exit status 1"))
	if errors.Is(err, ErrDaemonNotRunning) {
		t.Fatal("unrelated error classified as daemon not running")
	}
	want := "docker start sda-x: Error response from daemon: No such container: sda-x"
	if err.Error() != want {
		t.Errorf("got %q, want %q", err.Error(), want)
	}
}

func TestClassifyStreamedError(t *testing.T) {
	exit := errors.New("exit status 1")
	if err := classifyStreamedError([]string{"pull", "x"}, "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?", exit); !errors.Is(err, ErrDaemonNotRunning) {
		t.Errorf("expected ErrDaemonNotRunning, got %v", err)
	}
	err := classifyStreamedError([]string{"pull", "x"}, "manifest unknown", exit)
	if errors.Is(err, ErrDaemonNotRunning) || err.Error() != "docker pull x: exit status 1" {
		t.Errorf("unexpected error %q", err)
	}
}

func TestHeadBuffer_Caps(t *testing.T) {
	h := &headBuffer{limit: 5}
	n, err := h.Write([]byte("abc"))
	if n != 3 || err != nil {
		t.Fatalf("write 1: n=%d err=%v", n, err)
	}
	n, err = h.Write([]byte("defgh"))
	if n != 5 || err != nil {
		t.Fatalf("write 2 must report full length: n=%d err=%v", n, err)
	}
	h.Write([]byte("ijk"))
	if got := h.buf.String(); got != "abcde" {
		t.Errorf("got %q, want %q", got, "abcde")
	}
}
