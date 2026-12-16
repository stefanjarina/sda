package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stefanjarina/sda/internal/catalog"
	"github.com/stefanjarina/sda/internal/config"
)

// --- config path / edit -----------------------------------------------------------

func TestConfigPath(t *testing.T) {
	h := newHarness(t)
	if res := h.run("config", "path").ok(t); strings.TrimSpace(res.stdout) != h.cfgPath {
		t.Errorf("stdout = %q", res.stdout)
	}
	if res := h.run("config", "path", "stack").ok(t); strings.TrimSpace(res.stdout) != filepath.Join(h.dir, "services", "stack") {
		t.Errorf("stdout = %q", res.stdout)
	}
	doc := decodeJSON[map[string]any](t, h.run("config", "path", "qdrant", "--json").ok(t).stdout)
	if doc["exists"] != false {
		t.Errorf("doc = %v", doc)
	}
	h.run("config", "path", "nope").expect(t, 1).errContains(t, "Unknown service 'nope'")
	for _, name := range []string{"..", ".", "../services"} {
		h.run("config", "path", name).expect(t, 1).errContains(t, "Unknown service '"+name+"'")
	}
}

// A path-like name never reaches a file outside its own service folder.
func TestConfigEditRejectsPathNames(t *testing.T) {
	h := newHarness(t)
	h.status()
	h.run("config", "edit", "..", "--meta").expect(t, 1).errContains(t, "Unknown service '..'")
	h.run("config", "edit", ".", "--env").expect(t, 1).errContains(t, "Unknown service '.'")
	h.run("logs", "..").expect(t, 1).errContains(t, "Unknown service '..'")
	h.run("up", "..").expect(t, 1).errContains(t, "Unknown service '..'")
	if len(h.edited) != 0 {
		t.Errorf("editor opened %v", h.edited)
	}
}

func TestConfigCommandsWorkOnBrokenConfig(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.cfgPath, "prefix: [broken\n")
	h.run("ls").expect(t, 1)
	h.run("config", "path").ok(t)
	h.run("config", "validate").expect(t, 1).contains(t, "error:")
}

func TestConfigEdit(t *testing.T) {
	h := newHarness(t)
	h.status()
	h.run("config", "edit").ok(t).contains(t, "Config is valid")
	t.Setenv("VISUAL", "code --wait")
	h.run("config", "edit", "postgres").ok(t)
	h.run("config", "edit", "redis", "--meta").ok(t)
	h.run("config", "edit", "redis", "--env").ok(t)
	if len(h.edited) != 4 {
		t.Fatalf("edited = %v", h.edited)
	}
	if !slices.Equal(h.edited[1], []string{"code", "--wait", h.svcFile("postgres", "compose.yaml")}) ||
		h.edited[2][2] != h.svcFile("redis", "sda.yaml") || h.edited[3][2] != h.svcFile("redis", "override.env") {
		t.Errorf("edited = %v", h.edited)
	}
	if meta := h.readFile(h.svcFile("redis", "sda.yaml")); !strings.Contains(meta, "# sda metadata of redis") {
		t.Errorf("skeleton = %q", meta)
	}
	if env := h.readFile(h.svcFile("redis", "override.env")); env != config.EnvFileHeader+"\n" {
		t.Errorf("override.env = %q", env)
	}

	h.model("qdrant", `{"services":{"qdrant":{"image":"q","ports":[{"target":6333,"published":"6333","protocol":"tcp"}]}}}`, `{"services":{}}`)
	h.run("config", "edit", "qdrant").ok(t).contains(t, "Installed 'qdrant' from the catalog")
	if _, err := os.Stat(h.svcFile("qdrant", "compose.yaml")); err != nil {
		t.Error("qdrant not installed")
	}
	h.run("config", "edit", "--meta").expect(t, 1).errContains(t, "need a service")
	h.run("config", "edit", "redis", "--meta", "--env").expect(t, 1)
	h.run("config", "edit", "nope").expect(t, 1).errContains(t, "Unknown service 'nope'")

	// A broken edit is reported, exit 1.
	runEditor = func(argv []string) error {
		writeFile(t, argv[len(argv)-1], "endpoints: [broken\n")
		return nil
	}
	h.run("config", "edit", "redis", "--meta").expect(t, 1).contains(t, "redis:", "error:")
}

