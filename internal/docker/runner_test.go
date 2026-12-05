package docker_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/docker/dockertest"
)

const daemonDown = "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"

func postgresService() config.V1Service {
	return config.V1Service{
		Name:        "postgres",
		OutputName:  "PostgreSQL",
		Version:     "16",
		HasPassword: true,
		Docker: config.Docker{
			ImageName:    "postgres",
			PortMappings: []config.PortMapping{{Host: 5432, Container: 5432}},
			Volumes:      []config.Volume{{Source: "{{.NAME}}", Target: "/var/lib/postgresql", IsNamed: true}},
			EnvVars:      []string{"POSTGRES_PASSWORD={{.PASSWORD}}"},
		},
		HasCliConnect:     true,
		CliConnectCommand: "psql 'postgresql://postgres:{{.PASSWORD}}@localhost:5432'",
	}
}

// composeService writes <dir>/<name>/docker-compose.yml and returns a service
// pointing at it, relative to dir (the config directory).
func composeService(t *testing.T, dir, name string) config.V1Service {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name, "docker-compose.yml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return config.V1Service{Name: name, OutputName: name, Compose: "./" + name}
}

func newApi(t *testing.T, cfg *config.Config) (*docker.Api, *dockertest.FakeRunner) {
	t.Helper()
	fake := &dockertest.FakeRunner{}
	api, err := docker.NewWithRunner(cfg, fake)
	if err != nil {
		t.Fatal(err)
	}
	return api, fake
}

func baseConfig(services ...config.V1Service) *config.Config {
	return &config.Config{Prefix: "sda", Network: "sda-net", Password: "Default123++", Services: services}
}

func TestNewWithRunnerValidates(t *testing.T) {
	if _, err := docker.NewWithRunner(nil, &dockertest.FakeRunner{}); err == nil {
		t.Error("nil config accepted")
	}
	if _, err := docker.NewWithRunner(&config.Config{}, nil); err == nil {
		t.Error("nil runner accepted")
	}
}

func TestCreatePullsMissingImageThenCreates(t *testing.T) {
	svc := postgresService()
	api, fake := newApi(t, baseConfig(svc))
	fake.On("image", "inspect").Fails("No such image: postgres:16")

	if err := api.Create(&svc, "sda-net", "S3cret!"); err != nil {
		t.Fatalf("Create: %v", err)
	}

	cmds := fake.Commands()
	if len(cmds) != 4 {
		t.Fatalf("expected ps, image inspect, pull, create; got %q", cmds)
	}
	if !strings.HasPrefix(cmds[0], "ps ") || !strings.Contains(cmds[0], "name=sda-postgres") {
		t.Errorf("first call should check existence, got %q", cmds[0])
	}
	if cmds[1] != "image inspect postgres:16" || cmds[2] != "pull postgres:16" {
		t.Errorf("unexpected image calls %q", cmds[1:3])
	}
	want := []string{
		"create", "--name", "sda-postgres",
		"--label", "sda.managed=true", "--label", "sda.service=postgres", "--label", "sda.prefix=sda",
		"--network", "sda-net",
		"--env", "POSTGRES_PASSWORD=S3cret!",
		"--volume", "sda-postgres:/var/lib/postgresql",
		"--publish", "5432:5432",
		"postgres:16",
	}
	if got := fake.Calls()[3]; !reflect.DeepEqual(got, want) {
		t.Errorf("create argv\n got %q\nwant %q", got, want)
	}
}

func TestCreateSkipsPullWhenImagePresent(t *testing.T) {
	svc := postgresService()
	api, fake := newApi(t, baseConfig(svc))

	if err := api.Create(&svc, "", "pw"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if fake.Called("pull") {
		t.Error("pulled an image that was already present")
	}
	if !fake.Called("create") {
		t.Error("container was not created")
	}
}

func TestCreateRefusesExistingContainer(t *testing.T) {
	svc := postgresService()
	api, fake := newApi(t, baseConfig(svc))
	fake.On("ps", "name=sda-postgres").Returns(dockertest.PsLine("sda-postgres", "postgres:16", "running", "Up 1 minute"))

	err := api.Create(&svc, "", "pw")
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected already-exists error, got %v", err)
	}
	if fake.Called("create") {
		t.Error("create was called for an existing container")
	}
}

func TestCreateReportsDockerError(t *testing.T) {
	svc := postgresService()
	api, fake := newApi(t, baseConfig(svc))
	fake.On("create").Fails("Error response from daemon: Conflict.\n")

	err := api.Create(&svc, "", "pw")
	if err == nil || !strings.Contains(err.Error(), "Conflict.") {
		t.Fatalf("expected docker stderr in error, got %v", err)
	}
}

