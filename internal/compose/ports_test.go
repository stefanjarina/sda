package compose_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/compose/dockertest"
	"github.com/stefanjarina/sda/internal/config"
)

// stubPostgresModels scripts the postgres models: the first resolved query
// publishes 5432, later ones publish afterRemap.
func stubPostgresModels(t *testing.T, fake *dockertest.FakeRunner, afterRemap string) {
	t.Helper()
	data, err := os.ReadFile(fixture("postgres-config.json"))
	if err != nil {
		t.Fatal(err)
	}
	remapped := strings.Replace(string(data), `"published": "5432"`, `"published": "`+afterRemap+`"`, 1)
	fake.On("compose", "config", "--format", "json").Returns(remapped)
	fake.On("compose", "config", "--format", "json").Times(1).ReturnsFile(fixture("postgres-config.json"))
	fake.On("compose", "config", "--format", "json", "--no-interpolate").ReturnsFile(fixture("postgres-config-raw.json"))
}

// holdPorts makes `docker ps --filter status=running` report a container of
// project holding the given Ports column.
func holdPorts(fake *dockertest.FakeRunner, lines ...string) {
	fake.On("ps", "status=running").Returns(strings.Join(lines, ""))
}

func readOverrideEnv(t *testing.T, e *env, service string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.svcDir(service), config.OverrideEnvName))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func TestResolvePortsFail(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	stubPostgresModels(t, e.fake, "5433")
	holdPorts(e.fake, dockertest.ComposeContainerLine("sda-pgvector", "pgvector", "running", "0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp"))

	_, _, err := e.engine.ResolvePorts(p, config.PortConflictFail)
	var pce *compose.PortConflictError
	if !errors.As(err, &pce) {
		t.Fatalf("err = %v, want PortConflictError", err)
	}
	want := "port 5432 is used by sda service pgvector. Use --port 5433:5432, or set portConflict: increment in " +
		filepath.Join(e.dir, config.GlobalFileName)
	if err.Error() != want {
		t.Errorf("message\n got %s\nwant %s", err, want)
	}
	if got := readOverrideEnv(t, e, "postgres"); got != "" {
		t.Errorf("override.env written on fail: %q", got)
	}
}

func TestResolvePortsIncrement(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	stubPostgresModels(t, e.fake, "5433")
	holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "db", "running", "0.0.0.0:5432->5432/tcp"))

	ports, remaps, err := e.engine.ResolvePorts(p, config.PortConflictIncrement)
	if err != nil {
		t.Fatal(err)
	}
	wantRemap := compose.Remap{Member: "postgres", Container: 5432, From: 5432, To: 5433, Var: "SDA_PORT_5432"}
	if len(remaps) != 1 || remaps[0] != wantRemap {
		t.Fatalf("remaps = %+v", remaps)
	}
	if remaps[0].String() != "Port 5432 is in use, publishing postgres on 5433 instead" {
		t.Errorf("message = %s", remaps[0])
	}
	if len(ports) != 1 || ports[0].Host != 5433 {
		t.Errorf("ports after remap = %+v", ports)
	}
	if got := readOverrideEnv(t, e, "postgres"); got != config.EnvFileHeader+"\nSDA_PORT_5432=5433\n" {
		t.Errorf("override.env = %q", got)
	}
	// The model was resolved again with the new value.
	resolvedCalls := 0
	for _, c := range e.fake.CallsWith("config", "--format", "json") {
		if strings.Contains(c.String(), "--no-interpolate") {
			continue
		}
		resolvedCalls++
		if resolvedCalls == 2 {
			if v, _ := c.Getenv("SDA_PORT_5432"); v != "5433" {
				t.Errorf("second resolve SDA_PORT_5432 = %q", v)
			}
		}
	}
	if resolvedCalls != 2 {
		t.Errorf("resolved model queried %d times, want 2", resolvedCalls)
	}
	if p.Vars["SDA_PORT_5432"] != "5433" {
		t.Error("project variables not updated")
	}
}

