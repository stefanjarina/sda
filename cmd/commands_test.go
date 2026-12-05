package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/viper"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/docker/dockertest"
	"github.com/stefanjarina/sda/internal/utils"
)

const testConfig = `defaultNetwork: sda-net
defaultPassword: Default123++
prefix: sda
services:
  - name: postgres
    outputName: PostgreSQL
    defaultVersion: "16"
    hasPassword: true
    docker:
      imageName: postgres
      portMappings:
        - host: 5432
          container: 5432
      volumes:
        - source: '{{.NAME}}'
          target: /var/lib/postgresql
          isNamed: true
      envVars:
        - POSTGRES_PASSWORD={{.PASSWORD}}
    hasCliConnect: true
    cliConnectCommand: psql -U postgres
    connectionString: 'postgresql://postgres:{{.PASSWORD}}@{{.HOST}}:{{.PORT}}/postgres'
  - name: redis
    outputName: Redis
    defaultVersion: "7"
    docker:
      imageName: redis
  - name: dagu
    outputName: Dagu
    compose: ./dagu
`

// harness runs sda commands end to end - real cobra tree, real config file -
// with docker replaced by a FakeRunner and prompts answered from a script.
type harness struct {
	t       *testing.T
	dir     string
	cfgPath string
	fake    *dockertest.FakeRunner
	answers []bool
	prompts []string
}

type result struct {
	code   int
	stdout string
	stderr string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	h := &harness{t: t, dir: dir, cfgPath: filepath.Join(dir, "sda.yaml"), fake: &dockertest.FakeRunner{}}

	if err := os.WriteFile(h.cfgPath, []byte(testConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "dagu"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dagu", "docker-compose.yml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldClient, oldConfirm := newDockerClient, confirm
	newDockerClient = func() (*docker.Api, error) {
		return docker.NewWithRunner(&config.CONFIG, h.fake)
	}
	confirm = func(question string) (bool, error) {
		if utils.JSONMode() {
			return utils.Confirm(question) // refuses without prompting
		}
		h.prompts = append(h.prompts, question)
		if len(h.answers) == 0 {
			t.Errorf("unexpected prompt %q", question)
			return false, nil
		}
		answer := h.answers[0]
		h.answers = h.answers[1:]
		return answer, nil
	}
	t.Cleanup(func() {
		newDockerClient, confirm = oldClient, oldConfirm
		viper.Reset()
		config.CONFIG = config.Config{}
	})
	return h
}

// answer queues replies for the next confirmation prompts.
func (h *harness) answer(answers ...bool) *harness {
	h.answers = append(h.answers, answers...)
	return h
}

func (h *harness) run(args ...string) result {
	h.t.Helper()
	viper.Reset()
	root := newRootCmd()
	// --config goes before a "--" so it is not passed on as part of an
	// exec'd command.
	cfg := []string{"--config", h.cfgPath}
	if i := slices.Index(args, "--"); i >= 0 {
		args = slices.Concat(args[:i], cfg, args[i:])
	} else {
		args = append(args, cfg...)
	}

	var res result
	res.stdout, res.stderr = captureOutput(h.t, func() {
		res.code = execute(root, args)
	})
	return res
}

func (h *harness) composeFile() string {
	return filepath.Join(h.dir, "dagu", "docker-compose.yml")
}

// captureOutput runs fn with os.Stdout and os.Stderr redirected to pipes.
func captureOutput(t *testing.T, fn func()) (string, string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW

	var stdout, stderr bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = io.Copy(&stdout, outR) }()
	go func() { defer wg.Done(); _, _ = io.Copy(&stderr, errR) }()

	defer func() {
		os.Stdout, os.Stderr = oldOut, oldErr
		_ = outW.Close()
		_ = errW.Close()
		wg.Wait()
	}()
	fn()
	os.Stdout, os.Stderr = oldOut, oldErr
	_ = outW.Close()
	_ = errW.Close()
	wg.Wait()
	return stdout.String(), stderr.String()
}

func (r result) expect(t *testing.T, code int) {
	t.Helper()
	if r.code != code {
		t.Fatalf("exit code = %d, want %d\nstdout: %s\nstderr: %s", r.code, code, r.stdout, r.stderr)
	}
}

func decodeJSON[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("stdout is not a single JSON document: %v\n%s", err, s)
	}
	return v
}