func TestExistsMatchesExactName(t *testing.T) {
	api, fake := newApi(t, baseConfig(postgresService()))
	// `--filter name=` is a substring match; a replica must not count.
	fake.On("ps").Returns(dockertest.PsLine("sda-postgres-replica", "postgres:16", "running", "Up"))

	exists, err := api.Exists("postgres")
	if err != nil || exists {
		t.Fatalf("Exists = %v, %v; want false, nil", exists, err)
	}
}

func TestDaemonDownIsClassified(t *testing.T) {
	api, fake := newApi(t, baseConfig(postgresService()))
	fake.On("ps").Fails(daemonDown)

	if _, err := api.Exists("postgres"); !errors.Is(err, docker.ErrDaemonNotRunning) {
		t.Fatalf("Exists: want ErrDaemonNotRunning, got %v", err)
	}
	if _, err := api.ListRunning(); !errors.Is(err, docker.ErrDaemonNotRunning) {
		t.Fatalf("ListRunning: want ErrDaemonNotRunning, got %v", err)
	}
}

func TestStreamedDaemonDownIsClassified(t *testing.T) {
	api, fake := newApi(t, baseConfig(postgresService()))
	fake.On("logs").Fails(daemonDown)

	err := api.Logs("postgres", docker.LogsOptions{Tail: 10})
	if !errors.Is(err, docker.ErrDaemonNotRunning) {
		t.Fatalf("want ErrDaemonNotRunning, got %v", err)
	}
}

func TestListRunningMergesContainersAndCompose(t *testing.T) {
	dir := t.TempDir()
	cfg := baseConfig(postgresService(), composeService(t, dir, "dagu"), composeService(t, dir, "idle"))
	cfg.Dir = dir
	api, fake := newApi(t, cfg)
	fake.On("ps").Returns(
		dockertest.PsLine("sda-postgres", "postgres:16", "running", "Up 2 minutes", "sda.managed=true", "sda.service=postgres", "sda.prefix=sda") +
			// Created by an sda config whose prefix is "sda-dev": not ours.
			dockertest.PsLine("sda-dev-redis", "redis:7", "running", "Up", "sda.managed=true", "sda.service=redis", "sda.prefix=sda-dev"),
	)
	fake.On("compose", "ls").Returns(`[{"Name":"dagu","Status":"running(2)","ConfigFiles":"x"},{"Name":"idle","Status":"exited(1)","ConfigFiles":"y"}]`)

	services, err := api.ListRunning()
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	var names []string
	for _, s := range services {
		names = append(names, s.Name)
	}
	if !reflect.DeepEqual(names, []string{"postgres", "dagu"}) {
		t.Fatalf("names = %v, want [postgres dagu]", names)
	}
	if services[0].Version != "16" || services[0].StatusIcon != "●" {
		t.Errorf("container info = %+v", services[0])
	}
	if !services[1].Compose {
		t.Errorf("dagu should be flagged as compose: %+v", services[1])
	}
	if !fake.Called("ps", "status=running") {
		t.Errorf("docker ps not narrowed to running: %q", fake.Commands())
	}
}

func TestListSkipsComposeLsWithoutComposeServices(t *testing.T) {
	api, fake := newApi(t, baseConfig(postgresService()))
	if _, err := api.ListCreated(); err != nil {
		t.Fatal(err)
	}
	if fake.Called("compose") {
		t.Error("docker compose ls called with no compose services configured")
	}
}

func TestListComposeIncludesNotCreated(t *testing.T) {
	dir := t.TempDir()
	cfg := baseConfig(composeService(t, dir, "dagu"), composeService(t, dir, "fresh"))
	cfg.Dir = dir
	api, fake := newApi(t, cfg)
	fake.On("compose", "ls").Returns(`[{"Name":"dagu","Status":"exited(1)"}]`)

	services, err := api.ListCompose()
	if err != nil {
		t.Fatal(err)
	}
	if len(services) != 2 || services[0].StatusIcon != "✗" || services[1].StatusIcon != "○" {
		t.Fatalf("unexpected compose listing %+v", services)
	}
}

func TestLifecycleArgv(t *testing.T) {
	api, fake := newApi(t, baseConfig(postgresService()))

	steps := []struct {
		run  func() error
		want string
	}{
		{func() error { return api.Start("postgres") }, "start sda-postgres"},
		{func() error { return api.Stop("postgres") }, "stop sda-postgres"},
		{func() error { return api.Restart("postgres") }, "restart sda-postgres"},
		{func() error { return api.Exec("postgres", []string{"psql", "-c", `\l`}, false) }, `exec -i sda-postgres psql -c \l`},
		{func() error { return api.Exec("postgres", []string{"bash"}, true) }, "exec -it sda-postgres bash"},
		{func() error { return api.Remove("postgres", false) }, "rm --force sda-postgres"},
		{func() error { return api.Remove("postgres", true) }, "rm --force --volumes sda-postgres"},
		{func() error { return api.Logs("postgres", docker.LogsOptions{Tail: 5, Follow: true, Timestamps: true}) }, "logs --tail 5 --follow --timestamps sda-postgres"},
		{func() error { return api.CreateNetwork("net1") }, "network create net1"},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			t.Fatalf("%s: %v", s.want, err)
		}
	}
	got := fake.Commands()
	for i, s := range steps {
		if got[i] != s.want {
			t.Errorf("call %d = %q, want %q", i, got[i], s.want)
		}
	}
}

