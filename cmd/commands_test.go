package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/stefanjarina/sda/internal/config"
)

// --- root / errors -----------------------------------------------------------

func TestFirstRunIsSilent(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(t.TempDir(), "fresh")
	h.cfgPath = filepath.Join(dir, "sda.yaml")
	h.status()
	res := h.run("ls").ok(t)
	if res.stdout != "No services found.\n" {
		t.Errorf("stdout = %q", res.stdout)
	}
	for _, want := range []string{"sda.yaml", "catalog.lock.json", filepath.Join("services", "postgres", "compose.yaml")} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("first run did not write %s", want)
		}
	}
}

func TestUnknownGlobalKeyWarnsInTextModeOnly(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.cfgPath, testGlobal+"portconflict: random\n")
	h.status()
	h.run("ls").expect(t, 0).errContains(t, "unknown keys (typo?): portconflict")
	if res := h.run("ls", "--json").expect(t, 0); res.stderr != "" {
		t.Errorf("JSON mode stderr = %q", res.stderr)
	}
}

func TestUnknownMetaKeyWarnsInTextModeOnly(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.svcFile("postgres", "sda.yaml"), pgMeta+"portconflict: random\n")
	h.stack("postgres", container("postgres", "postgres", "running", ""))
	h.fake.On("sda-postgres", "ps", "--all", "--format", "json").Returns(composePs("postgres", "postgres", "running", "", pub(5432, 5432)))
	h.run("url", "postgres").expect(t, 0).errContains(t, "unknown keys (typo?): portconflict")
	res := h.run("url", "postgres", "--json").ok(t)
	if doc := decodeJSON[urlResult](t, res.stdout); doc.Name != "postgres" {
		t.Errorf("doc = %+v", doc)
	}
}

func TestInvalidGlobalFails(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.cfgPath, "prefix: Bad-\n")
	h.run("ls").expect(t, 1).errContains(t, "prefix 'Bad-' is invalid", "sda config validate")
}

func TestReservedFolderWarns(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.svcFile("ls", "compose.yaml"), redisCompose)
	h.status()
	h.run("ls").expect(t, 0).errContains(t, "reserved")
}

func TestResolveConfigFileDefaultAndRelative(t *testing.T) {
	h := newHarness(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	runRaw := func(args ...string) result {
		t.Helper()
		viper.Reset()
		cfgFile = ""
		app = nil
		var res result
		res.stdout, res.stderr = captureOutput(t, func() {
			res.code = execute(newRootCmd(), args)
		})
		return res
	}

	// Default $HOME/.config/sda/sda.yaml resolution when --config is omitted.
	wantDefault := filepath.Join(home, ".config", "sda", config.GlobalFileName)
	res := runRaw("config", "path").ok(t)
	if strings.TrimSpace(res.stdout) != wantDefault {
		t.Errorf("default config path = %q, want %q", strings.TrimSpace(res.stdout), wantDefault)
	}

	// Relative --config resolves to an absolute path.
	subDir := filepath.Join(h.dir, "sub")
	wantRel := filepath.Join(subDir, "sda.yaml")
	writeFile(t, wantRel, testGlobal)
	t.Chdir(h.dir)
	res = runRaw("config", "path", "--config", filepath.Join("sub", "sda.yaml")).ok(t)
	if strings.TrimSpace(res.stdout) != wantRel {
		t.Errorf("relative config path = %q, want %q", strings.TrimSpace(res.stdout), wantRel)
	}
}

func TestSkippedFoldersSuppressionAndLookupError(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.svcFile("empty", "README"), "not a service\n")
	h.status()
	// WarnNoComposeFile is suppressed during normal commands (stderr stays empty).
	h.run("ls").ok(t)

	// serviceLookupError explains why a skipped folder cannot be used.
	h.run("start", "empty").expect(t, 1).errContains(t,
		"Service folder "+filepath.Join(h.dir, "services", "empty")+" has no compose file",
	)

	writeFile(t, h.svcFile("ls", "compose.yaml"), redisCompose)
	h.run("start", "ls").expect(t, 1).errContains(t,
		"Service folder "+filepath.Join(h.dir, "services", "ls")+" is skipped:",
		"reserved",
	)
}

func TestUnknownServiceSuggests(t *testing.T) {
	h := newHarness(t)
	h.run("start", "postgress").expect(t, 1).errContains(t, "Unknown service 'postgress' (did you mean postgres")
	h.run("start", "zzzzzz").expect(t, 1).errContains(t, "Unknown service 'zzzzzz'")
}

func TestNotInstalledCatalogService(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"start", "qdrant"}, {"stop", "qdrant"}, {"logs", "qdrant"}, {"url", "qdrant"}, {"connect", "qdrant"}, {"exec", "qdrant", "--", "sh"}, {"eject", "qdrant"}} {
		h.run(args...).expect(t, 1).errContains(t, "Service 'qdrant' is not installed (sda ls --catalog; install with sda up qdrant)")
	}
}