func psPostgres(state, status string) string {
	return dockertest.PsLine("sda-postgres", "postgres:16", state, status, "sda.managed=true", "sda.service=postgres", "sda.prefix=sda")
}

func psRedis(state, status string) string {
	return dockertest.PsLine("sda-redis", "redis:7", state, status, "sda.managed=true", "sda.service=redis", "sda.prefix=sda")
}

// --- create ---------------------------------------------------------------

func TestCreateWithoutServiceListsAvailable(t *testing.T) {
	h := newHarness(t)
	res := h.run("create")
	res.expect(t, 0)
	for _, want := range []string{"Available services:", "postgres", "redis", "dagu", "sda create <service>"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, res.stdout)
		}
	}
	if calls := h.fake.Calls(); len(calls) != 0 {
		t.Errorf("bare create must not invoke docker, got %v", calls)
	}

	res = h.run("create", "--json")
	res.expect(t, 0)
	services := decodeJSON[[]docker.ServiceInfo](t, res.stdout)
	var names []string
	for _, s := range services {
		names = append(names, s.Name)
	}
	if want := []string{"postgres", "redis", "dagu"}; !reflect.DeepEqual(names, want) {
		t.Errorf("JSON names = %v, want %v", names, want)
	}

	h.run("create", "postgres", "redis").expect(t, 1)
}

func TestCreateDockerService(t *testing.T) {
	h := newHarness(t)
	res := h.run("create", "postgres", "-y")
	res.expect(t, 0)

	got := h.fake.Commands()
	want := []string{"ps", "ps", "network inspect sda-net", "ps", "image inspect postgres:16", "create", "start sda-postgres"}
	if len(got) != len(want) {
		t.Fatalf("calls = %q", got)
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w) {
			t.Errorf("call %d = %q, want prefix %q", i, got[i], w)
		}
	}
	create := h.fake.CallsWith("create")[0]
	for _, tok := range []string{"--network", "sda-net", "POSTGRES_PASSWORD=Default123++", "5432:5432", "postgres:16"} {
		if !slices.Contains(create, tok) {
			t.Errorf("create argv %q lacks %q", create, tok)
		}
	}
	if !strings.Contains(res.stdout, "Started service 'PostgreSQL'") {
		t.Errorf("stdout = %q", res.stdout)
	}
}

func TestCreatePrintsConnectionString(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	h := newHarness(t)
	res := h.run("create", "postgres", "-y", "-p", "Secret1!", "--port", "6000:5432")
	res.expect(t, 0)
	if want := "Connection string: postgresql://postgres:Secret1!@localhost:6000/postgres"; !strings.Contains(res.stdout, want) {
		t.Errorf("stdout = %q, want %q", res.stdout, want)
	}

	h = newHarness(t)
	res = h.run("create", "postgres", "-y", "--json")
	res.expect(t, 0)
	doc := decodeJSON[map[string]any](t, res.stdout)
	if doc["connectionString"] != "postgresql://postgres:Default123++@localhost:5432/postgres" {
		t.Errorf("JSON = %v", doc)
	}

	// Services without a template print nothing extra.
	h = newHarness(t)
	res = h.run("create", "redis", "-y", "--json")
	res.expect(t, 0)
	if _, ok := decodeJSON[map[string]any](t, res.stdout)["connectionString"]; ok {
		t.Errorf("redis JSON has a connectionString: %s", res.stdout)
	}
}

