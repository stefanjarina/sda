package compose_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stefanjarina/sda/internal/catalog"
	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/compose/dockertest"
	"github.com/stefanjarina/sda/internal/config"
)

const daemonDown = "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"

func fixture(name string) string {
	return filepath.Join("..", "..", "test", "fixtures", "compose", name)
}

// env is a config dir after the first run (postgres, redis from the
// embedded catalog) plus a custom multi-member stack.
type env struct {
	t      *testing.T
	dir    string
	global *config.Global
	fake   *dockertest.FakeRunner
	engine *compose.Engine
}

const stackCompose = `services:
  web:
    image: nginx:1
    ports:
      - "${SDA_PORT_WEB_80:-8080}:80"
  api:
    image: api:1
    ports:
      - "${SDA_PORT_API_3000:-3000}:3000"
      - "9000:9000"
  db:
    image: postgres:16
    expose: ["5432"]
`

const stackMeta = `name: Stack
primary: web
entry: [api]
connect:
  - member: db
    cli: psql -U postgres
endpoints:
  - name: web
    url: 'http://{{.HOST}}:{{port 80}}'
  - name: api
    member: api
    url: 'http://{{.NAME}}:3000 via {{.HOST}}:{{port "api" 3000}}'
  - name: db
    member: db
    url: 'postgresql://postgres:{{env "DB_PASSWORD"}}@{{.NAME}}:5432'
`

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	if _, err := config.Initialize(filepath.Join(dir, config.GlobalFileName), catalog.Embedded(), "test"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "services", "stack", "compose.yaml"), stackCompose)
	write(t, filepath.Join(dir, "services", "stack", "sda.yaml"), stackMeta)
	write(t, filepath.Join(dir, "services", "stack", ".env"), "DB_PASSWORD=fromdotenv\n")

	g := config.DefaultGlobal()
	g.Dir = dir
	fake := &dockertest.FakeRunner{}
	e, err := compose.NewWithRunner(&g, fake)
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, dir: dir, global: &g, fake: fake, engine: e}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func (e *env) service(name string) config.Service {
	e.t.Helper()
	svc, ok := config.LoadService(e.dir, name)
	if !ok {
		e.t.Fatalf("service %s not found", name)
	}
	return svc
}

func (e *env) prepare(name string, flags map[string]string) *compose.Project {
	e.t.Helper()
	p, err := e.engine.Prepare(e.service(name), flags)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) svcDir(name string) string {
	return filepath.Join(e.dir, "services", name)
}

func (e *env) generated(project string) string {
	return filepath.Join(e.engine.CacheDir, project, compose.GeneratedFileName)
}

func lastCall(t *testing.T, fake *dockertest.FakeRunner) dockertest.Call {
	t.Helper()
	calls := fake.Calls()
	if len(calls) == 0 {
		t.Fatal("no docker call recorded")
	}
	return calls[len(calls)-1]
}

func TestFileSetArgv(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	if err := e.engine.Start(p); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"compose", "--project-directory", e.svcDir("postgres"), "-p", "sda-postgres",
		"-f", filepath.Join(e.svcDir("postgres"), "compose.yaml"),
		"-f", e.generated("sda-postgres"),
		"start",
	}
	if got := lastCall(t, e.fake).Args; !slices.Equal(got, want) {
		t.Errorf("argv\n got %q\nwant %q", got, want)
	}

	// A local compose.override.yaml goes between the shipped and the generated file.
	write(t, filepath.Join(e.svcDir("postgres"), "compose.override.yaml"), "services: {}\n")
	p = e.prepare("postgres", nil)
	files := p.Files()
	if len(files) != 3 || filepath.Base(files[1]) != "compose.override.yaml" || files[2] != e.generated("sda-postgres") {
		t.Errorf("file set with override = %v", files)
	}
}