func TestResolvePortsIncrementSkipsTakenPorts(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	stubPostgresModels(t, e.fake, "5435")
	holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "db", "running", "0.0.0.0:5432-5433->5432-5433/tcp"))
	e.engine.HostPortInUse = func(_ string, port int) bool { return port == 5434 }

	_, remaps, err := e.engine.ResolvePorts(p, config.PortConflictIncrement)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaps) != 1 || remaps[0].To != 5435 {
		t.Errorf("remaps = %+v, want 5435", remaps)
	}
}

func TestResolvePortsRandom(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	stubPostgresModels(t, e.fake, "40000")
	holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "db", "running", "0.0.0.0:5432->5432/tcp"))
	e.engine.FreePort = func() (int, error) { return 40000, nil }

	_, remaps, err := e.engine.ResolvePorts(p, config.PortConflictRandom)
	if err != nil || len(remaps) != 1 || remaps[0].To != 40000 {
		t.Fatalf("remaps = %+v, %v", remaps, err)
	}

	// Remote docker: random falls back to increment.
	e2 := newEnv(t)
	p2 := e2.prepare("postgres", nil)
	stubPostgresModels(t, e2.fake, "5433")
	holdPorts(e2.fake, dockertest.ComposeContainerLine("myapp", "db", "running", "0.0.0.0:5432->5432/tcp"))
	e2.engine.DockerIsLocal = func() bool { return false }
	e2.engine.FreePort = func() (int, error) { t.Error("FreePort called for remote docker"); return 0, nil }
	if _, remaps, err := e2.engine.ResolvePorts(p2, config.PortConflictRandom); err != nil || remaps[0].To != 5433 {
		t.Errorf("remote random: %+v %v", remaps, err)
	}
}

func TestResolvePortsHostProcessAndSelf(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	stubPostgresModels(t, e.fake, "5433")
	e.engine.HostPortInUse = func(_ string, port int) bool { return port == 5432 }

	_, _, err := e.engine.ResolvePorts(p, config.PortConflictFail)
	if err == nil || !strings.Contains(err.Error(), "port 5432 is used by a process on the host") {
		t.Errorf("host process: %v", err)
	}

	// Our own running container holds 5432: no clash (and no probe of it).
	e = newEnv(t)
	p = e.prepare("postgres", nil)
	stubPostgresModels(t, e.fake, "5433")
	e.engine.HostPortInUse = func(ip string, port int) bool {
		t.Errorf("HostPortInUse(%q, %d) called for own container's port", ip, port)
		return true
	}
	holdPorts(e.fake, dockertest.ComposeContainerLine("sda-postgres", "postgres", "running", "0.0.0.0:5432->5432/tcp"))
	ports, remaps, err := e.engine.ResolvePorts(p, config.PortConflictFail)
	if err != nil || len(remaps) != 0 || ports[0].Host != 5432 {
		t.Errorf("self: ports %+v remaps %+v err %v", ports, remaps, err)
	}
}

func TestResolvePortsNotRemappable(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	e.fake.On("compose", "config", "--format", "json").ReturnsFile(fixture("postgres-config.json"))
	e.fake.On("compose", "config", "--format", "json", "--no-interpolate").
		Returns(`{"services":{"postgres":{"ports":["5432:5432"]}}}`)
	holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "db", "running", "0.0.0.0:5432->5432/tcp"))

	_, _, err := e.engine.ResolvePorts(p, config.PortConflictIncrement)
	if err == nil || !strings.Contains(err.Error(), "fixed port") || !strings.Contains(err.Error(), `"${SDA_PORT_5432:-5432}:5432"`) {
		t.Errorf("not remappable: %v", err)
	}
}

