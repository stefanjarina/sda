package docker

import (
	"testing"

	"github.com/stefanjarina/sda/internal/config"
)

func testAPI(prefix string, services ...config.V1Service) *Api {
	return &Api{cfg: &config.Config{Prefix: prefix, Services: services}}
}

func TestToServiceInfo(t *testing.T) {
	d := testAPI("sda")

	e := psEntry{
		ID:     "abc123",
		Names:  "sda-postgres",
		Image:  "postgres:16",
		Ports:  "0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp",
		Status: "Up 3 hours",
		State:  "running",
	}

	info := d.toServiceInfo(e)

	if info.Name != "postgres" {
		t.Errorf("Expected name 'postgres', got '%s'", info.Name)
	}
	if info.ContainerName != "sda-postgres" {
		t.Errorf("Expected container name 'sda-postgres', got '%s'", info.ContainerName)
	}
	if info.Version != "16" {
		t.Errorf("Expected version '16', got '%s'", info.Version)
	}
	if info.StatusIcon != "●" {
		t.Errorf("Expected running icon, got '%s'", info.StatusIcon)
	}
	if len(info.Ports) != 1 || info.Ports[0] != "5432:5432" {
		t.Errorf("Expected deduplicated port mapping, got %v", info.Ports)
	}
}

func TestToServiceInfo_StatusIcons(t *testing.T) {
	d := testAPI("sda")

	tests := []struct {
		state    string
		expected string
	}{
		{"running", "●"},
		{"exited", "✗"},
		{"created", "○"},
	}

	for _, tt := range tests {
		t.Run(tt.state, func(t *testing.T) {
			info := d.toServiceInfo(psEntry{Names: "sda-redis", Image: "redis:latest", State: tt.state})
			if info.StatusIcon != tt.expected {
				t.Errorf("Expected icon '%s' for state '%s', got '%s'", tt.expected, tt.state, info.StatusIcon)
			}
		})
	}
}

func TestOwnedNameFilterAnchorsPrefix(t *testing.T) {
	got := testAPI("sda").ownedNameFilter()
	want := "name=^sda-"
	if got != want {
		t.Fatalf("ownedNameFilter() = %q, want %q", got, want)
	}
}

func TestOwnedNameFilterQuotesMeta(t *testing.T) {
	got := testAPI("sda.dev").ownedNameFilter()
	if got != "name=^sda\\.dev-" {
		t.Fatalf("ownedNameFilter() = %q, want quoted meta", got)
	}
}

func TestIsOwnedContainer(t *testing.T) {
	d := testAPI("sda")
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"owned", "sda-postgres", true},
		{"leading slash", "/sda-postgres", true},
		{"substring in middle", "my-sda-staging", false},
		{"suffix only", "team-sda-runner", false},
		{"unrelated", "legacy-db", false},
		{"prefix without dash", "sda", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := d.isOwnedContainer(tt.in); got != tt.want {
				t.Fatalf("isOwnedContainer(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestConnect_MissingService(t *testing.T) {
	err := testAPI("sda").Connect("ghost", "", false)
	if err == nil {
		t.Fatal("expected error for unknown service")
	}
}

func TestConnect_WebNotSupported(t *testing.T) {
	d := testAPI("sda", config.V1Service{
		Name:          "redis",
		HasWebConnect: false,
		HasCliConnect: true,
	})

	err := d.Connect("redis", "", true)
	if err == nil {
		t.Fatal("expected error when HasWebConnect is false")
	}
}

func TestConnect_CliNotSupported(t *testing.T) {
	d := testAPI("sda", config.V1Service{
		Name:          "webonly",
		HasWebConnect: true,
		WebConnectUrl: "http://localhost:8080",
		HasCliConnect: false,
	})

	err := d.Connect("webonly", "", false)
	if err == nil {
		t.Fatal("expected error when HasCliConnect is false")
	}
}

func TestListAvailable_UsesApiConfig(t *testing.T) {
	d := testAPI("dev", config.V1Service{
		Name:    "postgres",
		Version: "16",
		Docker:  config.Docker{ImageName: "postgres"},
	})
	got := d.ListAvailable()
	if len(got) != 1 {
		t.Fatalf("len=%d", len(got))
	}
	if got[0].Name != "postgres" || got[0].ContainerName != "dev-postgres" || got[0].Version != "16" {
		t.Fatalf("%+v", got[0])
	}
}

func TestSdaLabels(t *testing.T) {
	raw := "org.opencontainers.image.description=fast, simple,sda.managed=true,sda.service=postgres,sda.prefix=sda"
	got := sdaLabels(raw)
	want := map[string]string{"sda.managed": "true", "sda.service": "postgres", "sda.prefix": "sda"}
	if len(got) != len(want) {
		t.Fatalf("sdaLabels() = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("sdaLabels()[%q] = %q, want %q", k, got[k], v)
		}
	}
	if len(sdaLabels("")) != 0 {
		t.Error("sdaLabels(\"\") should be empty")
	}
}

func TestIsOwned(t *testing.T) {
	d := testAPI("sda")
	labelled := func(prefix string) string {
		return "sda.managed=true,sda.service=postgres,sda.prefix=" + prefix
	}
	tests := []struct {
		name string
		e    psEntry
		want bool
	}{
		{"labelled, same prefix", psEntry{Names: "sda-postgres", Labels: labelled("sda")}, true},
		{"labelled by longer prefix", psEntry{Names: "sda-dev-postgres", Labels: labelled("sda-dev")}, false},
		{"labelled without prefix label", psEntry{Names: "sda-postgres", Labels: "sda.managed=true"}, true},
		{"legacy unlabelled", psEntry{Names: "sda-postgres"}, true},
		{"unrelated name", psEntry{Names: "legacy-db"}, false},
		{"labelled, name lacks prefix", psEntry{Names: "other-postgres", Labels: labelled("sda")}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := d.isOwned(tt.e); got != tt.want {
				t.Fatalf("isOwned(%+v) = %v, want %v", tt.e, got, tt.want)
			}
		})
	}
}

func TestToServiceInfo_NameFromLabel(t *testing.T) {
	info := testAPI("sda").toServiceInfo(psEntry{
		Names:  "sda-postgres",
		Image:  "postgres:16",
		Labels: "sda.managed=true,sda.service=pg,sda.prefix=sda",
	})
	if info.Name != "pg" {
		t.Errorf("Name = %q, want label value %q", info.Name, "pg")
	}
}
