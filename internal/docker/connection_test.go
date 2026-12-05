package docker

import (
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/config"
)

func TestConnectionString(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	d := &Api{cfg: &config.Config{Prefix: "sda"}}
	ports := []config.PortMapping{{Host: 15672, Container: 15672}, {Host: 5673, Container: 5672}}

	tests := []struct {
		name, tmpl string
		mappings   []config.PortMapping // configured mappings, decide {{.PORT}}
		want       string
		wantErr    string
	}{
		{"port func", "amqp://admin:{{.PASSWORD}}@{{.HOST}}:{{port 5672}}", nil, "amqp://admin:pw@localhost:5673", ""},
		{"PORT follows first configured mapping", "{{.PORT}}", []config.PortMapping{{Host: 5672, Container: 5672}}, "5673", ""},
		{"PORT without configured mappings", "{{.PORT}}", nil, "15672", ""},
		{"NAME is the container", "{{.NAME}}:5672", nil, "sda-rabbit:5672", ""},
		{"unpublished port", "{{port 1234}}", nil, "", "container port 1234 is not published"},
		{"unknown key", "{{.USER}}", nil, "", "USER"},
		{"bad template", "{{.PASSWORD", nil, "", "invalid template"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &config.V1Service{Name: "rabbit", ConnectionString: tt.tmpl}
			svc.Docker.PortMappings = tt.mappings
			got, err := d.ConnectionString(svc, "pw", ports)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}

	if got, err := d.ConnectionString(&config.V1Service{Name: "x"}, "pw", ports); got != "" || err != nil {
		t.Errorf("no template: got %q, %v", got, err)
	}
	if _, err := d.ConnectionString(&config.V1Service{Name: "x", ConnectionString: "{{.PORT}}"}, "pw", nil); err == nil {
		t.Error("{{.PORT}} with no ports should fail")
	}
}

func TestDockerHostName(t *testing.T) {
	for in, want := range map[string]string{
		"":                            "localhost",
		"unix:///var/run/docker.sock": "localhost",
		"npipe:////./pipe/docker":     "localhost",
		"tcp://10.0.0.5:2376":         "10.0.0.5",
		"ssh://me@devbox":             "devbox",
	} {
		t.Setenv("DOCKER_HOST", in)
		if got := dockerHostName(); got != want {
			t.Errorf("DOCKER_HOST=%q: got %q, want %q", in, got, want)
		}
	}
}

func TestParsePortBindings(t *testing.T) {
	got, err := parsePortBindings(`{"8080/tcp":[{"HostIp":"","HostPort":"8089"}],"26257/tcp":[{"HostIp":"127.0.0.1","HostPort":"26257"}],"53/udp":[{"HostIp":"","HostPort":"53"}],"9000/tcp":[{"HostIp":"","HostPort":""}]}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []config.PortMapping{{Host: 8089, Container: 8080}, {HostIP: "127.0.0.1", Host: 26257, Container: 26257}}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	for _, empty := range []string{"", "null", "{}"} {
		if got, err := parsePortBindings(empty); err != nil || len(got) != 0 {
			t.Errorf("%q: got %v, %v", empty, got, err)
		}
	}
	if _, err := parsePortBindings("not json"); err == nil {
		t.Error("expected error for bad JSON")
	}
}

func TestValidateConnectionStringTemplate(t *testing.T) {
	svc := &config.V1Service{Name: "pg", ConnectionString: "postgresql://{{.HOST}}:{{port 5433}}"}
	svc.Docker.PortMappings = []config.PortMapping{{Host: 5432, Container: 5432}}
	if err := ValidateServiceTemplates(svc); err == nil || !strings.Contains(err.Error(), "connectionString") {
		t.Errorf("err = %v, want connectionString error", err)
	}
	svc.ConnectionString = "postgresql://{{.HOST}}:{{port 5432}}"
	if err := ValidateServiceTemplates(svc); err != nil {
		t.Errorf("valid template: %v", err)
	}
}