func TestCreateAppliesFlagOverrides(t *testing.T) {
	h := newHarness(t)
	h.run("create", "postgres", "-y", "--no-start", "--version", "15", "-p", "Secret1!",
		"--port", "127.0.0.1:6000:5432", "--env", "A=b", "--volume", "pgdata:/data:ro", "--network", "other").expect(t, 0)

	create := h.fake.CallsWith("create")[0]
	for _, tok := range []string{"127.0.0.1:6000:5432", "A=b", "pgdata:/data:ro", "other", "postgres:15"} {
		if !slices.Contains(create, tok) {
			t.Errorf("create argv %q lacks %q", create, tok)
		}
	}
	if h.fake.Called("start") {
		t.Error("--no-start still started the container")
	}
	if h.fake.Called("network", "inspect", "sda-net") {
		t.Error("default network checked despite --network")
	}
}

func TestCreateRejectsInvalidInputBeforeDocker(t *testing.T) {
	cases := map[string][]string{
		"unknown service":        {"create", "nope", "-y"},
		"volumes needs recreate": {"create", "postgres", "--volumes", "-y"},
		"bad port":               {"create", "postgres", "--port", "99999:1", "-y"},
		"bad volume":             {"create", "postgres", "--volume", "data", "-y"},
		"bad env":                {"create", "postgres", "--env", "1BAD=x", "-y"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			res := h.run(args...)
			res.expect(t, 1)
			if res.stderr == "" {
				t.Error("no error message")
			}
			if strings.Contains(res.stderr, "--help") {
				t.Errorf("runtime validation error should not point at usage: %q", res.stderr)
			}
			if n := len(h.fake.Calls()); n != 0 {
				t.Errorf("docker invoked %d times: %q", n, h.fake.Commands())
			}
		})
	}
}

// psMysqlOn5432 is a running sda container publishing postgres' default port.
func psMysqlOn5432() string {
	return `{"ID":"id","Names":"sda-mysql","Image":"mysql:8","Ports":"0.0.0.0:5432->3306/tcp","Status":"Up","State":"running","Labels":"sda.managed=true,sda.service=mysql,sda.prefix=sda"}` + "\n"
}

func TestCreatePortConflictFailsBeforePrompts(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "status=running").Returns(psMysqlOn5432())

	res := h.run("create", "postgres")
	res.expect(t, 1)
	for _, s := range []string{"port 5432", "service 'mysql'", "--port <HOST>:5432"} {
		if !strings.Contains(res.stderr, s) {
			t.Errorf("stderr %q lacks %q", res.stderr, s)
		}
	}
	if len(h.prompts) != 0 {
		t.Errorf("prompted despite conflict: %q", h.prompts)
	}
	if h.fake.Called("create") || h.fake.Called("network") {
		t.Errorf("docker changed after conflict: %q", h.fake.Commands())
	}
}

func TestCreatePortOverrideAvoidsConflict(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "status=running").Returns(psMysqlOn5432())

	h.run("create", "postgres", "-y", "--port", "5433:5432").expect(t, 0)
	if !h.fake.Called("start", "sda-postgres") {
		t.Errorf("not started: %q", h.fake.Commands())
	}
}

func TestCreateNoStartSkipsPortCheck(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "status=running").Returns(psMysqlOn5432())

	h.run("create", "postgres", "-y", "--no-start").expect(t, 0)
	if h.fake.Called("ps", "status=running") {
		t.Error("port check ran with --no-start")
	}
}

func TestCreateExistingNeedsRecreate(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))

	res := h.run("create", "postgres", "-y")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "already exists. Use --recreate") {
		t.Errorf("stderr = %q", res.stderr)
	}
	if h.fake.Called("create") {
		t.Error("container created anyway")
	}
}