func TestMembersMergesOverride(t *testing.T) {
	e := newEnv(t)
	write(t, filepath.Join(e.svcDir("stack"), "compose.override.yaml"), "services:\n  web:\n    environment: {A: 1}\n  worker:\n    image: worker:1\n")
	members, err := compose.Members(e.service("stack"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"api", "db", "web", "worker"}
	if !slices.Equal(members, want) {
		t.Errorf("Members = %v, want %v", members, want)
	}
}

func TestProjectLookupPrecedence(t *testing.T) {
	e := newEnv(t)
	// Without environ or override.env, Lookup falls back to .env.
	p := e.prepare("stack", nil)
	if v, ok := p.Lookup("DB_PASSWORD"); !ok || v != "fromdotenv" {
		t.Errorf("Lookup(.env) = %q %v, want fromdotenv true", v, ok)
	}
	if _, ok := p.Lookup("MISSING"); ok {
		t.Error("Lookup(MISSING) ok")
	}

	// Inherited environ beats .env.
	e.engine.Environ = func() []string { return []string{"DB_PASSWORD=fromenviron", "SHELL_ONLY=yes"} }
	p = e.prepare("stack", nil)
	if v, ok := p.Lookup("DB_PASSWORD"); !ok || v != "fromenviron" {
		t.Errorf("Lookup(environ over .env) = %q %v, want fromenviron true", v, ok)
	}
	if v, ok := p.Lookup("SHELL_ONLY"); !ok || v != "yes" {
		t.Errorf("Lookup(SHELL_ONLY) = %q %v, want yes true", v, ok)
	}

	// override.env (p.Vars) beats inherited environ.
	write(t, filepath.Join(e.svcDir("stack"), config.OverrideEnvName), "DB_PASSWORD=fromoverride\n")
	p = e.prepare("stack", nil)
	if v, ok := p.Lookup("DB_PASSWORD"); !ok || v != "fromoverride" {
		t.Errorf("Lookup(override.env over environ) = %q %v, want fromoverride true", v, ok)
	}
}

func TestEnvironmentPriority(t *testing.T) {
	e := newEnv(t)
	e.engine.Environ = func() []string {
		return []string{"PATH=/bin", "SDA_PASSWORD=fromshell", "SDA_VERSION=shell", "OTHER=x"}
	}

	p := e.prepare("postgres", nil)
	if err := e.engine.Stop(p); err != nil {
		t.Fatal(err)
	}
	call := lastCall(t, e.fake)
	for key, want := range map[string]string{
		"PATH": "/bin", "OTHER": "x",
		"SDA_PASSWORD": "fromshell", // the shell overrides the built-in
		"SDA_PREFIX":   "sda", "SDA_SERVICE": "postgres",
	} {
		if got, ok := call.Getenv(key); !ok || got != want {
			t.Errorf("%s = %q (set %v), want %q", key, got, ok, want)
		}
	}

	// override.env beats the shell; flags beat override.env.
	write(t, filepath.Join(e.svcDir("postgres"), config.OverrideEnvName), "SDA_PASSWORD=fromfile\nSDA_VERSION=file\n")
	p = e.prepare("postgres", map[string]string{"SDA_VERSION": "flag"})
	if err := e.engine.Stop(p); err != nil {
		t.Fatal(err)
	}
	call = lastCall(t, e.fake)
	if v, _ := call.Getenv("SDA_PASSWORD"); v != "fromfile" {
		t.Errorf("SDA_PASSWORD = %q, want fromfile", v)
	}
	if v, _ := call.Getenv("SDA_VERSION"); v != "flag" {
		t.Errorf("SDA_VERSION = %q, want flag", v)
	}
	if n := strings.Count(strings.Join(call.Env, "\n"), "SDA_PASSWORD="); n != 1 {
		t.Errorf("SDA_PASSWORD appears %d times in the environment", n)
	}
	if p.Password() != "fromfile" {
		t.Errorf("Password() = %q", p.Password())
	}
}

func TestGeneratedOverrideSingleMember(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	data, err := os.ReadFile(p.GeneratedFile)
	if err != nil {
		t.Fatal(err)
	}
	want := compose.GeneratedHeader + `
services:
  "postgres":
    networks:
      default: {}
      sda:
        aliases: ["postgres"]
networks:
  sda:
    name: "simple-docker-apps"
    external: true
`
	if string(data) != want {
		t.Errorf("generated override\n got:\n%s\nwant:\n%s", data, want)
	}
}

func TestGeneratedOverrideMultiMember(t *testing.T) {
	e := newEnv(t)
	write(t, filepath.Join(e.svcDir("stack"), config.OverrideEnvName), "SDA_NETWORK=othernet\n")
	p := e.prepare("stack", nil)
	data, err := os.ReadFile(p.GeneratedFile)
	if err != nil {
		t.Fatal(err)
	}
	// primary first (Resolve prepends it), internal member db absent
	want := compose.GeneratedHeader + `
services:
  "web":
    networks:
      default: {}
      sda:
        aliases: ["stack-web", "stack"]
  "api":
    networks:
      default: {}
      sda:
        aliases: ["stack-api"]
networks:
  sda:
    name: "othernet"
    external: true
`
	if string(data) != want {
		t.Errorf("generated override\n got:\n%s\nwant:\n%s", data, want)
	}
	if p.Network != "othernet" {
		t.Errorf("Network = %s", p.Network)
	}
	if !slices.Equal(p.Members, []string{"api", "db", "web"}) {
		t.Errorf("Members = %v", p.Members)
	}
	if p.Alias("web") != "stack" || p.Alias("db") != "stack-db" {
		t.Errorf("aliases: %s %s", p.Alias("web"), p.Alias("db"))
	}
}

// A non-primary entry member named like the service keeps <s>-<m>: <s> is
// the primary's alias. The override and Project.Alias agree.
func TestGeneratedOverrideMemberNamedLikeService(t *testing.T) {
	meta := config.Meta{Primary: "web", Entry: []string{"web", "foo"}}
	got := string(compose.GenerateOverride("foo", meta, "net"))
	for _, want := range []string{
		"  \"web\":\n    networks:\n      default: {}\n      sda:\n        aliases: [\"foo-web\", \"foo\"]\n",
		"  \"foo\":\n    networks:\n      default: {}\n      sda:\n        aliases: [\"foo-foo\"]\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("override lacks\n%s\ngot:\n%s", want, got)
		}
	}
	if strings.Contains(got, "aliases: []") {
		t.Errorf("empty alias list:\n%s", got)
	}
	p := &compose.Project{Service: config.Service{Name: "foo"}, Meta: meta}
	if p.Alias("foo") != "foo-foo" || p.Alias("web") != "foo" {
		t.Errorf("Alias: foo=%s web=%s", p.Alias("foo"), p.Alias("web"))
	}
}

