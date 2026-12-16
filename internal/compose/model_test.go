package compose_test

import (
	"os"
	"testing"

	"github.com/stefanjarina/sda/internal/compose"
)

func loadModel(t *testing.T, name string) *compose.Model {
	t.Helper()
	data, err := os.ReadFile(fixture(name))
	if err != nil {
		t.Fatal(err)
	}
	m, err := compose.ParseModel(data)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The fixtures are real `docker compose config --format json [--no-interpolate]`
// output for the catalog postgres service plus the generated override.
func TestPublishedPortsFromRealOutput(t *testing.T) {
	resolved := loadModel(t, "postgres-config.json")
	raw := loadModel(t, "postgres-config-raw.json")

	if resolved.Name != "sda-postgres" || resolved.Services["postgres"].Image != "postgres:latest" {
		t.Errorf("resolved model: %+v", resolved)
	}
	if raw.Services["postgres"].Image != "postgres:${SDA_VERSION:-latest}" {
		t.Errorf("raw image = %q", raw.Services["postgres"].Image)
	}
	if !resolved.Networks["sda"].External || resolved.Networks["sda"].Name != "simple-docker-apps" {
		t.Errorf("networks = %+v", resolved.Networks)
	}

	ports := compose.PublishedPorts(resolved, raw)
	want := compose.PublishedPort{Member: "postgres", Container: 5432, Host: 5432, Protocol: "tcp", Var: "SDA_PORT_5432"}
	if len(ports) != 1 || ports[0] != want {
		t.Errorf("ports = %+v, want [%+v]", ports, want)
	}

	// Without the raw model nothing is remappable.
	if ports := compose.PublishedPorts(resolved, nil); len(ports) != 1 || ports[0].Remappable() {
		t.Errorf("ports without raw model = %+v", ports)
	}
}

func TestPublishedPortsMatchesByTarget(t *testing.T) {
	// The resolved model expands the range; matching by list index would
	// pair 9000 with the range entry.
	raw, err := compose.ParseModel([]byte(`{"services":{"app":{"ports":[
		"8000-8001:8000-8001",
		"${APP_PORT:-9000}:9000",
		{"target": 53, "published": "${DNS_PORT}", "protocol": "udp"},
		"${BIND_IP:-127.0.0.1}:${ADMIN_PORT-7000}:7000",
		"5000"
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := compose.ParseModel([]byte(`{"services":{"app":{"ports":[
		{"target": 8000, "published": "8000", "protocol": "tcp"},
		{"target": 8001, "published": "8001", "protocol": "tcp"},
		{"target": 9000, "published": "9000", "protocol": "tcp"},
		{"target": 53, "published": "53", "protocol": "udp"},
		{"target": 7000, "published": "7000", "host_ip": "127.0.0.1", "protocol": "tcp"},
		{"target": 5000, "protocol": "tcp"}
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	ports := compose.PublishedPorts(resolved, raw)
	want := []compose.PublishedPort{
		{Member: "app", Container: 8000, Host: 8000, Protocol: "tcp"},
		{Member: "app", Container: 8001, Host: 8001, Protocol: "tcp"},
		{Member: "app", Container: 9000, Host: 9000, Protocol: "tcp", Var: "APP_PORT"},
		{Member: "app", Container: 53, Host: 53, Protocol: "udp", Var: "DNS_PORT"},
		{Member: "app", Container: 7000, Host: 7000, HostIP: "127.0.0.1", Protocol: "tcp", Var: "ADMIN_PORT", HostIPVar: "BIND_IP"},
	}
	if len(ports) != len(want) {
		t.Fatalf("ports = %+v", ports)
	}
	for i := range want {
		if ports[i] != want[i] {
			t.Errorf("ports[%d] = %+v, want %+v", i, ports[i], want[i])
		}
	}
}

// A variable behind a range stands for the whole range: the expanded single
// ports must not be remapped through it (MY_RANGE=8003 would break the file).
func TestPublishedPortsVariableRangeNotRemappable(t *testing.T) {
	raw, err := compose.ParseModel([]byte(`{"services":{"app":{"ports":[
		"${MY_RANGE:-8000-8002}:8000-8002"
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := compose.ParseModel([]byte(`{"services":{"app":{"ports":[
		{"target": 8000, "published": "8000", "protocol": "tcp"},
		{"target": 8001, "published": "8001", "protocol": "tcp"},
		{"target": 8002, "published": "8002", "protocol": "tcp"}
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	ports := compose.PublishedPorts(resolved, raw)
	if len(ports) != 3 {
		t.Fatalf("ports = %+v", ports)
	}
	for _, p := range ports {
		if p.Remappable() {
			t.Errorf("port %d is remappable through %s", p.Container, p.Var)
		}
	}
}

func TestModelPortNumericPublishedAndNull(t *testing.T) {
	m, err := compose.ParseModel([]byte(`{"services":{"app":{"ports":[
		{"target": 80, "published": 8080, "protocol": "tcp"},
		{"target": 443, "published": null, "protocol": "tcp"}
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	got := m.Services["app"].Ports
	want := []compose.ModelPort{
		{Target: "80", Published: "8080", Protocol: "tcp"},
		{Target: "443", Published: "", Protocol: "tcp"},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("ports = %+v, want %+v", got, want)
	}
	published := compose.PublishedPorts(m, nil)
	wantPub := compose.PublishedPort{Member: "app", Container: 80, Host: 8080, Protocol: "tcp"}
	if len(published) != 1 || published[0] != wantPub {
		t.Errorf("PublishedPorts = %+v, want [%+v]", published, wantPub)
	}
}

func TestPublishedPortsDuplicateContainerPortFIFO(t *testing.T) {
	raw, err := compose.ParseModel([]byte(`{"services":{"app":{"ports":[
		"127.0.0.1:${PORT_A:-8080}:8080",
		"127.0.0.2:${PORT_B:-8081}:8080"
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := compose.ParseModel([]byte(`{"services":{"app":{"ports":[
		{"target": 8080, "published": "8080", "host_ip": "127.0.0.1", "protocol": "tcp"},
		{"target": 8080, "published": "8081", "host_ip": "127.0.0.2", "protocol": "tcp"}
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	ports := compose.PublishedPorts(resolved, raw)
	want := []compose.PublishedPort{
		{Member: "app", Container: 8080, Host: 8080, HostIP: "127.0.0.1", Protocol: "tcp", Var: "PORT_A"},
		{Member: "app", Container: 8080, Host: 8081, HostIP: "127.0.0.2", Protocol: "tcp", Var: "PORT_B"},
	}
	if len(ports) != len(want) || ports[0] != want[0] || ports[1] != want[1] {
		t.Errorf("ports = %+v, want %+v", ports, want)
	}
}

func TestPublishedPortsInvertedRangesSkipped(t *testing.T) {
	raw, err := compose.ParseModel([]byte(`{"services":{"app":{"ports":[
		"8002-8000:8002-8000",
		"${OK_PORT:-9000}:9000"
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := compose.ParseModel([]byte(`{"services":{"app":{"ports":[
		{"target": 8000, "published": "8002-8000", "protocol": "tcp"},
		{"target": 9000, "published": "9000", "protocol": "tcp"}
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	ports := compose.PublishedPorts(resolved, raw)
	want := compose.PublishedPort{Member: "app", Container: 9000, Host: 9000, Protocol: "tcp", Var: "OK_PORT"}
	if len(ports) != 1 || ports[0] != want {
		t.Errorf("ports = %+v, want [%+v]", ports, want)
	}
}

func TestParseShortPort(t *testing.T) {
	tests := []struct {
		in   string
		want compose.ModelPort
	}{
		{"5432", compose.ModelPort{Target: "5432", Protocol: "tcp"}},
		{"5433:5432", compose.ModelPort{Published: "5433", Target: "5432", Protocol: "tcp"}},
		{"${SDA_PORT_5432:-5432}:5432", compose.ModelPort{Published: "${SDA_PORT_5432:-5432}", Target: "5432", Protocol: "tcp"}},
		{"127.0.0.1:5433:5432", compose.ModelPort{HostIP: "127.0.0.1", Published: "5433", Target: "5432", Protocol: "tcp"}},
		{"[::1]:5433:5432", compose.ModelPort{HostIP: "::1", Published: "5433", Target: "5432", Protocol: "tcp"}},
		{"${IP:-0.0.0.0}:${P:-1}:2/udp", compose.ModelPort{HostIP: "${IP:-0.0.0.0}", Published: "${P:-1}", Target: "2", Protocol: "udp"}},
		{"8000-8002:8000-8002", compose.ModelPort{Published: "8000-8002", Target: "8000-8002", Protocol: "tcp"}},
	}
	for _, tt := range tests {
		got, err := compose.ParseShortPort(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("ParseShortPort(%q) = %+v, %v; want %+v", tt.in, got, err, tt.want)
		}
	}
	if _, err := compose.ParseShortPort("1:2:3:4"); err == nil {
		t.Error("four parts accepted")
	}
}

func TestPortVariable(t *testing.T) {
	tests := []struct {
		expr string
		want string
		ok   bool
	}{
		{"${SDA_PORT_5432:-5432}", "SDA_PORT_5432", true},
		{"${KONG_HTTP_PORT}", "KONG_HTTP_PORT", true},
		{"${X-8080}", "X", true},
		{" ${X:-1} ", "X", true},
		{"5432", "", false},
		{"8000-8002", "", false},
		{"${A}${B}", "", false},
		{"${A:-${B}}", "", false},
		{"${A}-8002", "", false},
		{"$A", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := compose.PortVariable(tt.expr)
		if got != tt.want || ok != tt.ok {
			t.Errorf("PortVariable(%q) = %q %v, want %q %v", tt.expr, got, ok, tt.want, tt.ok)
		}
	}
}

func TestParseModelErrors(t *testing.T) {
	if _, err := compose.ParseModel([]byte("not json")); err == nil {
		t.Error("invalid JSON accepted")
	}
	if _, err := compose.ParseModel([]byte(`{"services":{"a":{"ports":["1:2:3:4"]}}}`)); err == nil {
		t.Error("invalid short port accepted")
	}
	m, err := compose.ParseModel([]byte(`{}`))
	if err != nil || m.Services == nil {
		t.Errorf("empty model: %+v %v", m, err)
	}
}

func TestModelQueries(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	e.fake.On("compose", "config", "--format", "json").ReturnsFile(fixture("postgres-config.json"))
	e.fake.On("compose", "config", "--format", "json", "--no-interpolate").ReturnsFile(fixture("postgres-config-raw.json"))

	resolved, err := e.engine.ResolvedModel(p)
	if err != nil || resolved.Services["postgres"].Image != "postgres:latest" {
		t.Errorf("ResolvedModel: %v", err)
	}
	raw, err := e.engine.RawModel(p)
	if err != nil || raw.Services["postgres"].Image != "postgres:${SDA_VERSION:-latest}" {
		t.Errorf("RawModel: %v", err)
	}
	if got := e.fake.CallsWith("--no-interpolate"); len(got) != 1 {
		t.Errorf("raw model calls = %d", len(got))
	}
}