func TestUsageErrorHint(t *testing.T) {
	h := newHarness(t)
	h.run("start").expect(t, 1).errContains(t, "Run 'sda start --help' for usage.")
	h.run("create", "postgres").expect(t, 1).errContains(t, "unknown command")
	h.run("list").expect(t, 1).errContains(t, `unknown command "list" for "sda"`, "Run 'sda --help' for usage.")
	h.run("remove", "postgres").expect(t, 1).errContains(t, `unknown command "remove" for "sda"`, "Run 'sda --help' for usage.")
}

func TestJSONErrorDocument(t *testing.T) {
	h := newHarness(t)
	h.run("start", "nope", "--json").jsonError(t, "Unknown service 'nope'")
	// Usage error in --json mode: single {"error": ...} on stdout, no --help hint on stderr.
	h.run("start", "--json").jsonError(t, "accepts 1 arg(s)")
}

func TestHandleErrorCancelledJSON(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Set("json", true)
	var code int
	stdout, stderr := captureOutput(t, func() {
		code = handleError(nil, errCancelled, true)
	})
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	doc := decodeJSON[map[string]any](t, stdout)
	if doc["ok"] != false || doc["message"] != "cancelled" {
		t.Errorf("doc = %v", doc)
	}
}

// --- up ------------------------------------------------------------------------

func TestUpCreatesAndStarts(t *testing.T) {
	h := newHarness(t)
	h.fake.On("network", "inspect").Fails("No such network")
	res := h.run("up", "postgres").ok(t)
	if want := "Service 'postgres' created and started\n  db: postgresql://postgres:Default123++@localhost:5432/postgres\n"; res.stdout != want {
		t.Errorf("stdout = %q, want %q", res.stdout, want)
	}
	if !h.fake.Called("network", "create", "sda-net") {
		t.Errorf("shared network not created: %v", h.fake.Commands())
	}
	up := h.fake.CallsWith("sda-postgres", "up")
	if len(up) != 1 {
		t.Fatalf("calls = %v", h.fake.Commands())
	}
	for _, tok := range []string{"--detach", "--remove-orphans", "--wait"} {
		if !slices.Contains(up[0].Args, tok) {
			t.Errorf("up argv lacks %s: %v", tok, up[0].Args)
		}
	}
	if slices.Contains(up[0].Args, "--force-recreate") {
		t.Errorf("--force-recreate on a new stack: %v", up[0].Args)
	}
	if v, _ := up[0].Getenv("SDA_PASSWORD"); v != "Default123++" {
		t.Errorf("SDA_PASSWORD = %q", v)
	}
	if _, err := os.Stat(h.svcFile("postgres", "override.env")); err == nil {
		t.Error("up without flags must not write override.env")
	}
}

func TestUpFlagsPersistAndJSON(t *testing.T) {
	h := newHarness(t)
	// After --port the resolved model publishes 6000.
	h.fake.On("sda-postgres", "config", "--format", "json").Returns(pgModel(6000))
	h.fake.On("sda-postgres", "config", "--format", "json").Returns(pgModel(5432)).Times(1)
	res := h.run("up", "postgres", "--json", "--port", "6000:5432", "-p", "Secret1!", "--version", "17",
		"-e", "FOO=bar", "-n", "other-net", "--no-wait", "--pull").ok(t)
	doc := decodeJSON[upResult](t, res.stdout)
	if !doc.Created || !doc.Started || doc.Installed || len(doc.Recreated) != 0 {
		t.Errorf("doc = %+v", doc)
	}
	if len(doc.Ports) != 1 || doc.Ports[0].Host != 6000 || doc.Ports[0].Remapped {
		t.Errorf("ports = %+v", doc.Ports)
	}
	if len(doc.Endpoints) != 1 || doc.Endpoints[0].URL != "postgresql://postgres:Secret1!@localhost:6000/postgres" {
		t.Errorf("endpoints = %+v", doc.Endpoints)
	}
	env := h.readFile(h.svcFile("postgres", "override.env"))
	for _, want := range []string{config.EnvFileHeader, "SDA_PORT_5432=6000", "SDA_PASSWORD='Secret1!'", "SDA_VERSION=17", "FOO=bar", "SDA_NETWORK=other-net"} {
		if !strings.Contains(env, want) {
			t.Errorf("override.env lacks %q:\n%s", want, env)
		}
	}
	if !h.fake.Called("sda-postgres", "pull") || !h.fake.Called("network", "inspect", "other-net") {
		t.Errorf("calls = %v", h.fake.Commands())
	}
	if up := h.fake.CallsWith("sda-postgres", "up"); len(up) != 1 || slices.Contains(up[0].Args, "--wait") {
		t.Errorf("--no-wait: %v", up)
	}
	// The next command sees the persisted values.
	h.stack("postgres", container("postgres", "postgres", "running", "0.0.0.0:6000->5432/tcp"))
	h.fake.On("sda-postgres", "ps", "--all", "--format", "json").Returns(composePs("postgres", "postgres", "running", "healthy", pub(6000, 5432)))
	h.run("url", "postgres").ok(t).contains(t, "postgresql://postgres:Secret1!@localhost:6000/postgres")
}