func TestCreateRecreateWithVolumes(t *testing.T) {
	h := newHarness(t).answer(true)
	// Exists before rm; gone when Create re-checks after removal.
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("exited", "Exited (0)")).Times(1)

	res := h.run("create", "postgres", "--recreate", "--volumes")
	res.expect(t, 0)

	if len(h.prompts) != 1 || !strings.Contains(h.prompts[0], "This will remove all data") {
		t.Fatalf("prompts = %q", h.prompts)
	}
	cmds := strings.Join(h.fake.Commands(), "\n")
	order := []string{"rm --force --volumes sda-postgres", "volume rm --force sda-postgres", "create --name sda-postgres", "start sda-postgres"}
	last := -1
	for _, c := range order {
		i := strings.Index(cmds, c)
		if i <= last {
			t.Fatalf("expected %q in order %q, got\n%s", c, order, cmds)
		}
		last = i
	}
}

func TestCreateDeclinedLeavesServiceUntouched(t *testing.T) {
	h := newHarness(t).answer(false)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))

	res := h.run("create", "postgres", "--recreate")
	res.expect(t, 0)
	if strings.Contains(res.stdout, "service 'PostgreSQL'") || res.stderr != "" {
		t.Errorf("cancel should report no result or error, got %q / %q", res.stdout, res.stderr)
	}
	if h.fake.Called("rm") || h.fake.Called("create") {
		t.Errorf("destructive calls after decline: %q", h.fake.Commands())
	}
}

func TestCreateJSONWithoutYesRefusesToPrompt(t *testing.T) {
	h := newHarness(t)
	res := h.run("create", "postgres", "--json")
	res.expect(t, 1)
	doc := decodeJSON[map[string]string](t, res.stdout)
	if !strings.Contains(doc["error"], "--json requires -y") {
		t.Errorf("error = %q", doc["error"])
	}
	if h.fake.Called("create") {
		t.Error("container created without confirmation")
	}
}

func TestCreateMissingNetwork(t *testing.T) {
	t.Run("declined", func(t *testing.T) {
		h := newHarness(t).answer(true, false)
		h.fake.On("network", "inspect").Fails("Error: No such network: sda-net")

		res := h.run("create", "postgres")
		res.expect(t, 1)
		if !strings.Contains(res.stderr, "network must exist") {
			t.Errorf("stderr = %q", res.stderr)
		}
		if h.fake.Called("network", "create") || h.fake.Called("create", "--name") {
			t.Errorf("unexpected calls %q", h.fake.Commands())
		}
	})
	t.Run("yes creates it", func(t *testing.T) {
		h := newHarness(t)
		h.fake.On("network", "inspect").Fails("Error: No such network: sda-net")

		h.run("create", "postgres", "-y").expect(t, 0)
		if !h.fake.Called("network", "create", "sda-net") {
			t.Errorf("network not created: %q", h.fake.Commands())
		}
	})
}

func TestCreateComposeService(t *testing.T) {
	h := newHarness(t)
	prefix := "compose -f " + h.composeFile() + " -p dagu "

	res := h.run("create", "dagu", "--build", "-y")
	res.expect(t, 0)
	if got := h.fake.Commands(); len(got) != 1 || got[0] != prefix+"up --detach --remove-orphans --build" {
		t.Fatalf("calls = %q", got)
	}
	if !strings.Contains(res.stdout, "Created and started service 'dagu'") {
		t.Errorf("stdout = %q", res.stdout)
	}

	h = newHarness(t).answer(true)
	prefix = "compose -f " + h.composeFile() + " -p dagu "
	h.run("create", "dagu", "--recreate", "--volumes").expect(t, 0)
	want := []string{prefix + "down --remove-orphans --volumes", prefix + "up --detach --remove-orphans --force-recreate"}
	if got := h.fake.Commands(); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls\n got %q\nwant %q", got, want)
	}
}

// --- start / stop ---------------------------------------------------------

func TestStartSingle(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("exited", "Exited (0)"))

	res := h.run("start", "postgres")
	res.expect(t, 0)
	if !h.fake.Called("start", "sda-postgres") || res.stdout != "Started service 'postgres'\n" {
		t.Errorf("calls %q stdout %q", h.fake.Commands(), res.stdout)
	}
}

