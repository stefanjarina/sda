package compose_test

import (
	"os"
	"reflect"
	"testing"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/compose/dockertest"
	"github.com/stefanjarina/sda/internal/config"
)

func TestStatusFromRealOutput(t *testing.T) {
	e := newEnv(t)
	e.global.Prefix = "sdatest" // the fixture is project sdatest-redis
	e.fake.On("ps").ReturnsFile(fixture("docker-ps-redis.json"))

	stacks, err := e.engine.Status()
	if err != nil {
		t.Fatal(err)
	}
	st := stacks["redis"]
	if st == nil || len(stacks) != 1 {
		t.Fatalf("stacks = %v", stacks)
	}
	if st.State != compose.StateRunning || st.Project != "sdatest-redis" || st.Running() != 1 {
		t.Errorf("stack = %+v", st)
	}
	c := st.Containers[0]
	if c.Member != "redis" || c.Name != "sdatest-redis-redis-1" || c.Image != "redis:latest" {
		t.Errorf("container = %+v", c)
	}
	want := "ps --no-trunc --format json --all --filter label=com.docker.compose.project"
	if got := lastCall(t, e.fake).String(); got != want {
		t.Errorf("argv = %s, want %s", got, want)
	}
}

func TestStackStates(t *testing.T) {
	line := dockertest.ComposeContainerLine
	tests := []struct {
		name  string
		lines []string
		want  string
	}{
		{"running", []string{line("sda-s", "a", "running", ""), line("sda-s", "b", "running", "")}, compose.StateRunning},
		{"partial", []string{line("sda-s", "a", "running", ""), line("sda-s", "b", "exited", "")}, compose.StatePartial},
		{"stopped", []string{line("sda-s", "a", "exited", ""), line("sda-s", "b", "created", "")}, compose.StateStopped},
		{"dead", []string{line("sda-s", "a", "dead", "")}, compose.StateStopped},
		{"created", []string{line("sda-s", "a", "created", ""), line("sda-s", "b", "created", "")}, compose.StateCreated},
		{"one-off ignored", []string{
			line("sda-s", "a", "running", ""),
			line("sda-s", "a-run", "exited", "", "com.docker.compose.oneoff=True"),
		}, compose.StateRunning},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			out := ""
			for _, l := range tt.lines {
				out += l
			}
			e.fake.On("ps").Returns(out)
			stacks, err := e.engine.Status()
			if err != nil {
				t.Fatal(err)
			}
			if st := stacks["s"]; st == nil || st.State != tt.want {
				t.Errorf("state = %+v, want %s", st, tt.want)
			}
		})
	}
}

func TestStatusOwnershipAndLabels(t *testing.T) {
	e := newEnv(t)
	line := dockertest.ComposeContainerLine
	out := line("sda-postgres", "postgres", "running", "0.0.0.0:5432->5432/tcp",
		// config_files holds commas: a naive split would see a bogus fragment
		`com.docker.compose.project.config_files=C:\a\compose.yaml,C:\b\com.docker.compose.service=evil`) +
		line("other-app", "web", "running", "") + // another prefix
		line("myproject", "web", "running", "") + // not ours
		line("sda-supabase", "db", "exited", "") +
		line("sda-only-oneoff", "x", "running", "", "com.docker.compose.oneoff=True")
	e.fake.On("ps").Returns(out)

	stacks, err := e.engine.Status()
	if err != nil {
		t.Fatal(err)
	}
	if got := compose.SortedServices(stacks); len(got) != 2 || got[0] != "postgres" || got[1] != "supabase" {
		t.Errorf("services = %v", got)
	}
	pg := stacks["postgres"]
	if pg.Containers[0].Member != "postgres" {
		t.Errorf("member = %q", pg.Containers[0].Member)
	}
	if !pg.IsRunning() || pg.IsStopped() || !stacks["supabase"].IsStopped() {
		t.Error("bulk selection helpers wrong")
	}
	if !pg.MemberRunning("postgres") || pg.MemberRunning("nope") {
		t.Error("MemberRunning wrong")
	}
	if ids := pg.ContainerIDs(); ids["sda-postgres-postgres-1"] != "id-sda-postgres-postgres-1" {
		t.Errorf("ContainerIDs = %v", ids)
	}
}

func TestStackOf(t *testing.T) {
	e := newEnv(t)
	st, err := e.engine.StackOf("redis")
	if err != nil {
		t.Fatal(err)
	}
	if st.State != compose.StateNotCreated || st.Project != "sda-redis" {
		t.Errorf("no containers: %+v", st)
	}
	if !e.fake.Called("--filter", "label=com.docker.compose.project=sda-redis") {
		t.Errorf("StackOf did not filter by project: %v", e.fake.Commands())
	}

	e.fake.On("ps").Returns(dockertest.ComposeContainerLine("sda-redis", "redis", "exited", ""))
	if st, _ := e.engine.StackOf("redis"); st.State != compose.StateStopped {
		t.Errorf("exited: %+v", st)
	}
}