func TestUpFlagValidation(t *testing.T) {
	h := newHarness(t)
	h.run("up", "postgres", "--volumes").expect(t, 1).errContains(t, "--volumes requires --recreate")
	h.run("up", "postgres", "--version", "").expect(t, 1).errContains(t, "--version must not be empty")
	h.run("up", "postgres", "--port", "nope").expect(t, 1).errContains(t, "invalid --port")
	h.run("up", "postgres", "-e", "NOEQUALS").expect(t, 1).errContains(t, "invalid --env")
	h.run("up", "postgres", "-n", "-bad").expect(t, 1).errContains(t, "--network")
	h.run("up", "postgres", "--port", "6000:1234").expect(t, 1).errContains(t, "no member of postgres publishes container port 1234")
	h.run("up", "stack", "--port", "9001:9000").expect(t, 1).errContains(t, "fixed port")
	h.run("up", "postgres", "redis").expect(t, 1)
	if h.fake.Called("up") {
		t.Errorf("nothing may start: %v", h.fake.Commands())
	}
}

func TestUpVersionWarning(t *testing.T) {
	h := newHarness(t)
	h.run("up", "redis", "--version", "8").expect(t, 0).errContains(t, "--version has no effect")
}

func TestUpNoStart(t *testing.T) {
	h := newHarness(t)
	res := h.run("up", "postgres", "--no-start").ok(t)
	if res.stdout != "Service 'postgres' created (not started)\n" {
		t.Errorf("stdout = %q", res.stdout)
	}
	if !h.fake.Called("sda-postgres", "create", "--remove-orphans") || h.fake.Called("status=running") {
		t.Errorf("calls = %v", h.fake.Commands())
	}

	h.stack("postgres", container("postgres", "postgres", "running", ""))
	h.run("up", "postgres", "--no-start").expect(t, 1).errContains(t, "Service 'postgres' is running; stop it first or drop --no-start")
}

func TestUpOutcomes(t *testing.T) {
	running := container("postgres", "postgres", "running", "")
	t.Run("up to date", func(t *testing.T) {
		h := newHarness(t)
		h.stack("postgres", running)
		h.run("up", "postgres").ok(t).contains(t, "Service 'postgres' is up to date\n")
		// Nothing recreated is an empty list, not null.
		h.run("up", "postgres", "--json").ok(t).contains(t, `"recreated": []`)
	})
	t.Run("updated", func(t *testing.T) {
		h := newHarness(t)
		h.stack("postgres", withID(running, "new")) // after
		h.stack("postgres", running).Times(1)       // before
		res := h.run("up", "postgres", "--recreate", "--json").ok(t)
		if doc := decodeJSON[upResult](t, res.stdout); doc.Created || !slices.Equal(doc.Recreated, []string{"postgres"}) {
			t.Errorf("doc = %+v", doc)
		}
		if !h.fake.Called("sda-postgres", "up", "--force-recreate") {
			t.Errorf("calls = %v", h.fake.Commands())
		}
		h.stack("postgres", withID(running, "newer"))
		h.stack("postgres", running).Times(1)
		h.run("up", "postgres").ok(t).contains(t, "Service 'postgres' updated (recreated: postgres)")
	})
	t.Run("started", func(t *testing.T) {
		h := newHarness(t)
		h.stack("postgres", running)
		h.stack("postgres", container("postgres", "postgres", "exited", "")).Times(1)
		h.run("up", "postgres").ok(t).contains(t, "Service 'postgres' started\n")
	})
	t.Run("stopped no-start", func(t *testing.T) {
		h := newHarness(t)
		h.stack("postgres", container("postgres", "postgres", "exited", ""))
		h.run("up", "postgres", "--no-start").ok(t).contains(t, "Service 'postgres' is up to date (not started)")
	})
}