func TestEditorCommand(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "nano -w")
	if got := editorCommand(); !slices.Equal(got, []string{"nano", "-w"}) {
		t.Errorf("editor = %v", got)
	}
	t.Setenv("EDITOR", "")
	if got := editorCommand(); len(got) != 1 {
		t.Errorf("default editor = %v", got)
	}
}

// --- config validate -----------------------------------------------------------------

func TestConfigValidateHealthy(t *testing.T) {
	h := newHarness(t)
	h.status()
	res := h.run("config", "validate").ok(t)
	if res.stdout != "Config is valid\n" {
		t.Errorf("stdout = %q", res.stdout)
	}
	doc := decodeJSON[validationReport](t, h.run("config", "validate", "--json").ok(t).stdout)
	if !doc.OK || len(doc.Errors) != 0 || len(doc.Warnings) != 0 {
		t.Errorf("doc = %+v", doc)
	}
}

func TestConfigValidateSharedHostPort(t *testing.T) {
	setup := func(t *testing.T, global, pgMetaExtra string) *harness {
		h := newHarness(t)
		writeFile(t, h.cfgPath, strings.Replace(testGlobal, "portConflict: fail", "portConflict: "+global, 1))
		writeFile(t, h.svcFile("postgres", "sda.yaml"), pgMeta+pgMetaExtra)
		writeFile(t, h.svcFile("other", "compose.yaml"), "services:\n  other:\n    image: o\n")
		h.model("other", `{"services":{"other":{"image":"o","ports":[{"target":5432,"published":"5432","protocol":"tcp"}]}}}`, `{"services":{}}`)
		h.status()
		return h
	}
	t.Run("increment: no warning", func(t *testing.T) {
		res := setup(t, "increment", "").run("config", "validate").ok(t)
		if res.stdout != "Config is valid\n" {
			t.Errorf("stdout = %q", res.stdout)
		}
	})
	t.Run("one service opts out", func(t *testing.T) {
		res := setup(t, "increment", "portConflict: fail\n").run("config", "validate").expect(t, 0)
		if !strings.Contains(res.stdout, "host port 5432 is published by other, postgres; postgres cannot start while another one holds it (portConflict: fail)") {
			t.Errorf("stdout = %q", res.stdout)
		}
	})
}

func TestConfigValidateProblems(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.cfgPath, testGlobal+"portConflct: random\n")
	writeFile(t, h.svcFile("rm", "compose.yaml"), redisCompose)
	writeFile(t, h.svcFile("empty", "README"), "x")
	writeFile(t, h.svcFile("redis", "sda.yaml"), "clii: x\nendpoints:\n  - url: '{{port 6379'\n")
	writeFile(t, h.svcFile("stack", "sda.yaml"), stackMeta+"  - name: web\n    url: 'http://{{port 1}}'\n  - name: bad\n    member: nope\n    url: x\n")
	writeFile(t, h.svcFile("postgres", "compose.yaml"), pgCompose+"networks:\n  shared:\n    name: sda-net\n")
	writeFile(t, h.svcFile("broken", "compose.yaml"), "services:\n  a:\n    image: a\n")
	h.fake.On("sda-broken", "config", "--format", "json").Fails("service a: invalid thing")
	writeFile(t, h.svcFile("other", "compose.yaml"), "services:\n  other:\n    image: o\n")
	h.model("other", `{"services":{"other":{"image":"o","build":{"context":"."},"ports":[{"target":5432,"published":"5432","protocol":"tcp"}]}}}`, `{"services":{}}`)
	writeFile(t, h.svcFile("multi", "compose.yaml"), "services:\n  a:\n    image: a\n  b:\n    image: b\n")
	writeFile(t, h.svcFile("multi", "sda.yaml"), "primary: a\n")
	h.model("multi", `{"services":{"a":{"image":"a"},"b":{"image":"b","ports":[{"target":1,"published":"1","protocol":"tcp"}]}}}`, `{"services":{}}`)
	h.status(container("gone", "x", "running", ""))

	res := h.run("config", "validate").expect(t, 1)
	res.errContains(t, "Config has")
	for _, want := range []string{
		"unknown key 'portConflct'",
		"reserved",
		"no compose file",
		"sda.yaml: unknown key 'clii'",
		"invalid template",
		"name 'web' is used more than once",
		"'nope' is not a service in the compose file",
		"declares the shared network sda-net (shared)",
		"docker compose config failed",
		"service a: invalid thing",
		"member other has a build: section",
		"host port 5432 is published by other, postgres; only one of them can run at a time (portConflict: fail)",
		"internal member b publishes host port 1",
		"project sda-gone has no service folder",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("report lacks %q:\n%s", want, res.stdout)
		}
	}

	doc := decodeJSON[validationReport](t, h.run("config", "validate", "--json").expect(t, 1).stdout)
	if doc.OK || len(doc.Errors) == 0 || len(doc.Warnings) == 0 {
		t.Errorf("doc = %+v", doc)
	}

	// One service only: no global or cross-service checks.
	res = h.run("config", "validate", "multi").expect(t, 0)
	if !strings.Contains(res.stdout, "internal member b") || strings.Contains(res.stdout, "portconflct") || strings.Contains(res.stdout, "sda-gone") {
		t.Errorf("scoped report:\n%s", res.stdout)
	}
	h.run("config", "validate", "qdrant").expect(t, 1).errContains(t, "is not installed")
}