func TestStartMissingContainer(t *testing.T) {
	h := newHarness(t)
	res := h.run("start", "postgres")
	res.expect(t, 1)
	if strings.TrimSpace(res.stderr) != "Service 'postgres' not found" {
		t.Errorf("stderr = %q", res.stderr)
	}
	if h.fake.Called("start") {
		t.Error("started a missing container")
	}
}

func TestStartComposeSingle(t *testing.T) {
	h := newHarness(t)
	h.run("start", "dagu").expect(t, 0)
	if want := "compose -f " + h.composeFile() + " -p dagu start"; h.fake.Commands()[0] != want {
		t.Errorf("calls = %q", h.fake.Commands())
	}
}

func TestStartAllConfirmsThenStartsEverything(t *testing.T) {
	h := newHarness(t).answer(true)
	h.fake.On("ps").Returns(psPostgres("exited", "Exited (0)") + psRedis("exited", "Exited (0)"))
	h.fake.On("compose", "ls").Returns(`[{"Name":"dagu","Status":"exited(1)"}]`)

	res := h.run("start", "--all")
	res.expect(t, 0)
	if len(h.prompts) != 1 || !strings.Contains(h.prompts[0], "(postgres, redis, dagu)") {
		t.Fatalf("prompts = %q", h.prompts)
	}
	for _, c := range [][]string{{"start", "sda-postgres"}, {"start", "sda-redis"}, {"-p", "dagu", "start"}} {
		if !h.fake.Called(c...) {
			t.Errorf("missing call %q in %q", c, h.fake.Commands())
		}
	}
	if strings.Count(res.stdout, "Started service") != 3 {
		t.Errorf("stdout = %q", res.stdout)
	}
}

func TestStopAllJSONPartialFailure(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps").Returns(psPostgres("running", "Up") + psRedis("running", "Up"))
	h.fake.On("stop", "sda-redis").Fails("Error response from daemon: boom")

	res := h.run("stop", "--all", "--json", "-y")
	res.expect(t, 1)
	doc := decodeJSON[bulkDocument](t, res.stdout)
	if !reflect.DeepEqual(doc.OK, []string{"postgres"}) || len(doc.Failed) != 1 || doc.Failed[0].Service != "redis" {
		t.Fatalf("doc = %+v", doc)
	}
	if res.stderr != "" {
		t.Errorf("JSON mode wrote to stderr: %q", res.stderr)
	}
}

func TestStopAllTextPartialFailure(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps").Returns(psPostgres("running", "Up") + psRedis("running", "Up"))
	h.fake.On("stop", "sda-redis").Fails("boom")

	res := h.run("stop", "--running", "-y")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "Failed to stop: redis") || !strings.Contains(res.stdout, "Stopped service 'postgres'") {
		t.Errorf("stdout %q stderr %q", res.stdout, res.stderr)
	}
}

func TestBulkNothingToDo(t *testing.T) {
	h := newHarness(t)
	res := h.run("stop", "--running", "--json", "-y")
	res.expect(t, 0)
	doc := decodeJSON[bulkDocument](t, res.stdout)
	if len(doc.OK) != 0 || len(doc.Failed) != 0 {
		t.Errorf("doc = %+v", doc)
	}
}

func TestBulkRejectsNoOpSelector(t *testing.T) {
	h := newHarness(t)
	res := h.run("stop", "--stopped", "-y")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "cannot use --stopped with stop") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

// --- remove ---------------------------------------------------------------

func TestRemoveWithVolumes(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("exited", "Exited (0)"))

	h.run("remove", "postgres", "--volumes", "-y").expect(t, 0)
	want := []string{"rm --force --volumes sda-postgres", "volume rm --force sda-postgres"}
	if got := h.fake.Commands()[1:]; !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %q", got)
	}
}