func TestUpRecreateVolumes(t *testing.T) {
	h := newHarness(t)
	h.stack("postgres", container("postgres", "postgres", "running", ""))
	h.fake.On("volume", "ls").Returns("sda-postgres_data\n")
	h.answer(false)
	h.run("up", "postgres", "--recreate", "--volumes").expect(t, 0)
	if len(h.prompts) != 1 || !strings.Contains(h.prompts[0], "delete its volumes (sda-postgres_data)") {
		t.Errorf("prompts = %q", h.prompts)
	}
	if h.fake.Called("down") || h.fake.Called("sda-postgres", "up") {
		t.Errorf("declined, but ran %v", h.fake.Commands())
	}

	h.answer(true)
	h.run("up", "postgres", "--recreate", "--volumes").ok(t)
	downIdx, upIdx := -1, -1
	for i, c := range h.fake.Calls() {
		if c.HasInOrder("sda-postgres", "down", "--remove-orphans", "--volumes") {
			downIdx = i
		}
		if c.HasInOrder("sda-postgres", "up", "--detach", "--remove-orphans", "--wait", "--force-recreate") {
			upIdx = i
		}
	}
	if downIdx < 0 || upIdx < 0 || upIdx <= downIdx {
		t.Errorf("expected up --force-recreate after down --volumes (downIdx=%d, upIdx=%d): %v", downIdx, upIdx, h.fake.Commands())
	}
	h.run("up", "postgres", "--recreate", "--volumes", "--json").jsonError(t, "--json requires -y")

	// Existing stack with 0 volumes uses the "(it has no volumes)" prompt.
	h.fake.On("volume", "ls").Returns("")
	h.answer(true)
	h.run("up", "postgres", "--recreate", "--volumes").ok(t)
	if got := h.prompts[len(h.prompts)-1]; got != "Recreate service 'postgres' (it has no volumes)? (Y/n): " {
		t.Errorf("prompt = %q", got)
	}

	// Not-created stack skips the confirmation prompt (even in --json without -y)
	// and does not run down or --force-recreate.
	h2 := newHarness(t)
	res := h2.run("up", "postgres", "--recreate", "--volumes", "--json").ok(t)
	if doc := decodeJSON[upResult](t, res.stdout); !doc.Created || !doc.Started {
		t.Errorf("doc = %+v", doc)
	}
	if len(h2.prompts) != 0 {
		t.Errorf("unexpected prompts = %q", h2.prompts)
	}
	if h2.fake.Called("down") || h2.fake.Called("up", "--force-recreate") {
		t.Errorf("not-created stack ran down or --force-recreate: %v", h2.fake.Commands())
	}
}

func TestUpPortConflict(t *testing.T) {
	other := container("other", "web", "running", "0.0.0.0:5432->80/tcp")
	t.Run("fail", func(t *testing.T) {
		h := newHarness(t)
		h.fake.On("ps", "status=running").Returns(other)
		h.run("up", "postgres").expect(t, 1).errContains(t,
			"Failed to start service 'postgres': port 5432 is used by sda service other", "Use --port 5433:5432, or set portConflict: increment in")
	})
	t.Run("increment", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.cfgPath, strings.Replace(testGlobal, "portConflict: fail", "portConflict: increment", 1))
		h.fake.On("ps", "status=running").Returns(other)
		h.fake.On("sda-postgres", "config", "--format", "json").Returns(pgModel(5433))
		h.fake.On("sda-postgres", "config", "--format", "json").Returns(pgModel(5432)).Times(1)
		h.run("up", "postgres").ok(t).contains(t, "Port 5432 is in use, publishing postgres on 5433 instead\n",
			"localhost:5433/postgres")
		if env := h.readFile(h.svcFile("postgres", "override.env")); !strings.Contains(env, "SDA_PORT_5432=5433") {
			t.Errorf("override.env = %q", env)
		}
	})
	t.Run("service fail overrides global increment", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.cfgPath, strings.Replace(testGlobal, "portConflict: fail", "portConflict: increment", 1))
		writeFile(t, h.svcFile("postgres", "sda.yaml"), pgMeta+"portConflict: fail\n")
		h.fake.On("ps", "status=running").Returns(other)
		h.run("up", "postgres").expect(t, 1).errContains(t,
			"port 5432 is used by sda service other",
			"set portConflict: increment in "+h.svcFile("postgres", "sda.yaml"))
	})
	t.Run("service increment overrides global fail", func(t *testing.T) {
		h := newHarness(t)
		writeFile(t, h.svcFile("postgres", "sda.yaml"), pgMeta+"portConflict: increment\n")
		h.fake.On("ps", "status=running").Returns(other)
		h.fake.On("sda-postgres", "config", "--format", "json").Returns(pgModel(5433))
		h.fake.On("sda-postgres", "config", "--format", "json").Returns(pgModel(5432)).Times(1)
		h.run("up", "postgres").ok(t).contains(t, "Port 5432 is in use, publishing postgres on 5433 instead\n")
	})
	t.Run("random-port", func(t *testing.T) {
		h := newHarness(t)
		h.fake.On("ps", "status=running").Returns(other)
		res := h.run("up", "postgres", "--random-port", "--json").ok(t)
		doc := decodeJSON[upResult](t, res.stdout)
		if len(doc.Ports) != 1 || !doc.Ports[0].Remapped {
			t.Errorf("ports = %+v", doc.Ports)
		}
		// The fake engine's FreePort hands out 49152 first (no real socket).
		if env := h.readFile(h.svcFile("postgres", "override.env")); !strings.Contains(env, "SDA_PORT_5432=49152") {
			t.Errorf("override.env = %q", env)
		}
	})
}