func TestParseComposePs(t *testing.T) {
	data, err := os.ReadFile(fixture("compose-ps-redis.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	cs, err := compose.ParseComposePs(string(data))
	if err != nil || len(cs) != 1 {
		t.Fatalf("NDJSON: %v %v", cs, err)
	}
	c := cs[0]
	if c.Service != "redis" || c.Health != "healthy" || c.State != "running" || len(c.Publishers) != 2 {
		t.Errorf("container = %+v", c)
	}
	if c.Publishers[0].PublishedPort != 16379 || c.Publishers[0].TargetPort != 6379 {
		t.Errorf("publishers = %+v", c.Publishers)
	}

	// Older Compose prints one JSON array.
	array := `[{"Name":"a-1","Service":"a","State":"running","Publishers":[]},{"Name":"b-1","Service":"b","State":"exited"}]`
	cs, err = compose.ParseComposePs(array)
	if err != nil || len(cs) != 2 || cs[1].Service != "b" {
		t.Errorf("array form: %+v %v", cs, err)
	}

	if cs, err := compose.ParseComposePs("  \n"); err != nil || len(cs) != 0 {
		t.Errorf("empty: %v %v", cs, err)
	}
	if _, err := compose.ParseComposePs("{bad"); err == nil {
		t.Error("bad NDJSON accepted")
	}
	if _, err := compose.ParseComposePs("[bad"); err == nil {
		t.Error("bad array accepted")
	}
}

func TestStatusUsesPrefix(t *testing.T) {
	e := newEnv(t)
	g := config.DefaultGlobal()
	g.Prefix = "dev"
	g.Dir = e.dir
	eng, _ := compose.NewWithRunner(&g, e.fake)
	e.fake.On("ps").Returns(dockertest.ComposeContainerLine("sda-postgres", "postgres", "running", "") +
		dockertest.ComposeContainerLine("dev-postgres", "postgres", "running", ""))
	stacks, err := eng.Status()
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 1 || stacks["postgres"].Project != "dev-postgres" {
		t.Errorf("stacks = %v", stacks)
	}
}

func TestParsePorts(t *testing.T) {
	got := compose.ParsePorts("0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp, 127.0.0.1:8000-8001->80-81/tcp, 6379/tcp, 0.0.0.0:53->53/udp")
	want := []compose.PortMapping{
		{HostIP: "", Host: 5432, Container: 5432, Protocol: "tcp"},
		{HostIP: "127.0.0.1", Host: 8000, Container: 80, Protocol: "tcp"},
		{HostIP: "127.0.0.1", Host: 8001, Container: 81, Protocol: "tcp"},
		{HostIP: "", Host: 53, Container: 53, Protocol: "udp"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParsePorts = %+v, want %+v", got, want)
	}
	if got := compose.ParsePorts(""); got != nil {
		t.Errorf("empty = %v", got)
	}

	// IPv6 explicit host IP, IPv6-only wildcard, TCP+UDP on the same port,
	// default protocol when omitted, and malformed/inverted entries skipped.
	edge := compose.ParsePorts(
		"[::1]:5432->5432/tcp, [::]:8080->80/tcp, " +
			"0.0.0.0:53->53/tcp, [::]:53->53/tcp, 0.0.0.0:53->53/udp, [::]:53->53/udp, " +
			"0.0.0.0:9090->9090, nocolon->80/tcp, 0.0.0.0:8002-8000->80-82/tcp",
	)
	wantEdge := []compose.PortMapping{
		{HostIP: "::1", Host: 5432, Container: 5432, Protocol: "tcp"},
		{HostIP: "", Host: 8080, Container: 80, Protocol: "tcp"},
		{HostIP: "", Host: 53, Container: 53, Protocol: "tcp"},
		{HostIP: "", Host: 53, Container: 53, Protocol: "udp"},
		{HostIP: "", Host: 9090, Container: 9090, Protocol: "tcp"},
	}
	if !reflect.DeepEqual(edge, wantEdge) {
		t.Errorf("ParsePorts edge = %+v, want %+v", edge, wantEdge)
	}
}

func TestVolumes(t *testing.T) {
	e := newEnv(t)
	e.fake.On("volume", "ls").Returns("sda-postgres_data\nsda-postgres_conf\n")
	got, err := e.engine.Volumes("sda-postgres")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sda-postgres_conf", "sda-postgres_data"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Volumes = %v", got)
	}
	if !e.fake.Called("volume", "ls", "--quiet", "--filter", "label=com.docker.compose.project=sda-postgres") {
		t.Errorf("calls = %v", e.fake.Commands())
	}
}
