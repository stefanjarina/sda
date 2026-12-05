package cmd

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func (h *harness) writeConfig(content string) {
	h.t.Helper()
	if err := os.WriteFile(h.cfgPath, []byte(content), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) readConfig() string {
	h.t.Helper()
	data, err := os.ReadFile(h.cfgPath)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

func issueMessages(issues []configIssue) string {
	var parts []string
	for _, i := range issues {
		parts = append(parts, i.String())
	}
	return strings.Join(parts, "\n")
}

// --- path / edit -------------------------------------------------------------

func TestConfigPath(t *testing.T) {
	h := newHarness(t)
	res := h.run("config", "path")
	res.expect(t, 0)
	if strings.TrimSpace(res.stdout) != h.cfgPath {
		t.Fatalf("stdout = %q, want %q", res.stdout, h.cfgPath)
	}

	res = h.run("config", "path", "--json")
	res.expect(t, 0)
	got := decodeJSON[map[string]any](t, res.stdout)
	if got["path"] != h.cfgPath || got["exists"] != true {
		t.Fatalf("json = %v", got)
	}
}

func TestConfigCommandsWorkWithBrokenConfig(t *testing.T) {
	h := newHarness(t)
	h.writeConfig("prefix: sda\nservices:\n  - name: foo\n   bad: indent\n")

	h.run("list").expect(t, 1) // regular commands refuse a broken file
	h.run("config", "path").expect(t, 0)

	res := h.run("config", "validate", "--json")
	res.expect(t, 1)
	r := decodeJSON[validationReport](t, res.stdout)
	if r.Valid || len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Message, "yaml") {
		t.Fatalf("report = %+v", r)
	}
}

func TestConfigEditRunsEditorThenValidates(t *testing.T) {
	h := newHarness(t)
	var got []string
	old := runEditor
	runEditor = func(argv []string) error { got = argv; return nil }
	t.Cleanup(func() { runEditor = old })

	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", `"C:\Program Files\Editor\ed.exe" --wait`)
	res := h.run("config", "edit")
	res.expect(t, 0)
	want := []string{`C:\Program Files\Editor\ed.exe`, "--wait", h.cfgPath}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("editor argv = %q, want %q", got, want)
	}
	if !strings.Contains(res.stdout, "is valid") {
		t.Fatalf("stdout = %q, want validation result", res.stdout)
	}

	t.Setenv("VISUAL", "code -w")
	h.run("config", "edit").expect(t, 0)
	if got[0] != "code" || got[1] != "-w" {
		t.Fatalf("VISUAL should win over EDITOR, got %q", got)
	}

	// An edit that breaks the file is reported with a failing exit code.
	runEditor = func(argv []string) error {
		return os.WriteFile(argv[len(argv)-1], []byte("prefix: ''\n"), 0o600)
	}
	res = h.run("config", "edit")
	res.expect(t, 1)
	if !strings.Contains(res.stdout, "prefix is empty") {
		t.Fatalf("stdout = %q", res.stdout)
	}
}

