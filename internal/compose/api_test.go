package compose_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
)

func TestNew(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := compose.New(nil); err == nil || err.Error() != "config is required" {
		t.Fatalf("nil config: %v", err)
	}
	g := config.DefaultGlobal()
	g.Dir = dir
	if _, err := compose.New(&g); err == nil || !strings.Contains(err.Error(), "Docker CLI not found in PATH") {
		t.Fatalf("missing docker: %v", err)
	}

	binary := "docker"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, binary), nil, 0755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		host  string
		local bool
	}{
		{"", true},
		{"unix:///var/run/docker.sock", true},
		{"npipe:////./pipe/docker_engine", true},
		{"tcp://remote:2376", false},
		{"ssh://remote", false},
	} {
		t.Setenv("DOCKER_HOST", tc.host)
		e, err := compose.New(&g)
		if err != nil {
			t.Fatal(err)
		}
		if probe := e.HostPortInUse != nil; probe != tc.local || e.DockerIsLocal() != tc.local {
			t.Errorf("DOCKER_HOST=%q: local=%t, probe enabled=%t, want both %t", tc.host, e.DockerIsLocal(), probe, tc.local)
		}
	}
}