func TestUpInstallsCatalogService(t *testing.T) {
	h := newHarness(t)
	h.model("qdrant", `{"services":{"qdrant":{"image":"qdrant/qdrant:latest","ports":[{"target":6333,"published":"6333","protocol":"tcp"}]}}}`, `{"services":{}}`)
	res := h.run("up", "qdrant").ok(t)
	if !strings.HasPrefix(res.stdout, "Installed 'qdrant' from the catalog\n") {
		t.Errorf("stdout = %q", res.stdout)
	}
	if _, err := os.Stat(h.svcFile("qdrant", "compose.yaml")); err != nil {
		t.Error("qdrant not materialized")
	}
	if !h.fake.Called("sda-qdrant", "up") {
		t.Errorf("calls = %v", h.fake.Commands())
	}
	// Installed now: no second install.
	if res := h.run("up", "qdrant", "--json").ok(t); decodeJSON[upResult](t, res.stdout).Installed {
		t.Error("installed twice")
	}
}

func TestUpEndpointRenderFailureWarns(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.svcFile("postgres", "sda.yaml"), "endpoints:\n  - url: 'x://{{port 1}}'\n")
	h.run("up", "postgres").expect(t, 0).
		contains(t, "Service 'postgres' created and started\n").
		errContains(t, "warning: endpoint default")

	res := h.run("up", "postgres", "--json").ok(t)
	doc := decodeJSON[upResult](t, res.stdout)
	if len(doc.Warnings) != 1 || !strings.Contains(doc.Warnings[0], "endpoint default") {
		t.Errorf("warnings = %q", doc.Warnings)
	}
	if len(doc.Endpoints) != 0 {
		t.Errorf("endpoints = %+v", doc.Endpoints)
	}
}

func TestUpWithoutServiceListsInstalled(t *testing.T) {
	h := newHarness(t)
	h.status()
	res := h.run("up").ok(t)
	if !strings.Contains(res.stdout, "postgres") || !strings.Contains(res.stdout, "DESCRIPTION") {
		t.Errorf("stdout = %q", res.stdout)
	}
	resJSON := h.run("up", "--json").ok(t)
	items := decodeJSON[[]lsItem](t, resJSON.stdout)
	if len(items) != 3 || items[0].Name != "stack" || items[1].Name != "postgres" || items[2].Name != "redis" {
		t.Errorf("items = %+v", items)
	}
	if h.fake.Called("up") {
		t.Error("bare up must not start anything")
	}
}

// --- start / stop / restart / rm ----------------------------------------------

func TestStartStopRestart(t *testing.T) {
	h := newHarness(t)
	h.run("start", "postgres").expect(t, 1).errContains(t, "Service 'postgres' is not created (sda up postgres)")
	h.run("stop", "postgres").expect(t, 1).errContains(t, "is not created")
	h.run("restart", "postgres").expect(t, 1).errContains(t, "is not created")

	h.stack("postgres", container("postgres", "postgres", "exited", ""))
	h.run("start", "postgres").ok(t).contains(t, "Service 'postgres' started")
	if !h.fake.Called("sda-postgres", "start") || !h.fake.Called("network", "inspect", "sda-net") {
		t.Errorf("calls = %v", h.fake.Commands())
	}
	h.run("stop", "postgres").ok(t).contains(t, "Service 'postgres' is already stopped")
	netInspects := len(h.fake.CallsWith("network", "inspect", "sda-net"))
	h.run("restart", "postgres").ok(t).contains(t, "Service 'postgres' restarted")
	if !h.fake.CalledInOrder("sda-postgres", "restart") {
		t.Errorf("restart not called: %v", h.fake.Commands())
	}
	if got := len(h.fake.CallsWith("network", "inspect", "sda-net")); got != netInspects+1 {
		t.Errorf("restart did not inspect network: %v", h.fake.Commands())
	}

	h.stack("postgres", container("postgres", "postgres", "running", ""))
	h.run("start", "postgres").ok(t).contains(t, "Service 'postgres' is already running")
	res := h.run("stop", "postgres", "--json").ok(t)
	if doc := decodeJSON[map[string]any](t, res.stdout); doc["message"] != "Service 'postgres' stopped" {
		t.Errorf("doc = %v", doc)
	}
	if !h.fake.CalledInOrder("sda-postgres", "stop") {
		t.Errorf("stop not called: %v", h.fake.Commands())
	}
	// stop removes the service's forwards.
	if !h.fake.Called("ps", "label=sda.forward=true") {
		t.Errorf("forwards not looked up: %v", h.fake.Commands())
	}
}