func TestRemoveVolumeFailureIsAWarning(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("exited", "Exited (0)"))
	h.fake.On("volume", "rm").Fails("volume is in use")

	res := h.run("remove", "postgres", "--volumes", "--json", "-y")
	res.expect(t, 0)
	doc := decodeJSON[map[string]any](t, res.stdout)
	if doc["ok"] != true || doc["warnings"] == nil {
		t.Errorf("doc = %v", doc)
	}
}

func TestRemoveDeclined(t *testing.T) {
	h := newHarness(t).answer(false)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("exited", "Exited (0)"))

	h.run("remove", "postgres").expect(t, 0)
	if h.fake.Called("rm") {
		t.Error("removed after decline")
	}
}

func TestRemoveAllWithVolumes(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps").Returns(psPostgres("exited", "Exited (0)") + psRedis("running", "Up"))
	h.fake.On("compose", "ls").Returns(`[{"Name":"dagu","Status":"running(1)"}]`)

	h.run("remove", "--all", "--volumes", "-y").expect(t, 0)
	for _, c := range [][]string{
		{"rm", "--volumes", "sda-postgres"},
		{"rm", "--volumes", "sda-redis"},
		{"-p", "dagu", "down", "--volumes"},
		{"volume", "rm", "sda-postgres"},
	} {
		if !h.fake.Called(c...) {
			t.Errorf("missing call %q in %q", c, h.fake.Commands())
		}
	}
}

// --- list / show / logs / connect ------------------------------------------

func TestListJSON(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps").Returns(psPostgres("running", "Up 3 minutes"))
	h.fake.On("compose", "ls").Returns(`[{"Name":"dagu","Status":"running(2)"}]`)

	res := h.run("list", "--format", "json")
	res.expect(t, 0)
	services := decodeJSON[[]docker.ServiceInfo](t, res.stdout)
	if len(services) != 2 || services[0].Name != "postgres" || !services[1].Compose {
		t.Fatalf("services = %+v", services)
	}
	if !h.fake.Called("ps", "status=running") {
		t.Error("list did not default to running")
	}
}

func TestListTable(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps").Returns(psPostgres("exited", "Exited (0) 1 hour ago"))

	res := h.run("list", "--stopped")
	res.expect(t, 0)
	lines := strings.Split(strings.TrimSpace(res.stdout), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "NAME") || !strings.Contains(lines[1], "stopped") {
		t.Fatalf("table:\n%s", res.stdout)
	}
	if strings.Contains(res.stdout, "\x1b[") {
		t.Error("colors written to a non-terminal")
	}
}

func TestListEmptyJSONIsArray(t *testing.T) {
	h := newHarness(t)
	res := h.run("list", "--json")
	res.expect(t, 0)
	if strings.TrimSpace(res.stdout) != "[]" {
		t.Errorf("stdout = %q", res.stdout)
	}
}

func TestListConflictingModes(t *testing.T) {
	h := newHarness(t)
	h.run("list", "-a", "-r").expect(t, 1)
	if len(h.fake.Calls()) != 0 {
		t.Error("docker invoked for invalid flags")
	}
}

func TestListDaemonDown(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps").Fails("Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?")

	res := h.run("list")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, docker.ErrDaemonNotRunning.Error()) {
		t.Errorf("stderr = %q", res.stderr)
	}
}

// postgresBindings is `docker inspect` HostConfig.PortBindings for a postgres
// container created with --port 6000:5432.
const postgresBindings = `{"5432/tcp":[{"HostIp":"","HostPort":"6000"}]}`