// A fixed clash aborts before anything is remapped, so the error lists the
// remappable clashes too (fail lists every clash).
func TestResolvePortsFixedClashListsEveryClash(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	e.fake.On("compose", "config", "--format", "json", "--no-interpolate").
		Returns(`{"services":{"postgres":{"ports":["5432:5432","${SDA_PORT_6000:-6000}:6000"]}}}`)
	e.fake.On("compose", "config", "--format", "json").
		Returns(`{"services":{"postgres":{"ports":[{"target":5432,"published":"5432","protocol":"tcp"},{"target":6000,"published":"6000","protocol":"tcp"}]}}}`)
	holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "db", "running", "0.0.0.0:5432->5432/tcp, 0.0.0.0:6000->6000/tcp"))

	_, _, err := e.engine.ResolvePorts(p, config.PortConflictIncrement)
	var pce *compose.PortConflictError
	if !errors.As(err, &pce) || len(pce.Conflicts) != 2 {
		t.Fatalf("want both clashes, got %v", err)
	}
	if !strings.Contains(err.Error(), "fixed port") || !strings.Contains(err.Error(), "6000") {
		t.Errorf("error = %v", err)
	}
}

func TestCheckPortConflicts(t *testing.T) {
	e := newEnv(t)
	holdPorts(e.fake,
		dockertest.ComposeContainerLine("sda-redis", "redis", "running", "127.0.0.1:6379->6379/tcp"),
		dockertest.PsLine("x", "plain", "img", "running", "Up", "0.0.0.0:8080->80/tcp"))
	ports := []compose.PublishedPort{
		{Member: "a", Container: 6379, Host: 6379, Protocol: "tcp"},                     // clashes (wildcard vs 127.0.0.1)
		{Member: "a", Container: 6379, Host: 6379, HostIP: "10.0.0.1", Protocol: "tcp"}, // different IP: free
		{Member: "a", Container: 80, Host: 8080, Protocol: "tcp"},
		{Member: "a", Container: 53, Host: 53, Protocol: "udp"}, // not checked
	}
	conflicts, err := e.engine.CheckPortConflicts("sda-other", ports)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 2 || conflicts[0].Service != "redis" || conflicts[1].Container != "plain" || conflicts[1].Service != "" {
		t.Errorf("conflicts = %+v", conflicts)
	}
	if conflicts, _ := e.engine.CheckPortConflicts("sda-other", nil); conflicts != nil {
		t.Error("no ports: conflicts reported")
	}
}

