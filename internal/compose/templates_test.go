package compose_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
)

func stackBindings() []compose.PortBinding {
	return []compose.PortBinding{
		{Member: "web", Container: 80, Host: 9999, HostIP: "::"}, // IPv4 binding preferred
		{Member: "web", Container: 80, Host: 8080, HostIP: "0.0.0.0"},
		{Member: "api", Container: 3000, Host: 3000},
	}
}

func TestRenderEndpoints(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("stack", nil)
	eps, err := compose.RenderEndpoints(p, stackBindings(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := []compose.RenderedEndpoint{
		{Name: "web", URL: "http://localhost:8080"},
		{Name: "api", URL: "http://stack-api:3000 via localhost:3000"},
		{Name: "db", URL: "postgresql://postgres:fromdotenv@stack-db:5432"},
	}
	if len(eps) != len(want) {
		t.Fatalf("endpoints = %+v", eps)
	}
	for i := range want {
		if eps[i] != want[i] {
			t.Errorf("endpoint %d = %+v, want %+v", i, eps[i], want[i])
		}
	}

	// override.env beats the shipped .env for {{env}}.
	write(t, filepath.Join(e.svcDir("stack"), config.OverrideEnvName), "DB_PASSWORD=fromoverride\n")
	p = e.prepare("stack", nil)
	eps, _ = compose.RenderEndpoints(p, stackBindings(), "")
	if eps[2].URL != "postgresql://postgres:fromoverride@stack-db:5432" {
		t.Errorf("db endpoint = %s", eps[2].URL)
	}
}

func TestRenderPostgres(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	ports := compose.PublishedPorts(loadModel(t, "postgres-config.json"), nil)
	ep := p.Meta.Endpoint("")
	ctx := compose.RenderContext{Project: p, Member: ep.Member, Bindings: compose.BindingsFromPorts(ports)}

	got, err := compose.Render(ep.URL, ctx)
	if err != nil || got != "postgresql://postgres:Start123++@localhost:5432/postgres" {
		t.Errorf("default password: %q %v", got, err)
	}
	ctx.Password = "other"
	if got, _ := compose.Render(ep.URL, ctx); got != "postgresql://postgres:other@localhost:5432/postgres" {
		t.Errorf("-p override: %q", got)
	}
	ctx.Password, ctx.Host = "", "remote"
	if got, _ := compose.Render("{{.HOST}} {{.NAME}}", ctx); got != "remote postgres" {
		t.Errorf("host/name: %q", got)
	}
}

func TestRenderErrors(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("stack", nil)
	ctx := compose.RenderContext{Project: p, Bindings: stackBindings()}
	for text, want := range map[string]string{
		`{{port "db" 5432}}`: "internal member",
		`{{port 81}}`:        "container port 81 of web is not published",
		`{{env "NOPE"}}`:     "NOPE is not set",
		`{{.NOPE}}`:          "NOPE",
		`{{port}}`:           `want N or "member" N`,
		`{{port "x"}}`:       "want a container port number",
		`{{port 1 2}}`:       `want "member" N`,
		`{{if}}`:             "invalid template",
	} {
		if _, err := compose.Render(text, ctx); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Render(%s) error = %v, want %q", text, err, want)
		}
	}
	if err := compose.ParseTemplate(`{{port "api" 3000}} {{env "X"}}`); err != nil {
		t.Error(err)
	}
	if err := compose.ParseTemplate(`{{if}}`); err == nil {
		t.Error("ParseTemplate accepted a broken template")
	}

	// RenderEndpoints reports which endpoint failed.
	if _, err := compose.RenderEndpoints(p, nil, ""); err == nil || !strings.Contains(err.Error(), "endpoint web") {
		t.Errorf("RenderEndpoints without bindings: %v", err)
	}
}

func TestBindingsFromPs(t *testing.T) {
	data, err := os.ReadFile(fixture("compose-ps-redis.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	cs, err := compose.ParseComposePs(string(data))
	if err != nil {
		t.Fatal(err)
	}
	bindings := compose.BindingsFromPs(cs)
	if len(bindings) != 2 || bindings[0].Member != "redis" || bindings[0].Container != 6379 || bindings[0].Host != 16379 {
		t.Errorf("bindings = %+v", bindings)
	}
	unpublished := compose.BindingsFromPs([]compose.ComposeContainer{{Service: "a", Publishers: []compose.Publisher{
		{TargetPort: 80}, {TargetPort: 53, PublishedPort: 53, Protocol: "udp"},
	}}})
	if len(unpublished) != 0 {
		t.Errorf("unpublished/udp kept: %+v", unpublished)
	}
}

func TestUsesPassword(t *testing.T) {
	e := newEnv(t)
	for name, want := range map[string]bool{"postgres": true, "redis": false, "stack": false} {
		svc := e.service(name)
		if got := compose.UsesPassword(svc, svc.Meta); got != want {
			t.Errorf("%s: UsesPassword = %v, want %v", name, got, want)
		}
	}
	svc := e.service("redis")
	svc.Meta.Endpoints = []config.Endpoint{{URL: "redis://:{{.PASSWORD}}@x"}}
	if !compose.UsesPassword(svc, svc.Meta) {
		t.Error("template reference not detected")
	}
}

func TestDockerHostName(t *testing.T) {
	tests := []struct {
		host string
		want string
	}{
		{"", "localhost"},
		{"tcp://build-box:2375", "build-box"},
		{"ssh://user@remote-box:22", "remote-box"},
		{"ssh://remote-box", "remote-box"},
		{"unix:///var/run/docker.sock", "localhost"},
		{"npipe:////./pipe/docker_engine", "localhost"},
		{"tcp://[bad", "localhost"},
		{"://invalid", "localhost"},
	}
	for _, tt := range tests {
		t.Setenv("DOCKER_HOST", tt.host)
		if got := compose.DockerHostName(); got != tt.want {
			t.Errorf("DOCKER_HOST=%q: got %q, want %q", tt.host, got, tt.want)
		}
	}
}