func TestStartStopUpdatePartialStack(t *testing.T) {
	partial := func(h *harness) {
		h.stack("stack",
			container("stack", "web", "running", ""),
			container("stack", "api", "exited", ""),
		)
	}

	t.Run("start", func(t *testing.T) {
		h := newHarness(t)
		partial(h)
		h.run("start", "stack").ok(t).contains(t, "Service 'stack' started")
		if !h.fake.Called("sda-stack", "start") {
			t.Errorf("calls = %v", h.fake.Commands())
		}
	})

	t.Run("stop", func(t *testing.T) {
		h := newHarness(t)
		partial(h)
		h.run("stop", "stack").ok(t).contains(t, "Service 'stack' stopped")
		if !h.fake.Called("sda-stack", "stop") {
			t.Errorf("calls = %v", h.fake.Commands())
		}
	})

	t.Run("update", func(t *testing.T) {
		h := newHarness(t)
		partial(h)
		h.run("update", "stack").ok(t).contains(t, "Service 'stack' is up to date")
		if !h.fake.Called("sda-stack", "pull", "--ignore-buildable") || !h.fake.Called("sda-stack", "up", "--detach", "--wait") {
			t.Errorf("partial stack update must pull and up: %v", h.fake.Commands())
		}
		if h.fake.Called("sda-stack", "create") {
			t.Errorf("partial stack update must not use create: %v", h.fake.Commands())
		}
	})
}

func TestStopRemovesForwards(t *testing.T) {
	h := newHarness(t)
	h.stack("stack", container("stack", "web", "running", ""))
	h.fake.On("ps", "label=sda.forward=true").Returns(forwardLine("stack", "db", 5432, 5433) + forwardLine("postgres", "postgres", 5432, 15432))
	h.run("stop", "stack").ok(t)
	rm := h.fake.CallsWith("rm", "-f")
	if len(rm) != 1 || !slices.Contains(rm[0].Args, "sda-forward-stack-db-5432") || slices.Contains(rm[0].Args, "sda-forward-postgres-postgres-5432") {
		t.Errorf("rm calls = %v", rm)
	}
}

func TestBulk(t *testing.T) {
	h := newHarness(t)
	h.status(
		container("postgres", "postgres", "running", ""),
		container("redis", "redis", "exited", ""),
		container("stack", "web", "running", ""), container("stack", "api", "exited", ""),
		container("gone", "app", "running", ""),
	)
	h.answer(true)
	h.run("stop", "--running").ok(t).contains(t, "Service 'postgres' stopped", "Service 'stack' stopped")
	if len(h.prompts) != 1 || h.prompts[0] != "Stop all running services (postgres, stack)? (Y/n): " {
		t.Errorf("prompts = %q", h.prompts)
	}
	if h.fake.Called("sda-gone", "stop") {
		t.Error("orphans must only be removable")
	}

	h.answer(false)
	h.run("start", "--stopped").expect(t, 0)
	if h.fake.Called("sda-redis", "start") {
		t.Error("declined prompt still started")
	}

	res := h.run("start", "--stopped", "-y", "--json").ok(t)
	items := decodeJSON[[]bulkItem](t, res.stdout)
	if len(items) != 1 || items[0].Name != "redis" || !items[0].OK {
		t.Errorf("items = %+v", items)
	}

	h.fake.On("sda-postgres", "restart").Fails("boom")
	res = h.run("restart", "--all", "-y", "--json").expect(t, 1)
	items = decodeJSON[[]bulkItem](t, res.stdout)
	if len(items) != 3 || items[0].OK || !strings.Contains(items[0].Error, "restart") || !items[1].OK {
		t.Errorf("items = %+v", items)
	}
	h.run("restart", "--all", "-y").expect(t, 1).errContains(t, "Failed to restart service 'postgres'", "Failed to restart: postgres")

	h.answer(true)
	h.run("rm", "--all", "--volumes").ok(t).contains(t, "Service 'gone' removed")
	if !strings.Contains(h.prompts[len(h.prompts)-1], "Remove all services (gone, postgres, redis, stack) and their volumes?") {
		t.Errorf("prompt = %q", h.prompts[len(h.prompts)-1])
	}
	if !h.fake.Called("compose", "-p", "sda-gone", "down", "--remove-orphans", "--volumes") {
		t.Errorf("orphan not removed: %v", h.fake.Commands())
	}

	// start --running reaches partial stacks (their stopped members start);
	// stop --stopped covers stopped and created ones. Both are valid.
	h.run("start", "--running", "-y").ok(t).contains(t, "Service 'postgres' started", "Service 'stack' started")
	if !h.fake.Called("sda-stack", "start") {
		t.Errorf("calls = %v", h.fake.Commands())
	}
	res = h.run("stop", "--stopped", "-y", "--json").ok(t)
	if items := decodeJSON[[]bulkItem](t, res.stdout); len(items) != 1 || items[0].Name != "redis" || !items[0].OK {
		t.Errorf("stop --stopped items = %+v", items)
	}
	h.run("restart", "--stopped").expect(t, 1).errContains(t, "cannot use --stopped with restart")
	if help := h.run("restart", "--help").ok(t); strings.Contains(help.stdout, "--stopped") {
		t.Errorf("restart --help lists --stopped:\n%s", help.stdout)
	}
	h.run("start", "--all", "--running").expect(t, 1).errContains(t, "only one of")
	h.run("start", "postgres", "--all").expect(t, 1).errContains(t, "cannot specify a service name")
	h.run("update", "--stopped").expect(t, 1).errContains(t, "unknown flag")
}