func TestConfigEditMissingUserConfigFails(t *testing.T) {
	h := newHarness(t)
	h.cfgPath = filepath.Join(h.dir, "missing.yaml")
	res := h.run("config", "edit")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "not found") {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

// --- validate ----------------------------------------------------------------

func TestConfigValidateTestConfigIsValid(t *testing.T) {
	h := newHarness(t)
	res := h.run("config", "validate")
	res.expect(t, 0)
	if !strings.Contains(res.stdout, "is valid") {
		t.Fatalf("stdout = %q", res.stdout)
	}
}

func TestConfigValidateEmbeddedDefaultsHaveNoErrors(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(string(defaultCfgFile))
	res := h.run("config", "validate", "--json")
	res.expect(t, 0)
	r := decodeJSON[validationReport](t, res.stdout)
	if !r.Valid {
		t.Fatalf("defaults have errors:\n%s", issueMessages(r.Errors))
	}
	// mariadb and mysql share 3306 by design: reported once, as a warning.
	if !strings.Contains(issueMessages(r.Warnings), "host port 3306 is used by mariadb, mysql") {
		t.Fatalf("warnings:\n%s", issueMessages(r.Warnings))
	}
}

func TestConfigValidateReportsEveryProblem(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(`defaultNetwork: net
prefix: sda
services:
  - name: postgres
    docker:
      imageName: postgres
      imagname: typo
      portMappings:
        - host: 5432
          container: 5432
        - host: 70000
          container: 5432
        - hostIp: localhost
          host: 1234
          container: 1
      envVars:
        - PASSWORD={{.PASSWD}}
  - name: postgres
    docker:
      imageName: postgres
  - name: noimage
    docker:
      portMappings:
        - host: 5432
          container: 5432
  - name: dagu
    compose: ./dagu
  - name: missing
    compose: ./nowhere
  - name: Bad_Compose
    compose: ./dagu
`)
	res := h.run("config", "validate", "--json")
	res.expect(t, 1)
	r := decodeJSON[validationReport](t, res.stdout)

	errs := issueMessages(r.Errors)
	for _, want := range []string{
		"service 'postgres': portMappings[1].host 70000 is not a port",
		`service 'postgres': portMappings[2].hostIp "localhost" is not an IP address`,
		"service 'postgres': envVars[0]",
		"service 'postgres': duplicate service name",
		"service 'noimage': docker.imageName is empty",
		"service 'missing': compose path not found",
		"service 'Bad_Compose': compose project names may only contain lowercase",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("errors missing %q; got:\n%s", want, errs)
		}
	}
	if strings.Contains(errs, "service 'dagu'") {
		t.Errorf("valid compose service reported:\n%s", errs)
	}

	warns := issueMessages(r.Warnings)
	for _, want := range []string{"imagname", "host port 5432 is used by postgres, noimage"} {
		if !strings.Contains(warns, want) {
			t.Errorf("warnings missing %q; got:\n%s", want, warns)
		}
	}
}

func TestConfigValidateMissingFile(t *testing.T) {
	h := newHarness(t)
	h.cfgPath = filepath.Join(h.dir, "missing.yaml")
	h.run("config", "validate").expect(t, 1)
	if _, err := os.Stat(h.cfgPath); err == nil {
		t.Fatal("validate must not create the config file")
	}
}

// --- diff ----------------------------------------------------------------------

func TestConfigDiff(t *testing.T) {
	h := newHarness(t)
	res := h.run("config", "diff", "--json")
	res.expect(t, 0)
	d := decodeJSON[configDiff](t, res.stdout)

	if !slices.Contains(d.Missing, "mssql") || slices.Contains(d.Missing, "postgres") {
		t.Fatalf("missing = %v", d.Missing)
	}
	if !reflect.DeepEqual(d.Custom, []string{"dagu"}) {
		t.Fatalf("custom = %v", d.Custom)
	}
	var pg *serviceDiff
	for i := range d.Changed {
		if d.Changed[i].Name == "postgres" {
			pg = &d.Changed[i]
		}
	}
	if pg == nil {
		t.Fatalf("postgres not reported as changed: %+v", d.Changed)
	}
	if !slices.Contains(pg.Fields, fieldDiff{Field: "defaultVersion", Value: "16", Default: "latest"}) {
		t.Fatalf("postgres fields = %+v", pg.Fields)
	}

	var password *fieldDiff
	for i := range d.Settings {
		if d.Settings[i].Field == "defaultPassword" {
			password = &d.Settings[i]
		}
	}
	if password == nil || !password.Hidden || password.Value != "" || strings.Contains(res.stdout, "Default123++") {
		t.Fatalf("password must be reported without its value: %+v", d.Settings)
	}

	res = h.run("config", "diff")
	res.expect(t, 0)
	for _, want := range []string{"+ mssql", "~ postgres", "defaultVersion: 16 (default: latest)", "* dagu", "defaultPassword: changed from the default"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("text diff missing %q:\n%s", want, res.stdout)
		}
	}
}

func TestConfigDiffOfDefaultsIsEmpty(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(string(defaultCfgFile))
	res := h.run("config", "diff")
	res.expect(t, 0)
	if !strings.Contains(res.stdout, "No differences") {
		t.Fatalf("stdout = %q", res.stdout)
	}
}

// --- reset ---------------------------------------------------------------------