func TestParsePortFlag(t *testing.T) {
	tests := []struct {
		in   string
		want compose.PortRequest
		ok   bool
	}{
		{"5433:5432", compose.PortRequest{Host: 5433, Container: 5432}, true},
		{"5433:5432@db", compose.PortRequest{Host: 5433, Container: 5432, Member: "db"}, true},
		{"127.0.0.1:5433:5432", compose.PortRequest{HostIP: "127.0.0.1", Host: 5433, Container: 5432}, true},
		{"[::1]:5433:5432@db", compose.PortRequest{HostIP: "::1", Host: 5433, Container: 5432, Member: "db"}, true},
		{"5432", compose.PortRequest{}, false},
		{"0:5432", compose.PortRequest{}, false},
		{"5433:70000", compose.PortRequest{}, false},
		{"bad:5433:5432", compose.PortRequest{}, false},
		{"[::1:5433:5432", compose.PortRequest{}, false},
		{"5433:5432@", compose.PortRequest{}, false},
		{"a:b", compose.PortRequest{}, false},
	}
	for _, tt := range tests {
		got, err := compose.ParsePortFlag(tt.in)
		if (err == nil) != tt.ok || (tt.ok && got != tt.want) {
			t.Errorf("ParsePortFlag(%q) = %+v, %v; want %+v ok=%v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}

func TestPortRequestVars(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("stack", nil)
	ports := []compose.PublishedPort{
		{Member: "web", Container: 80, Host: 8080, Protocol: "tcp", Var: "SDA_PORT_WEB_80"},
		{Member: "api", Container: 3000, Host: 3000, Protocol: "tcp", Var: "SDA_PORT_API_3000", HostIPVar: "API_BIND"},
		{Member: "api", Container: 9000, Host: 9000, Protocol: "tcp"},
		{Member: "api", Container: 80, Host: 8081, Protocol: "tcp", Var: "API_80"},
	}
	req := func(s string) compose.PortRequest {
		r, err := compose.ParsePortFlag(s)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	vars, err := compose.PortRequestVars(p, ports, []compose.PortRequest{req("8090:80"), req("127.0.0.1:3001:3000")})
	if err != nil {
		t.Fatal(err)
	}
	// 80 → primary web; 3000 → the unique entry member publishing it (api), with its IP variable
	if vars["SDA_PORT_WEB_80"] != "8090" || vars["SDA_PORT_API_3000"] != "3001" || vars["API_BIND"] != "127.0.0.1" || len(vars) != 3 {
		t.Errorf("vars = %v", vars)
	}
	if vars, err := compose.PortRequestVars(p, ports, []compose.PortRequest{req("8091:80@api")}); err != nil || vars["API_80"] != "8091" {
		t.Errorf("@api: %v %v", vars, err)
	}

	for in, wantErr := range map[string]string{
		"9001:9000":           "fixed port",
		"127.0.0.1:8090:80":   "host IP from a variable",
		"5433:5432":           "no member of stack publishes container port 5432",
		"5433:5432@db":        "db does not publish container port 5432",
		"8092:80@nonexistent": "nonexistent does not publish",
	} {
		if _, err := compose.PortRequestVars(p, ports, []compose.PortRequest{req(in)}); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%s: err = %v, want %q", in, err, wantErr)
		}
	}

	// Ambiguous: the primary does not publish 3000 and two entry members do.
	ambiguous := append(ports, compose.PublishedPort{Member: "web", Container: 3000, Host: 3002, Protocol: "tcp", Var: "W"})
	p.Meta.Primary = "db"
	if _, err := compose.PortRequestVars(p, ambiguous, []compose.PortRequest{req("3005:3000")}); err == nil || !strings.Contains(err.Error(), "add @member") {
		t.Errorf("ambiguous: %v", err)
	}
}

func TestPersist(t *testing.T) {
	e := newEnv(t)
	write(t, filepath.Join(e.svcDir("postgres"), config.OverrideEnvName), "# mine\nSDA_PASSWORD=old\n")
	p := e.prepare("postgres", nil)
	if err := p.Persist(map[string]string{"SDA_PASSWORD": "new", "SDA_VERSION": "16"}); err != nil {
		t.Fatal(err)
	}
	if got := readOverrideEnv(t, e, "postgres"); got != "# mine\nSDA_PASSWORD=new\nSDA_VERSION=16\n" {
		t.Errorf("override.env = %q", got)
	}
	if err := e.engine.Start(p); err != nil {
		t.Fatal(err)
	}
	if v, _ := lastCall(t, e.fake).Getenv("SDA_PASSWORD"); v != "new" {
		t.Errorf("SDA_PASSWORD = %q after Persist", v)
	}
}

// stubStackModels scripts the stack's models with web publishing 8080 and
// api publishing 8081, both through variables; the resolved model is the
// same before and after a remap (the tests assert the remaps, not the
// re-resolved ports).
func stubStackModels(fake *dockertest.FakeRunner) {
	fake.On("compose", "config", "--format", "json", "--no-interpolate").
		Returns(`{"services":{"web":{"ports":["${SDA_PORT_WEB_80:-8080}:80"]},"api":{"ports":["${SDA_PORT_API_3000:-8081}:3000"]}}}`)
	fake.On("compose", "config", "--format", "json").
		Returns(`{"services":{"web":{"ports":[{"target":80,"published":"8080","protocol":"tcp"}]},"api":{"ports":[{"target":3000,"published":"8081","protocol":"tcp"}]}}}`)
}

// A remapped port skips the ports the same stack publishes: web's 8080 is
// taken, 8081 is free on the host but api publishes it.
func TestResolvePortsSkipsPortsOfSameStack(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("stack", nil)
	stubStackModels(e.fake)
	holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "web", "running", "0.0.0.0:8080->80/tcp"))

	_, remaps, err := e.engine.ResolvePorts(p, config.PortConflictIncrement)
	if err != nil {
		t.Fatal(err)
	}
	want := compose.Remap{Member: "web", Container: 80, From: 8080, To: 8082, Var: "SDA_PORT_WEB_80"}
	if len(remaps) != 1 || remaps[0] != want {
		t.Errorf("remaps = %+v, want [%+v]", remaps, want)
	}
	if got := readOverrideEnv(t, e, "stack"); got != config.EnvFileHeader+"\nSDA_PORT_WEB_80=8082\n" {
		t.Errorf("override.env = %q", got)
	}
}

// Two clashing ports of one stack never get the same host port: the first
// remap claims its port before the second is picked.
func TestResolvePortsTwoClashesGetDistinctPorts(t *testing.T) {
	for _, strategy := range []string{config.PortConflictIncrement, config.PortConflictRandom} {
		t.Run(strategy, func(t *testing.T) {
			e := newEnv(t)
			p := e.prepare("stack", nil)
			stubStackModels(e.fake)
			holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "web", "running", "0.0.0.0:8080-8081->80-81/tcp"))
			// random: the OS hands out the same port every time.
			e.engine.FreePort = func() (int, error) { return 40000, nil }

			_, remaps, err := e.engine.ResolvePorts(p, strategy)
			if err != nil {
				t.Fatal(err)
			}
			if len(remaps) != 2 {
				t.Fatalf("remaps = %+v, want 2", remaps)
			}
			if remaps[0].To == remaps[1].To {
				t.Errorf("both ports remapped to %d", remaps[0].To)
			}
			// Members are checked in name order: api (8081), then web (8080).
			want := map[string]map[string]int{
				// increment: api skips the taken 8081 to 8082; web skips 8081
				// (taken) and 8082 (claimed by api) to 8083.
				config.PortConflictIncrement: {"api": 8082, "web": 8083},
				// random: api gets 40000; web's 20 draws all hit the claimed
				// 40000, so it falls back to increment.
				config.PortConflictRandom: {"api": 40000, "web": 8082},
			}[strategy]
			for _, r := range remaps {
				if r.To != want[r.Member] {
					t.Errorf("%s remapped to %d, want %d", r.Member, r.To, want[r.Member])
				}
			}
		})
	}
}