func TestBulkNothingSelected(t *testing.T) {
	h := newHarness(t)
	h.status()
	h.run("stop", "--all").ok(t).contains(t, "No services to stop")
	if res := h.run("stop", "--all", "--json").ok(t); strings.TrimSpace(res.stdout) != "[]" {
		t.Errorf("stdout = %q", res.stdout)
	}
}

func TestRm(t *testing.T) {
	h := newHarness(t)
	h.run("rm", "postgres").ok(t).contains(t, "Service 'postgres' is not created; nothing to remove")

	h.stack("postgres", container("postgres", "postgres", "exited", ""))
	h.fake.On("volume", "ls").Returns("sda-postgres_data\n")
	h.answer(false)
	h.run("rm", "postgres", "--volumes").expect(t, 0)
	if h.prompts[0] != "Remove service 'postgres' and its volumes (sda-postgres_data)? (Y/n): " {
		t.Errorf("prompt = %q", h.prompts[0])
	}
	if h.fake.Called("down") {
		t.Error("declined, but removed")
	}
	h.answer(true)
	h.run("rm", "postgres").ok(t).contains(t, "Service 'postgres' removed")
	if h.prompts[1] != "Remove service 'postgres'? (Y/n): " {
		t.Errorf("prompt = %q", h.prompts[1])
	}
	down := h.fake.CallsWith("sda-postgres", "down")
	if len(down) != 1 || slices.Contains(down[0].Args, "--volumes") {
		t.Errorf("down = %v", down)
	}
	h.run("rm", "postgres", "-y", "--volumes").ok(t)
	if !h.fake.Called("sda-postgres", "down", "--volumes") {
		t.Errorf("calls = %v", h.fake.Commands())
	}
	if _, err := os.Stat(h.svcFile("postgres", "compose.yaml")); err != nil {
		t.Error("rm must keep the service folder")
	}
	h.run("rm", "postgres", "--json").jsonError(t, "--json requires -y")

	res := h.run("rm", "postgres", "-y", "--json").ok(t)
	if doc := decodeJSON[map[string]any](t, res.stdout); doc["ok"] != true || doc["message"] != "Service 'postgres' removed" {
		t.Errorf("json = %+v", doc)
	}

	h.fake.On("volume", "ls").Returns("")
	h.answer(true)
	h.run("rm", "postgres", "--volumes").ok(t).contains(t, "Service 'postgres' removed")
	if got := h.prompts[len(h.prompts)-1]; got != "Remove service 'postgres' (it has no volumes)? (Y/n): " {
		t.Errorf("prompt = %q", got)
	}
}

func TestRmRemovesForwards(t *testing.T) {
	t.Run("single", func(t *testing.T) {
		h := newHarness(t)
		h.stack("stack", container("stack", "web", "running", ""))
		h.fake.On("ps", "label=sda.forward=true").Returns(
			forwardLine("stack", "db", 5432, 5433) + forwardLine("postgres", "postgres", 5432, 15432))
		h.run("rm", "stack", "-y").ok(t)
		rm := h.fake.CallsWith("rm", "-f")
		if len(rm) != 1 || !slices.Contains(rm[0].Args, "sda-forward-stack-db-5432") || slices.Contains(rm[0].Args, "sda-forward-postgres-postgres-5432") {
			t.Errorf("rm calls = %v", rm)
		}
	})
	t.Run("bulk", func(t *testing.T) {
		h := newHarness(t)
		h.status(
			container("stack", "web", "running", ""),
			container("postgres", "postgres", "exited", ""),
		)
		h.fake.On("ps", "label=sda.forward=true").Returns(
			forwardLine("stack", "db", 5432, 5433) + forwardLine("postgres", "postgres", 5432, 15432))
		h.run("rm", "--running", "-y").ok(t)
		rm := h.fake.CallsWith("rm", "-f")
		if len(rm) != 1 || !slices.Contains(rm[0].Args, "sda-forward-stack-db-5432") || slices.Contains(rm[0].Args, "sda-forward-postgres-postgres-5432") {
			t.Errorf("rm calls = %v", rm)
		}
	})
	t.Run("forward cleanup failure warns", func(t *testing.T) {
		h := newHarness(t)
		h.stack("stack", container("stack", "web", "running", ""))
		h.fake.On("ps", "label=sda.forward=true").Fails("boom")
		h.run("rm", "stack", "-y").expect(t, 0).
			contains(t, "Service 'stack' removed").
			errContains(t, "warning: failed to remove the forwards of 'stack':")
	})
}