func TestShow(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))
	h.fake.On("inspect", "sda-postgres").Returns(postgresBindings)

	res := h.run("show", "postgres", "--format", "json")
	res.expect(t, 0)
	info := decodeJSON[docker.ServiceInfo](t, res.stdout)
	if info.ContainerName != "sda-postgres" || info.Version != "16" {
		t.Errorf("info = %+v", info)
	}
	if want := "postgresql://postgres:Default123++@localhost:6000/postgres"; info.ConnectionString != want {
		t.Errorf("connectionString = %q, want %q", info.ConnectionString, want)
	}

	res = h.run("show", "postgres", "-p", "Other1!")
	res.expect(t, 0)
	if want := "Connection String: postgresql://postgres:Other1!@localhost:6000/postgres"; !strings.Contains(res.stdout, want) {
		t.Errorf("stdout = %q, want %q", res.stdout, want)
	}

	res = h.run("show", "dagu")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "compose service") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestLogs(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))

	h.run("logs", "postgres", "--tail", "5", "--timestamps").expect(t, 0)
	if !h.fake.Called("logs", "--tail", "5", "--timestamps", "sda-postgres") {
		t.Errorf("calls = %q", h.fake.Commands())
	}

	h.run("logs", "dagu", "-f").expect(t, 0)
	if !h.fake.Called("-p", "dagu", "logs", "--follow") {
		t.Errorf("calls = %q", h.fake.Commands())
	}
}

func TestConnect(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))

	h.run("connect", "postgres").expect(t, 0)
	want := []string{"exec", "-it", "sda-postgres", "psql", "-U", "postgres"}
	if got := h.fake.CallsWith("exec"); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("exec calls = %q", got)
	}

	res := h.run("connect", "redis")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "Service 'redis' not found") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

// --- restart --------------------------------------------------------------

func TestRestart(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))

	res := h.run("restart", "postgres")
	res.expect(t, 0)
	if !h.fake.Called("restart", "sda-postgres") || !strings.Contains(res.stdout, "Restarted service 'postgres'") {
		t.Errorf("calls %q stdout %q", h.fake.Commands(), res.stdout)
	}

	res = h.run("restart", "redis")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "Service 'redis' not found") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestRestartCompose(t *testing.T) {
	h := newHarness(t)
	h.run("restart", "dagu").expect(t, 0)
	if want := "compose -f " + h.composeFile() + " -p dagu restart"; h.fake.Commands()[0] != want {
		t.Errorf("calls = %q", h.fake.Commands())
	}
}

func TestRestartRunningBulk(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps").Returns(psPostgres("running", "Up") + psRedis("running", "Up"))
	h.fake.On("compose", "ls").Returns(`[{"Name":"dagu","Status":"running(1)"}]`)

	res := h.run("restart", "--running", "--json", "-y")
	res.expect(t, 0)
	doc := decodeJSON[bulkDocument](t, res.stdout)
	if !reflect.DeepEqual(doc.OK, []string{"postgres", "redis", "dagu"}) {
		t.Errorf("doc = %+v", doc)
	}
	for _, c := range [][]string{{"restart", "sda-postgres"}, {"restart", "sda-redis"}, {"-p", "dagu", "restart"}} {
		if !h.fake.Called(c...) {
			t.Errorf("missing call %q in %q", c, h.fake.Commands())
		}
	}
}

func TestRestartRejectsStopped(t *testing.T) {
	h := newHarness(t)
	res := h.run("restart", "--stopped", "-y")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "cannot use --stopped with restart") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

// --- exec -----------------------------------------------------------------

func TestExec(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))

	h.run("exec", "postgres", "--", "psql", "-U", "postgres", "-c", `\l`).expect(t, 0)
	want := []string{"exec", "-i", "sda-postgres", "psql", "-U", "postgres", "-c", `\l`}
	if got := h.fake.CallsWith("exec"); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("exec calls = %q", got)
	}
}

func TestExecAllocatesTTYOnTerminal(t *testing.T) {
	old := stdioIsTerminal
	stdioIsTerminal = func() bool { return true }
	t.Cleanup(func() { stdioIsTerminal = old })

	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))
	h.run("exec", "postgres", "--", "bash").expect(t, 0)
	if !h.fake.Called("exec", "-it", "sda-postgres", "bash") {
		t.Errorf("calls = %q", h.fake.Commands())
	}
}