func TestCheckNetwork(t *testing.T) {
	api, fake := newApi(t, baseConfig())
	fake.On("network", "inspect", "missing").Fails("Error: No such network: missing")
	if api.CheckNetwork("missing") {
		t.Error("missing network reported as present")
	}
	if !api.CheckNetwork("present") {
		t.Error("present network reported as missing")
	}
}

func TestRemoveVolumesJoinsErrors(t *testing.T) {
	api, fake := newApi(t, baseConfig())
	fake.On("volume", "rm", "bad").Fails("volume is in use")

	err := api.RemoveVolumes([]string{"good", "bad"})
	if err == nil || !strings.Contains(err.Error(), `volume "bad"`) || strings.Contains(err.Error(), `"good"`) {
		t.Fatalf("unexpected error %v", err)
	}
	if len(fake.CallsWith("volume", "rm")) != 2 {
		t.Error("a failing volume should not stop the others from being removed")
	}
}

func TestConnectRunsExecWithResolvedPassword(t *testing.T) {
	svc := postgresService()
	api, fake := newApi(t, baseConfig(svc))

	if err := api.Connect("postgres", "", false); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	want := []string{"exec", "-it", "sda-postgres", "psql", "postgresql://postgres:Default123++@localhost:5432"}
	if got := fake.Calls()[0]; !reflect.DeepEqual(got, want) {
		t.Fatalf("argv\n got %q\nwant %q", got, want)
	}

	if err := api.Connect("postgres", "Custom 1!", false); err != nil {
		t.Fatal(err)
	}
	if got := fake.Calls()[1][4]; got != "postgresql://postgres:Custom 1!@localhost:5432" {
		t.Errorf("CLI password not used: %q", got)
	}
}

func TestConnectRejectsUnsupported(t *testing.T) {
	svc := postgresService()
	svc.HasCliConnect = false
	api, fake := newApi(t, baseConfig(svc))

	if err := api.Connect("postgres", "", false); err == nil {
		t.Error("CLI connect allowed for a service without hasCliConnect")
	}
	if err := api.Connect("postgres", "", true); err == nil {
		t.Error("web connect allowed for a service without hasWebConnect")
	}
	if err := api.Connect("nope", "", false); err == nil {
		t.Error("unknown service accepted")
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("docker invoked for rejected connects: %q", fake.Commands())
	}
}

func TestComposeLifecycleArgv(t *testing.T) {
	dir := t.TempDir()
	svc := composeService(t, dir, "dagu")
	cfg := baseConfig(svc)
	cfg.Dir = dir
	api, fake := newApi(t, cfg)
	file := filepath.Join(dir, "dagu", "docker-compose.yml")
	prefix := "compose -f " + file + " -p dagu "

	steps := []struct {
		run  func() error
		want string
	}{
		{func() error { return api.ComposeUp(svc, docker.ComposeUpOptions{Build: true}) }, "up --detach --remove-orphans --build"},
		{func() error { return api.ComposePull(svc) }, "pull --ignore-buildable"},
		{func() error { return api.ComposeStart(svc) }, "start"},
		{func() error { return api.ComposeStop(svc) }, "stop"},
		{func() error { return api.ComposeRestart(svc) }, "restart"},
		{func() error { return api.ComposeDown(svc, true) }, "down --remove-orphans --volumes"},
		{func() error { return api.ComposeLogs(svc, docker.LogsOptions{Tail: 3}) }, "logs --tail 3"},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			t.Fatalf("%s: %v", s.want, err)
		}
	}
	got := fake.Commands()
	for i, s := range steps {
		if got[i] != prefix+s.want {
			t.Errorf("call %d = %q, want %q", i, got[i], prefix+s.want)
		}
	}
}

func TestComposeBadPathNeverInvokesDocker(t *testing.T) {
	cfg := baseConfig()
	cfg.Dir = t.TempDir()
	api, fake := newApi(t, cfg)

	err := api.ComposeUp(config.V1Service{Name: "ghost", Compose: "./ghost"}, docker.ComposeUpOptions{})
	if err == nil || !strings.Contains(err.Error(), "compose path not found") {
		t.Fatalf("unexpected error %v", err)
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("docker invoked: %q", fake.Commands())
	}
}
