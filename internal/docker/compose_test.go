package docker

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/config"
)

func TestComposeUpArgs(t *testing.T) {
	tests := []struct {
		name string
		opts ComposeUpOptions
		want []string
	}{
		{"default", ComposeUpOptions{}, []string{"up", "--detach", "--remove-orphans"}},
		{"build recreate", ComposeUpOptions{Build: true, Recreate: true}, []string{"up", "--detach", "--remove-orphans", "--build", "--force-recreate"}},
		{"no start", ComposeUpOptions{NoStart: true}, []string{"create", "--remove-orphans"}},
		{"no start build recreate", ComposeUpOptions{NoStart: true, Build: true, Recreate: true}, []string{"create", "--remove-orphans", "--build", "--force-recreate"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := composeUpArgs(tt.opts); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("composeUpArgs(%+v) = %v, want %v", tt.opts, got, tt.want)
			}
		})
	}
}

func TestComposeLogsArgs(t *testing.T) {
	tests := []struct {
		name string
		opts LogsOptions
		want []string
	}{
		{"tail only", LogsOptions{Tail: 100}, []string{"logs", "--tail", "100"}},
		{"all", LogsOptions{Tail: 5, Follow: true, Timestamps: true}, []string{"logs", "--tail", "5", "--follow", "--timestamps"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := composeLogsArgs(tt.opts); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("composeLogsArgs(%+v) = %v, want %v", tt.opts, got, tt.want)
			}
		})
	}
}

func writeComposeFile(t *testing.T, dir, service string) string {
	t.Helper()
	svcDir := filepath.Join(dir, service)
	if err := os.MkdirAll(svcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(svcDir, "docker-compose.yml")
	if err := os.WriteFile(file, []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestResolveComposePathUsesConfigDir(t *testing.T) {
	cfgDir := t.TempDir()
	want := writeComposeFile(t, cfgDir, "myapp")

	for _, rel := range []string{"./myapp/docker-compose.yml", "./myapp", "myapp"} {
		got, err := resolveComposePath(config.V1Service{Name: "myapp", Compose: rel}, cfgDir)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", rel, err)
		}
		if got != want {
			t.Fatalf("%s: got %q, want %q", rel, got, want)
		}
	}
}

func TestResolveComposePathAbsoluteIgnoresConfigDir(t *testing.T) {
	want := writeComposeFile(t, t.TempDir(), "myapp")

	got, err := resolveComposePath(config.V1Service{Name: "myapp", Compose: want}, t.TempDir())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveComposePathEmptyConfigDirFallsBackToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	want := writeComposeFile(t, filepath.Join(home, ".config", "sda"), "myapp")

	got, err := resolveComposePath(config.V1Service{Name: "myapp", Compose: "./myapp"}, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestComposeArgsResolvesAgainstCfgDir(t *testing.T) {
	cfgDir := t.TempDir()
	want := writeComposeFile(t, cfgDir, "myapp")
	d := &Api{cfg: &config.Config{Dir: cfgDir}}

	args, err := d.composeArgs(config.V1Service{Name: "myapp", Compose: "./myapp"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.Join(args, " "); got != "compose -f "+want+" -p myapp" {
		t.Fatalf("composeArgs = %q", got)
	}
}

func TestResolveComposePathFolderMustMatchService(t *testing.T) {
	cfgDir := t.TempDir()
	writeComposeFile(t, cfgDir, "other")

	_, err := resolveComposePath(config.V1Service{Name: "myapp", Compose: "./other"}, cfgDir)
	if err == nil || !strings.Contains(err.Error(), "must match service name") {
		t.Fatalf("expected folder mismatch error, got %v", err)
	}
}