func TestExecRefusals(t *testing.T) {
	tests := []struct {
		name string
		ps   string
		args []string
		want string
	}{
		{"no command", "", []string{"exec", "postgres"}, "requires a command to run"},
		{"no args", "", []string{"exec"}, "requires a service and a command"},
		{"two services", "", []string{"exec", "postgres", "redis", "--", "ls"}, "exactly one service before '--'"},
		{"unknown", "", []string{"exec", "nope", "--", "ls"}, "not in the list of available services"},
		{"compose", "", []string{"exec", "dagu", "--", "ls"}, "Exec is not yet supported for compose services"},
		{"missing", "", []string{"exec", "postgres", "--", "ls"}, "Service 'postgres' not found"},
		{"stopped", psPostgres("exited", "Exited (0)"), []string{"exec", "postgres", "--", "ls"}, "Service 'postgres' is not running"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			if tt.ps != "" {
				h.fake.On("ps", "name=sda-postgres").Returns(tt.ps)
			}
			res := h.run(tt.args...)
			res.expect(t, 1)
			if !strings.Contains(res.stderr, tt.want) {
				t.Errorf("stderr = %q, want %q", res.stderr, tt.want)
			}
			if h.fake.Called("exec") {
				t.Errorf("docker exec ran: %q", h.fake.Commands())
			}
		})
	}
}

func TestExitCodeErrorSetsStatusSilently(t *testing.T) {
	var code int
	stdout, stderr := captureOutput(t, func() {
		code = handleError(nil, exitCodeError{code: 3}, true)
	})
	if code != 3 || stdout != "" || stderr != "" {
		t.Errorf("code %d stdout %q stderr %q", code, stdout, stderr)
	}
}

// --- error handling -------------------------------------------------------

func TestUsageErrorPointsAtHelp(t *testing.T) {
	h := newHarness(t)
	res := h.run("start")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "accepts 1 arg(s)") || !strings.Contains(res.stderr, "Run 'sda start --help' for usage.") {
		t.Errorf("stderr = %q", res.stderr)
	}

	res = h.run("start", "--json")
	res.expect(t, 1)
	doc := decodeJSON[map[string]string](t, res.stdout)
	if !strings.Contains(doc["error"], "accepts 1 arg(s)") {
		t.Errorf("doc = %v", doc)
	}
	if strings.Contains(res.stderr, "--help") {
		t.Errorf("usage hint in JSON mode: %q", res.stderr)
	}
}

func TestUnknownFlagIsReported(t *testing.T) {
	h := newHarness(t)
	res := h.run("list", "--bogus")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "unknown flag: --bogus") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestMissingConfigFile(t *testing.T) {
	h := newHarness(t)
	h.cfgPath = filepath.Join(h.dir, "missing.yaml")
	res := h.run("list")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "Config file not found") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestHandleErrorCancelled(t *testing.T) {
	viper.Reset()
	defer viper.Reset()

	var code int
	stdout, _ := captureOutput(t, func() { code = handleError(nil, errCancelled, true) })
	if code != 0 || stdout != "" {
		t.Errorf("text cancel: code %d stdout %q", code, stdout)
	}

	viper.Set("json", true)
	stdout, _ = captureOutput(t, func() { code = handleError(nil, errCancelled, true) })
	doc := decodeJSON[map[string]any](t, stdout)
	if code != 1 || doc["ok"] != false || doc["message"] != "cancelled" {
		t.Errorf("json cancel: code %d doc %v", code, doc)
	}

	stdout, _ = captureOutput(t, func() { code = handleError(nil, errors.Join(errReported), true) })
	if code != 1 || stdout != "" {
		t.Errorf("reported: code %d stdout %q", code, stdout)
	}
}