func TestGeneratedOverrideWrittenOnlyWhenChanged(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(p.GeneratedFile, old, old); err != nil {
		t.Fatal(err)
	}
	e.prepare("postgres", nil)
	info, _ := os.Stat(p.GeneratedFile)
	if !info.ModTime().Equal(old) {
		t.Error("unchanged override was rewritten")
	}
	e.prepare("postgres", map[string]string{"SDA_NETWORK": "x-net"})
	data, _ := os.ReadFile(p.GeneratedFile)
	if !strings.Contains(string(data), `name: "x-net"`) {
		t.Error("changed override was not rewritten")
	}
}

func TestPrepareErrors(t *testing.T) {
	e := newEnv(t)
	write(t, filepath.Join(e.svcDir("stack"), "sda.yaml"), "name: Stack\n") // no primary, 3 members
	if _, err := e.engine.Prepare(e.service("stack"), nil); err == nil || !strings.Contains(err.Error(), "set primary") {
		t.Errorf("multi-member without primary: %v", err)
	}
	write(t, filepath.Join(e.svcDir("stack"), "sda.yaml"), "name: [\n")
	if _, err := e.engine.Prepare(e.service("stack"), nil); err == nil {
		t.Error("broken sda.yaml accepted")
	}
	write(t, filepath.Join(e.svcDir("stack"), "sda.yaml"), stackMeta)
	write(t, filepath.Join(e.svcDir("stack"), "compose.yaml"), "services: [\n")
	if _, err := e.engine.Prepare(e.service("stack"), nil); err == nil {
		t.Error("broken compose.yaml accepted")
	}
}