// Random retries FreePort 20 times, then falls back to increment.
func TestResolvePortsRandomFallsBackToIncrement(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	stubPostgresModels(t, e.fake, "5433")
	holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "db", "running", "0.0.0.0:5432->5432/tcp"))
	calls := 0
	e.engine.FreePort = func() (int, error) { calls++; return 40000 + calls, nil }
	// Every port FreePort hands out is taken by the time it is checked.
	e.engine.HostPortInUse = func(_ string, port int) bool { return port > 40000 }

	_, remaps, err := e.engine.ResolvePorts(p, config.PortConflictRandom)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 20 {
		t.Errorf("FreePort called %d times, want 20", calls)
	}
	if len(remaps) != 1 || remaps[0].To != 5433 {
		t.Errorf("remaps = %+v, want 5433", remaps)
	}
}

func TestResolvePortsFreePortError(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("postgres", nil)
	stubPostgresModels(t, e.fake, "5433")
	holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "db", "running", "0.0.0.0:5432->5432/tcp"))
	boom := errors.New("no ports left")
	e.engine.FreePort = func() (int, error) { return 0, boom }

	_, remaps, err := e.engine.ResolvePorts(p, config.PortConflictRandom)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if remaps != nil {
		t.Errorf("remaps %+v returned with an error", remaps)
	}
	if got := readOverrideEnv(t, e, "postgres"); got != "" {
		t.Errorf("override.env written on error: %q", got)
	}
}

