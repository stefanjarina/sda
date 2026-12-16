package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// writeFiles writes files (slash-separated paths relative to root).
func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"services/postgres/compose.yaml":           "services: {postgres: {}}\n",
		"services/postgres/sda.yaml":               "name: PostgreSQL\ncategory: sql\nfoo: 1\n",
		"services/postgres/override.env":           "SDA_PORT_5432=5433\n",
		"services/postgres/compose.override.yml":   "services: {}\n",
		"services/myapp/docker-compose.yml":        "services: {app: {}}\n",
		"services/both/compose.yml":                "services: {}\n",
		"services/both/docker-compose.yaml":        "services: {}\n",
		"services/broken/compose.yaml":             "services: {}\n",
		"services/broken/sda.yaml":                 "name: [\n",
		"services/nocompose/README.md":             "hi\n",
		"services/Bad Name/compose.yaml":           "services: {}\n",
		"services/ls/compose.yaml":                 "services: {}\n",
		"services/.git/compose.yaml":               "services: {}\n",
		"services/stray.txt":                       "not a folder\n",
		"services/postgres/volumes/init/init.sql":  "select 1;\n",
		"services/myapp/compose.override.yaml.bak": "ignored\n",
	})

	services, warnings, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, s := range services {
		names = append(names, s.Name)
	}
	if want := []string{"both", "broken", "myapp", "postgres"}; !slices.Equal(names, want) {
		t.Errorf("services = %v, want %v", names, want)
	}

	byName := map[string]Service{}
	for _, s := range services {
		byName[s.Name] = s
	}

	pg := byName["postgres"]
	svcDir := filepath.Join(dir, "services", "postgres")
	if pg.Dir != svcDir || pg.ComposeFile != filepath.Join(svcDir, "compose.yaml") ||
		pg.OverrideFile != filepath.Join(svcDir, "compose.override.yml") ||
		pg.OverrideEnvFile != filepath.Join(svcDir, "override.env") {
		t.Errorf("postgres paths: %+v", pg)
	}
	if !pg.HasMeta || pg.MetaErr != nil || pg.Meta.Name != "PostgreSQL" || !slices.Equal(pg.MetaUnknownKeys, []string{"foo"}) {
		t.Errorf("postgres meta: %+v", pg)
	}

	app := byName["myapp"]
	if filepath.Base(app.ComposeFile) != "docker-compose.yml" || app.OverrideFile != "" {
		t.Errorf("myapp files: compose %q override %q", app.ComposeFile, app.OverrideFile)
	}
	if app.HasMeta || app.Meta.Name != "myapp" {
		t.Errorf("myapp without sda.yaml: %+v", app)
	}

	if got := filepath.Base(byName["both"].ComposeFile); got != "compose.yml" {
		t.Errorf("search order: picked %s, want compose.yml", got)
	}

	if b := byName["broken"]; b.MetaErr == nil || b.Meta.Name != "broken" {
		t.Errorf("broken sda.yaml: MetaErr %v, Meta %+v", b.MetaErr, b.Meta)
	}

	kinds := map[string]WarningKind{}
	for _, w := range warnings {
		kinds[w.Name] = w.Kind
		if w.String() == "" {
			t.Errorf("warning for %s has no message", w.Name)
		}
	}
	want := map[string]WarningKind{"Bad Name": WarnInvalidName, "ls": WarnReservedName, "nocompose": WarnNoComposeFile}
	if len(kinds) != len(want) {
		t.Errorf("warnings = %v, want %v", warnings, want)
	}
	for name, kind := range want {
		if got, ok := kinds[name]; !ok || got != kind {
			t.Errorf("warning for %q = %v (present %v), want %v", name, got, ok, kind)
		}
	}
}

func TestDiscoverWithoutServicesDir(t *testing.T) {
	services, warnings, err := Discover(t.TempDir())
	if err != nil || len(services) != 0 || len(warnings) != 0 {
		t.Errorf("got %v %v %v, want nothing", services, warnings, err)
	}
}

func TestDiscoverErrorsAndIgnoresComposeDir(t *testing.T) {
	// Non-ErrNotExist error when services/ is a regular file.
	fileDir := t.TempDir()
	writeFiles(t, fileDir, map[string]string{ServicesDirName: "not a directory\n"})
	if _, _, err := Discover(fileDir); err == nil {
		t.Error("Discover succeeded although services/ is a regular file")
	}

	// A directory named compose.yaml is ignored: alone it warns WarnNoComposeFile,
	// and next to a regular compose.yml it falls through to compose.yml.
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(ServiceDir(dir, "onlydir"), "compose.yaml"), 0755))
	must(t, os.MkdirAll(filepath.Join(ServiceDir(dir, "fallback"), "compose.yaml"), 0755))
	writeFiles(t, dir, map[string]string{
		"services/fallback/compose.yml": "services: {app: {}}\n",
	})

	services, warnings, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(services) != 1 || services[0].Name != "fallback" || filepath.Base(services[0].ComposeFile) != "compose.yml" {
		t.Errorf("services = %+v, want fallback with compose.yml", services)
	}
	if len(warnings) != 1 || warnings[0].Name != "onlydir" || warnings[0].Kind != WarnNoComposeFile {
		t.Errorf("warnings = %+v, want WarnNoComposeFile for onlydir", warnings)
	}
}

func TestDiscoverFollowsSymlinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "elsewhere")
	writeFiles(t, target, map[string]string{"compose.yaml": "services: {}\n"})
	if err := os.MkdirAll(ServicesDir(dir), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, ServiceDir(dir, "linked")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks need developer mode on Windows: %v", err)
		}
		t.Fatal(err)
	}
	services, _, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(services) != 1 || services[0].Name != "linked" {
		t.Errorf("services = %+v, want the linked folder", services)
	}
}

func TestLoadService(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"services/redis/compose.yaml": "services: {}\n",
		"services/empty/.keep":        "",
	})
	if s, ok := LoadService(dir, "redis"); !ok || s.Name != "redis" {
		t.Errorf("LoadService(redis) = %+v, %v", s, ok)
	}
	for _, name := range []string{"empty", "missing"} {
		if _, ok := LoadService(dir, name); ok {
			t.Errorf("LoadService(%s) ok", name)
		}
	}
}

func TestIsLocalFile(t *testing.T) {
	for _, f := range []string{"override.env", "compose.override.yaml", "compose.override.yml"} {
		if !IsLocalFile(f) {
			t.Errorf("IsLocalFile(%q) = false", f)
		}
	}
	for _, f := range []string{"compose.yaml", ".env", "sda.yaml", "sub/override.env"} {
		if IsLocalFile(f) {
			t.Errorf("IsLocalFile(%q) = true", f)
		}
	}
}