func TestLifecycleArgv(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("redis", nil)
	prefix := strings.Join(p.Args(), " ")

	tests := []struct {
		name string
		run  func() error
		want string
	}{
		{"up", func() error { return e.engine.Up(p, compose.UpOptions{Wait: true}) }, "up --detach --remove-orphans --wait"},
		{"up no-wait recreate", func() error { return e.engine.Up(p, compose.UpOptions{ForceRecreate: true}) }, "up --detach --remove-orphans --force-recreate"},
		{"create", func() error { return e.engine.Up(p, compose.UpOptions{NoStart: true, Wait: true}) }, "create --remove-orphans"},
		{"create recreate", func() error { return e.engine.Up(p, compose.UpOptions{NoStart: true, ForceRecreate: true}) }, "create --remove-orphans --force-recreate"},
		{"start", func() error { return e.engine.Start(p) }, "start"},
		{"stop", func() error { return e.engine.Stop(p) }, "stop"},
		{"restart", func() error { return e.engine.Restart(p) }, "restart"},
		{"down", func() error { return e.engine.Down(p, false) }, "down --remove-orphans"},
		{"down volumes", func() error { return e.engine.Down(p, true) }, "down --remove-orphans --volumes"},
		{"pull", func() error { return e.engine.Pull(p) }, "pull --ignore-buildable"},
		{"logs default", func() error { return e.engine.Logs(p, compose.LogsOptions{Tail: 100}) }, "logs --tail 100"},
		{"logs all", func() error {
			return e.engine.Logs(p, compose.LogsOptions{Follow: true, Tail: -1, Timestamps: true, Member: "redis"})
		}, "logs --follow --timestamps redis"},
		{"exec tty", func() error { return e.engine.Exec(p, "redis", []string{"redis-cli", "ping"}, true) }, "exec redis redis-cli ping"},
		{"exec no tty", func() error { return e.engine.Exec(p, "redis", []string{"sh"}, false) }, "exec -T redis sh"},
		{"ps", func() error { _, err := e.engine.Ps(p); return err }, "ps --all --format json"},
		{"config yaml", func() error { _, err := e.engine.ConfigYAML(p); return err }, "config"},
		{"config quiet", func() error { return e.engine.ValidateConfig(p) }, "config --quiet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(); err != nil {
				t.Fatal(err)
			}
			call := lastCall(t, e.fake)
			if got, want := call.String(), prefix+" "+tt.want; got != want {
				t.Errorf("argv\n got %s\nwant %s", got, want)
			}
			if v, _ := call.Getenv("SDA_SERVICE"); v != "redis" {
				t.Errorf("compose call without the project environment: %v", call.Env)
			}
		})
	}

	if err := e.engine.DownProject("sda-gone", true); err != nil {
		t.Fatal(err)
	}
	if got := lastCall(t, e.fake).String(); got != "compose -p sda-gone down --remove-orphans --volumes" {
		t.Errorf("DownProject argv = %s", got)
	}
}

func TestEnsureNetwork(t *testing.T) {
	e := newEnv(t)
	created, err := e.engine.EnsureNetwork("simple-docker-apps")
	if err != nil || created {
		t.Errorf("existing network: created=%v err=%v", created, err)
	}
	if !e.fake.CalledInOrder("network", "inspect", "simple-docker-apps") {
		t.Errorf("network not inspected: %v", e.fake.Commands())
	}
	if e.fake.Called("network", "create") {
		t.Error("created an existing network")
	}

	e.fake.On("network", "inspect").Fails("Error: No such network")
	created, err = e.engine.EnsureNetwork("simple-docker-apps")
	if err != nil || !created {
		t.Errorf("missing network: created=%v err=%v", created, err)
	}
	if !e.fake.Called("network", "create", "simple-docker-apps") {
		t.Error("network not created")
	}

	e.fake.On("network", "inspect").Fails(daemonDown)
	if _, err := e.engine.EnsureNetwork("x"); !errors.Is(err, compose.ErrDaemonNotRunning) {
		t.Errorf("daemon down: %v", err)
	}
}

func TestErrorClassification(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("redis", nil)

	e.fake.On("ps").Fails(daemonDown)
	if _, err := e.engine.Status(); !errors.Is(err, compose.ErrDaemonNotRunning) {
		t.Errorf("captured, daemon down: %v", err)
	}
	e.fake.On("compose", "start").Fails(daemonDown)
	if err := e.engine.Start(p); !errors.Is(err, compose.ErrDaemonNotRunning) {
		t.Errorf("streamed, daemon down: %v", err)
	}
	e.fake.On("compose", "ps").Fails("unknown flag: --format")
	if _, err := e.engine.Ps(p); err == nil || !strings.Contains(err.Error(), compose.ComposeVersionHint) {
		t.Errorf("old compose, captured: %v", err)
	}
	e.fake.On("compose", "up").Fails("unknown flag: --wait")
	if err := e.engine.Up(p, compose.UpOptions{Wait: true}); err == nil || !strings.Contains(err.Error(), compose.ComposeVersionHint) {
		t.Errorf("old compose, streamed: %v", err)
	}
	e.fake.On("compose", "stop").Fails("boom")
	if err := e.engine.Stop(p); err == nil || errors.Is(err, compose.ErrDaemonNotRunning) {
		t.Errorf("plain failure: %v", err)
	}
}

func TestNewWithRunnerValidation(t *testing.T) {
	g := config.DefaultGlobal()
	if _, err := compose.NewWithRunner(nil, &dockertest.FakeRunner{}); err == nil {
		t.Error("nil config accepted")
	}
	if _, err := compose.NewWithRunner(&g, nil); err == nil {
		t.Error("nil runner accepted")
	}
}