func TestResolvePortsIncrementExhausted(t *testing.T) {
	tests := []struct {
		name, published, want string
		maxProbe              int
	}{
		{"window", "5432", "no free host port for postgres:5432 in 5433-5532", 5532},
		// The window crosses 65535: ports above it are never tried.
		{"top of range", "65500", "no free host port for postgres:5432 in 65501-65600", 65535},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			p := e.prepare("postgres", nil)
			data, err := os.ReadFile(fixture("postgres-config.json"))
			if err != nil {
				t.Fatal(err)
			}
			e.fake.On("compose", "config", "--format", "json").
				Returns(strings.Replace(string(data), `"published": "5432"`, `"published": "`+tt.published+`"`, 1))
			e.fake.On("compose", "config", "--format", "json", "--no-interpolate").ReturnsFile(fixture("postgres-config-raw.json"))
			maxProbed := 0
			e.engine.HostPortInUse = func(_ string, port int) bool {
				maxProbed = max(maxProbed, port)
				return true
			}

			_, _, err = e.engine.ResolvePorts(p, config.PortConflictIncrement)
			if err == nil || err.Error() != tt.want {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
			if maxProbed != tt.maxProbe {
				t.Errorf("highest port probed = %d, want %d", maxProbed, tt.maxProbe)
			}
			if got := readOverrideEnv(t, e, "postgres"); got != "" {
				t.Errorf("override.env written: %q", got)
			}
		})
	}
}

// A service-level portConflict points the hint at the service's sda.yaml.
func TestResolvePortsFailHintNamesServiceMeta(t *testing.T) {
	e := newEnv(t)
	write(t, filepath.Join(e.svcDir("stack"), config.MetaFileName), stackMeta+"portConflict: fail\n")
	p := e.prepare("stack", nil)
	stubStackModels(e.fake)
	holdPorts(e.fake, dockertest.ComposeContainerLine("myapp", "web", "running", "0.0.0.0:8080->80/tcp"))

	_, _, err := e.engine.ResolvePorts(p, p.Meta.PortConflictOr(e.global.PortConflict))
	want := "port 8080 is used by container myapp-web-1. Use --port 8081:80, or set portConflict: increment in " +
		filepath.Join(e.svcDir("stack"), config.MetaFileName)
	if err == nil || err.Error() != want {
		t.Errorf("err\n got %v\nwant %s", err, want)
	}
}

// Without TCP ports there is nothing to check: docker ps is not run.
func TestResolvePortsNoTCPPortsSkipsPs(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("stack", nil)
	e.fake.On("compose", "config", "--format", "json", "--no-interpolate").
		Returns(`{"services":{"web":{"ports":["${SDA_DNS:-53}:53/udp"]}}}`)
	e.fake.On("compose", "config", "--format", "json").
		Returns(`{"services":{"web":{"ports":[{"target":53,"published":"53","protocol":"udp"}]}}}`)
	e.engine.HostPortInUse = func(string, int) bool { t.Error("host port probed"); return true }

	ports, remaps, err := e.engine.ResolvePorts(p, config.PortConflictFail)
	if err != nil || remaps != nil || len(ports) != 1 || ports[0].Protocol != "udp" {
		t.Errorf("ports %+v remaps %+v err %v", ports, remaps, err)
	}
	if e.fake.Called("ps") {
		t.Errorf("docker ps run without TCP ports: %v", e.fake.Commands())
	}
}

func TestPortConflictString(t *testing.T) {
	tests := []struct {
		c    compose.PortConflict
		want string
	}{
		{compose.PortConflict{Port: compose.PublishedPort{Host: 5432}, Service: "pg", Container: "sda-pg-pg-1"}, "port 5432 is used by sda service pg"},
		{compose.PortConflict{Port: compose.PublishedPort{Host: 8080}, Container: "plain"}, "port 8080 is used by container plain"},
		{compose.PortConflict{Port: compose.PublishedPort{Host: 8080, HostIP: "127.0.0.1"}, Container: "plain"}, "port 127.0.0.1:8080 is used by container plain"},
		{compose.PortConflict{Port: compose.PublishedPort{Host: 8080, HostIP: "::1"}}, "port [::1]:8080 is used by a process on the host"},
	}
	for _, tt := range tests {
		if got := tt.c.String(); got != tt.want {
			t.Errorf("String() = %q, want %q", got, tt.want)
		}
	}
	err := &compose.PortConflictError{Conflicts: []compose.PortConflict{tests[0].c, tests[1].c}}
	if got := err.Error(); got != "port 5432 is used by sda service pg; port 8080 is used by container plain" {
		t.Errorf("Error() without hint = %q", got)
	}
}