func TestConfigResetAddsMissingDefaultsKeepingUserContent(t *testing.T) {
	h := newHarness(t)
	h.writeConfig("# my comment\n" + testConfig)
	h.answer(true)

	res := h.run("config", "reset")
	res.expect(t, 0)
	if len(h.prompts) != 1 || !strings.Contains(h.prompts[0], "add mssql") {
		t.Fatalf("prompts = %q", h.prompts)
	}

	got := h.readConfig()
	if !strings.Contains(got, "# my comment") || !strings.Contains(got, "source: '{{.NAME}}'") {
		t.Fatalf("comments/quoting lost:\n%s", got[:300])
	}
	cfg, _, err := parseConfig([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GetServiceByName("postgres").Version != "16" {
		t.Fatal("existing postgres customisation was overwritten")
	}
	if !cfg.ServiceExists("dagu") || !cfg.ServiceExists("mssql") || !cfg.ServiceExists("portainer") {
		t.Fatalf("services = %v", cfg.GetAllServiceNames())
	}
	if cfg.Password != "Default123++" {
		t.Fatalf("settings changed: %+v", cfg)
	}

	backup, err := os.ReadFile(h.cfgPath + ".bak")
	if err != nil || string(backup) != "# my comment\n"+testConfig {
		t.Fatalf("backup = %q, %v", backup, err)
	}

	// Nothing left to add: no prompt, no write.
	res = h.run("config", "reset")
	res.expect(t, 0)
	if !strings.Contains(res.stdout, "nothing to do") {
		t.Fatalf("stdout = %q", res.stdout)
	}
}

func TestConfigResetDeclinedLeavesFileAlone(t *testing.T) {
	h := newHarness(t)
	h.answer(false)
	h.run("config", "reset").expect(t, 0)
	if h.readConfig() != testConfig {
		t.Fatal("config changed after declining")
	}
	if _, err := os.Stat(h.cfgPath + ".bak"); err == nil {
		t.Fatal("backup written after declining")
	}
}

func TestConfigResetRestoresNamedService(t *testing.T) {
	h := newHarness(t)
	res := h.run("config", "reset", "postgres", "-y", "--json")
	res.expect(t, 0)
	out := decodeJSON[map[string]any](t, res.stdout)
	if !reflect.DeepEqual(out["restored"], []any{"postgres"}) || !reflect.DeepEqual(out["added"], []any{}) {
		t.Fatalf("json = %v", out)
	}

	cfg, _, err := parseConfig([]byte(h.readConfig()))
	if err != nil {
		t.Fatal(err)
	}
	names := cfg.GetAllServiceNames()
	if !reflect.DeepEqual(names, []string{"postgres", "redis", "dagu"}) {
		t.Fatalf("services = %v (order and others must be kept)", names)
	}
	if v := cfg.GetServiceByName("postgres").Version; v != "latest" {
		t.Fatalf("postgres version = %q, want default", v)
	}
}

func TestConfigResetRejectsUnknownService(t *testing.T) {
	h := newHarness(t)
	res := h.run("config", "reset", "dagu", "-y")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "not a default service") || h.readConfig() != testConfig {
		t.Fatalf("stderr = %q", res.stderr)
	}
	h.run("config", "reset", "postgres", "--all", "-y").expect(t, 1)
}

func TestConfigResetAll(t *testing.T) {
	h := newHarness(t)
	h.run("config", "reset", "--all", "-y").expect(t, 0)
	if h.readConfig() != string(defaultCfgFile) {
		t.Fatal("config is not the embedded default")
	}
}

func TestConfigResetJSONRequiresYes(t *testing.T) {
	h := newHarness(t)
	h.run("config", "reset", "--json").expect(t, 1)
	if h.readConfig() != testConfig {
		t.Fatal("config changed without -y in JSON mode")
	}
}

func TestMergeDefaultsIntoEmptyServicesMatchesDefaults(t *testing.T) {
	out, added, _, err := mergeDefaults([]byte("defaultNetwork: simple-docker-apps\ndefaultPassword: Start123++\nprefix: sda\nservices:\n"), defaultCfgFile, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := parseConfig(out)
	if err != nil {
		t.Fatal(err)
	}
	want, err := defaultConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("merging every default into an empty list does not reproduce the defaults")
	}
	if len(added) != len(want.Services) {
		t.Fatalf("added %d services, want %d", len(added), len(want.Services))
	}
}

func TestMergeDefaultsKeepsCRLF(t *testing.T) {
	out, _, _, err := mergeDefaults([]byte("prefix: sda\r\nservices: []\r\n"), defaultCfgFile, []string{"redis"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(out), "\n") != strings.Count(string(out), "\r\n") {
		t.Fatal("line endings were not kept as CRLF")
	}
}