// A broken sda.yaml does not hide the compose file's problems (no early
// exit): compose is still validated, without the metadata checks.
func TestConfigValidateBrokenMetaStillChecksCompose(t *testing.T) {
	h := newHarness(t)
	h.status()
	writeFile(t, h.svcFile("bad", "compose.yaml"), "services:\n  a:\n    image: a\n  b:\n    image: b\nnetworks:\n  shared:\n    name: sda-net\n")
	writeFile(t, h.svcFile("bad", "sda.yaml"), "primary: [a\n")
	h.fake.On("sda-bad", "config", "--quiet").Fails("service b: invalid thing")
	res := h.run("config", "validate", "bad").expect(t, 1)
	for _, want := range []string{
		"sda.yaml",
		"declares the shared network sda-net (shared)",
		"docker compose config failed",
		"service b: invalid thing",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("report lacks %q:\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "set primary") {
		t.Errorf("metadata checks ran on the default metadata:\n%s", res.stdout)
	}
}

func TestConfigValidateRenderErrors(t *testing.T) {
	h := newHarness(t)
	h.status()
	writeFile(t, h.svcFile("stack", "sda.yaml"), stackMeta+"  - name: internal\n    url: 'http://{{port \"db\" 5432}}'\n  - name: env\n    url: '{{env \"MISSING\"}}'\n")
	res := h.run("config", "validate", "stack").expect(t, 1)
	res.contains(t, "db is an internal member", "variable MISSING is not set")
}

// --- config diff / reset ---------------------------------------------------------------

// catalogEnv installs catalog services with a manifest and shapes their
// states: valkey outdated, qdrant modified, mysql conflict, cassandra removed.
func catalogEnv(t *testing.T, h *harness) *config.Store {
	t.Helper()
	store, err := config.OpenStore(h.dir, testCatalog(), "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"valkey", "qdrant", "mysql", "cassandra", "mongodb"} {
		if err := store.Materialize(n); err != nil {
			t.Fatal(err)
		}
	}
	old := "services:\n  valkey:\n    image: valkey/valkey:7\n"
	writeFile(t, h.svcFile("valkey", "compose.yaml"), old)
	store.Manifest.Services["valkey"].Files["compose.yaml"] = catalog.HashBytes([]byte(old))

	writeFile(t, h.svcFile("qdrant", "compose.yaml"), "# mine\n"+h.readFile(h.svcFile("qdrant", "compose.yaml")))
	writeFile(t, h.svcFile("qdrant", "notes.txt"), "extra")
	writeFile(t, h.svcFile("qdrant", "override.env"), "SDA_PORT_6333=1\n")

	writeFile(t, h.svcFile("mysql", "compose.yaml"), "# mine\n")
	store.Manifest.Services["mysql"].Files["compose.yaml"] = catalog.HashBytes([]byte("older"))
	store.Manifest.Services["mysql"].Files["init.sql"] = catalog.HashBytes([]byte("gone"))
	writeFile(t, h.svcFile("mysql", "init.sql"), "gone")

	if err := os.RemoveAll(h.svcFile("cassandra", "")); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestConfigDiff(t *testing.T) {
	h := newHarness(t)
	catalogEnv(t, h)
	res := h.run("config", "diff").ok(t)
	for _, want := range []string{
		"outdated   valkey", "compose.yaml (changed in catalog)",
		"modified   qdrant", "compose.yaml (changed), notes.txt (extra)",
		"conflict   mysql", "compose.yaml (changed by you and in catalog), init.sql (removed from catalog)",
		"removed    cassandra", "new        mariadb", "custom     stack",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("diff lacks %q:\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "mongodb") || strings.Contains(res.stdout, "override.env") {
		t.Errorf("current services and local files must not appear:\n%s", res.stdout)
	}
	if res := h.run("config", "diff", "--all").ok(t); !strings.Contains(res.stdout, "current    mongodb") {
		t.Errorf("--all:\n%s", res.stdout)
	}
	entries := decodeJSON[[]diffEntry](t, h.run("config", "diff", "qdrant", "mongodb", "--json").ok(t).stdout)
	if len(entries) != 2 || entries[0].State != "modified" || len(entries[0].Files) != 2 || entries[1].State != "current" {
		t.Errorf("entries = %+v", entries)
	}
	h.run("config", "diff", "nope").expect(t, 1).errContains(t, "Unknown service 'nope'")
}

func TestConfigResetUpgrade(t *testing.T) {
	h := newHarness(t)
	catalogEnv(t, h)
	resetNow = func() time.Time { return time.Date(2026, 12, 5, 14, 22, 33, 0, time.Local) }
	defer func() { resetNow = time.Now }()

	h.answer(false)
	h.run("config", "reset").expect(t, 0)
	if h.prompts[0] != "Upgrade valkey (a backup is made first)? (Y/n): " {
		t.Errorf("prompt = %q", h.prompts[0])
	}
	h.answer(true)
	res := h.run("config", "reset").ok(t)
	res.contains(t, "Backup: ", "Upgraded 'valkey'", "Skipped mysql (conflict; restore it with sda config reset mysql)", "Skipped qdrant (modified")
	want, _ := testCatalog().ReadFile("valkey", "compose.yaml")
	if h.readFile(h.svcFile("valkey", "compose.yaml")) != string(want) {
		t.Error("valkey not upgraded")
	}
	if got := h.readFile(filepath.Join(h.dir, "backups", "20261205-142233", "services", "valkey", "compose.yaml")); !strings.Contains(got, "valkey/valkey:7") {
		t.Errorf("backup = %q", got)
	}
	h.run("config", "reset", "-y").ok(t).contains(t, "Nothing to upgrade.")
	res = h.run("config", "reset", "--json").ok(t) // nothing to do: no prompt
	doc := decodeJSON[resetResult](t, res.stdout)
	if doc.Backup != "" || len(doc.Upgraded) != 0 || len(doc.Restored) != 0 || len(doc.Installed) != 0 || doc.Global {
		t.Errorf("doc = %+v", doc)
	}
	wantSkipped := map[string]string{"mysql": "conflict", "postgres": "modified", "qdrant": "modified", "redis": "modified"}
	if len(doc.Skipped) != len(wantSkipped) {
		t.Errorf("skipped = %+v, want %v", doc.Skipped, wantSkipped)
	} else {
		for _, s := range doc.Skipped {
			if wantSkipped[s.Name] != s.State {
				t.Errorf("skipped %+v, want state %q", s, wantSkipped[s.Name])
			}
		}
	}
}

// A file the catalog adds to an untouched service is upgraded in; the same
// path holding the user's own file is a conflict that reset leaves alone.
func TestConfigCatalogAddsFile(t *testing.T) {
	h := newHarness(t)
	store := catalogEnv(t, h)
	delete(store.Manifest.Services["mongodb"].Files, "sda.yaml")
	if err := os.Remove(h.svcFile("mongodb", "sda.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(); err != nil {
		t.Fatal(err)
	}
	h.run("config", "diff", "mongodb").ok(t).contains(t, "outdated   mongodb", "sda.yaml (new in catalog)")

	writeFile(t, h.svcFile("mongodb", "sda.yaml"), "name: mine\n")
	h.run("config", "diff", "mongodb").ok(t).contains(t, "conflict   mongodb", "sda.yaml (changed by you and in catalog)")
	h.run("config", "reset", "-y").ok(t).contains(t, "Skipped mongodb (conflict")
	if h.readFile(h.svcFile("mongodb", "sda.yaml")) != "name: mine\n" {
		t.Error("reset overwrote the user's file")
	}

	if err := os.Remove(h.svcFile("mongodb", "sda.yaml")); err != nil {
		t.Fatal(err)
	}
	h.run("config", "reset", "-y").ok(t).contains(t, "Upgraded 'mongodb'")
	want, _ := testCatalog().ReadFile("mongodb", "sda.yaml")
	if h.readFile(h.svcFile("mongodb", "sda.yaml")) != string(want) {
		t.Error("new catalog file not added by the upgrade")
	}
}

// Installing only (new / removed services) overwrites nothing: no backup
// folder, no Backup line, no backup promised in the prompt.
func TestConfigResetInstallOnlyMakesNoBackup(t *testing.T) {
	h := newHarness(t)
	catalogEnv(t, h)
	h.answer(true)
	res := h.run("config", "reset", "cassandra").ok(t)
	res.contains(t, "Installed 'cassandra' from the catalog")
	if strings.Contains(res.stdout, "Backup:") {
		t.Errorf("stdout = %q", res.stdout)
	}
	if len(h.prompts) != 1 || strings.Contains(h.prompts[0], "backup") {
		t.Errorf("prompts = %q", h.prompts)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "backups")); !os.IsNotExist(err) {
		t.Errorf("backups/ created: %v", err)
	}
	doc := decodeJSON[resetResult](t, h.run("config", "reset", "mariadb", "-y", "--json").ok(t).stdout)
	if doc.Backup != "" || !slices.Contains(doc.Installed, "mariadb") {
		t.Errorf("doc = %+v", doc)
	}
}

func TestConfigResetServices(t *testing.T) {
	h := newHarness(t)
	catalogEnv(t, h)
	res := h.run("config", "reset", "qdrant", "mysql", "cassandra", "-y", "--include-local").ok(t)
	res.contains(t, "Restored 'qdrant' from the catalog", "Restored 'mysql'", "Installed 'cassandra' from the catalog")
	for _, f := range []string{h.svcFile("qdrant", "override.env"), h.svcFile("mysql", "init.sql")} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s still exists", f)
		}
	}
	if h.readFile(h.svcFile("qdrant", "notes.txt")) != "extra" {
		t.Error("extra files must be kept")
	}
	if _, err := os.Stat(h.svcFile("cassandra", "compose.yaml")); err != nil {
		t.Error("cassandra not installed")
	}
	entries := decodeJSON[[]diffEntry](t, h.run("config", "diff", "qdrant", "mysql", "cassandra", "--json").ok(t).stdout)
	for _, e := range entries {
		if e.State != "current" {
			t.Errorf("%s is %s after reset", e.Name, e.State)
		}
	}
	h.run("config", "reset", "stack", "-y").expect(t, 1).errContains(t, "not in the catalog")
	h.run("config", "reset", "nope", "-y").expect(t, 1).errContains(t, "Unknown service 'nope'")
	h.run("config", "reset", "qdrant", "--json").expect(t, 1).contains(t, "--json requires -y")
	h.run("config", "reset", "qdrant", "--all").expect(t, 1)
}

func TestConfigResetAll(t *testing.T) {
	h := newHarness(t)
	catalogEnv(t, h)
	writeFile(t, h.cfgPath, testGlobal+"# custom\n")
	res := h.run("config", "reset", "--all", "-y", "--json").ok(t)
	doc := decodeJSON[resetResult](t, res.stdout)
	if !doc.Global || !slices.Contains(doc.Restored, "postgres") || !slices.Contains(doc.Restored, "valkey") || slices.Contains(doc.Restored, "stack") {
		t.Errorf("doc = %+v", doc)
	}
	var skipped []string
	for _, s := range doc.Skipped {
		skipped = append(skipped, s.Name)
	}
	if !slices.Contains(skipped, "cassandra") || !slices.Contains(skipped, "mariadb") {
		t.Errorf("skipped = %v", skipped)
	}
	if h.readFile(h.cfgPath) != string(catalog.DefaultGlobal()) {
		t.Error("global sda.yaml not reset")
	}
	if got := h.readFile(filepath.Join(doc.Backup, "sda.yaml")); !strings.Contains(got, "# custom") {
		t.Errorf("global backup = %q", got)
	}
	if h.readFile(h.svcFile("stack", "compose.yaml")) != stackCompose {
		t.Error("custom service touched")
	}
}