func TestRmOrphan(t *testing.T) {
	h := newHarness(t)
	h.run("rm", "gone", "-y").expect(t, 1).errContains(t, "Unknown service 'gone'")
	h.stack("gone", container("gone", "app", "exited", ""))

	h.answer(false)
	h.run("rm", "gone").expect(t, 0)
	if len(h.prompts) != 1 || h.prompts[0] != "Remove service 'gone'? (Y/n): " {
		t.Errorf("prompts = %q", h.prompts)
	}
	if h.fake.Called("down") {
		t.Error("declined orphan rm still called down")
	}

	h.answer(true)
	h.run("rm", "gone").ok(t).contains(t, "Service 'gone' removed")
	down := h.fake.CallsWith("sda-gone", "down")
	if len(down) != 1 || !down[0].HasInOrder("compose", "-p", "sda-gone", "down", "--remove-orphans") || slices.Contains(down[0].Args, "--volumes") {
		t.Errorf("down = %v", down)
	}

	h.fake.On("volume", "ls").Returns("sda-gone_data\n")
	h.answer(true)
	h.run("rm", "gone", "--volumes").ok(t).contains(t, "Service 'gone' removed")
	if got := h.prompts[len(h.prompts)-1]; got != "Remove service 'gone' and its volumes (sda-gone_data)? (Y/n): " {
		t.Errorf("prompt = %q", got)
	}
	if !h.fake.Called("compose", "-p", "sda-gone", "down", "--remove-orphans", "--volumes") {
		t.Errorf("calls = %v", h.fake.Commands())
	}

	h.run("rm", "gone", "-y").ok(t).contains(t, "Service 'gone' removed")
	h.run("start", "gone").expect(t, 1).errContains(t, "Unknown service 'gone'")
}

// --- update -----------------------------------------------------------------

func TestUpdate(t *testing.T) {
	h := newHarness(t)
	h.run("update", "postgres").expect(t, 1).errContains(t, "is not created (sda up postgres)")

	running := container("postgres", "postgres", "running", "")
	h.stack("postgres", withID(running, "new"))
	h.stack("postgres", running).Times(1)
	h.run("update", "postgres").ok(t).contains(t, "Service 'postgres' updated (recreated: postgres)")
	if !h.fake.Called("sda-postgres", "pull", "--ignore-buildable") || !h.fake.Called("sda-postgres", "up", "--detach", "--wait") {
		t.Errorf("calls = %v", h.fake.Commands())
	}

	h2 := newHarness(t)
	h2.stack("postgres", container("postgres", "postgres", "exited", ""))
	res := h2.run("update", "postgres", "--json").ok(t)
	if doc := decodeJSON[updateResult](t, res.stdout); doc.Name != "postgres" || len(doc.Recreated) != 0 {
		t.Errorf("doc = %+v", doc)
	}
	if !h2.fake.Called("sda-postgres", "create", "--remove-orphans") || h2.fake.Called("sda-postgres", "up") {
		t.Errorf("stopped stack must stay stopped: %v", h2.fake.Commands())
	}
	h2.run("update", "postgres").ok(t).contains(t, "Service 'postgres' is up to date")

	h2.status(container("postgres", "postgres", "running", ""), container("redis", "redis", "exited", ""))
	res = h2.run("update", "--running", "-y", "--json").ok(t)
	if items := decodeJSON[[]bulkItem](t, res.stdout); len(items) != 1 || items[0].Name != "postgres" {
		t.Errorf("items = %+v", items)
	}

	// update --all with mixed running and stopped stacks: running runs up,
	// stopped stays stopped (create).
	h3 := newHarness(t)
	h3.status(container("postgres", "postgres", "running", ""), container("redis", "redis", "exited", ""))
	h3.stack("postgres", container("postgres", "postgres", "running", ""))
	h3.stack("redis", container("redis", "redis", "exited", ""))
	res = h3.run("update", "--all", "-y", "--json").ok(t)
	items := decodeJSON[[]bulkItem](t, res.stdout)
	if len(items) != 2 || items[0].Name != "postgres" || !items[0].OK || items[1].Name != "redis" || !items[1].OK {
		t.Errorf("items = %+v", items)
	}
	if !h3.fake.Called("sda-postgres", "up", "--detach", "--wait") {
		t.Errorf("running postgres must use up: %v", h3.fake.Commands())
	}
	if !h3.fake.Called("sda-redis", "create", "--remove-orphans") || h3.fake.Called("sda-redis", "up") {
		t.Errorf("stopped redis must use create and stay stopped: %v", h3.fake.Commands())
	}
}

// forwardLine is a docker ps line of a forward container.
func forwardLine(service, member string, port, hostPort int) string {
	name := "sda-forward-" + service + "-" + member + "-" + itoa(port)
	return dockerPsLine(name, "0.0.0.0:"+itoa(hostPort)+"->"+itoa(port)+"/tcp",
		"sda.forward=true", "sda.forward.service="+service, "sda.forward.member="+member, "sda.forward.port="+itoa(port))
}
