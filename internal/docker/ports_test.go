package docker

import (
	"errors"
	"io"
	"net"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/config"
)

// psRunner answers every docker invocation with a fixed stdout and records
// the argv. (dockertest cannot be used here: it imports this package.)
type psRunner struct {
	stdout string
	calls  [][]string
}

func (r *psRunner) Run(_ string, inv Invocation) error {
	r.calls = append(r.calls, inv.Args)
	if inv.Stdout != nil {
		_, _ = io.WriteString(inv.Stdout, r.stdout)
	}
	return nil
}

func psPortsLine(name, ports string, labels ...string) string {
	return `{"ID":"id","Names":"` + name + `","Image":"img:1","Ports":"` + ports +
		`","Status":"Up","State":"running","Labels":"` + strings.Join(labels, ",") + "\"}\n"
}

func portAPI(stdout string, probe func(string, int) bool) (*Api, *psRunner) {
	r := &psRunner{stdout: stdout}
	return &Api{path: "docker", cfg: &config.Config{Prefix: "sda"}, runner: r, hostPortInUse: probe}, r
}

func TestParsePublishedPorts(t *testing.T) {
	got := parsePublishedPorts("0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp, 127.0.0.1:8000-8001->8000-8001/tcp, 0.0.0.0:53->53/udp, 9000/tcp, :::7000->7000/tcp")
	want := []publishedPort{
		{"0.0.0.0", 5432}, {"::", 5432},
		{"127.0.0.1", 8000}, {"127.0.0.1", 8001},
		{"::", 7000},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestIPsOverlap(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"", "127.0.0.1", true},
		{"0.0.0.0", "127.0.0.1", true},
		{"::", "127.0.0.1", true},
		{"127.0.0.1", "127.0.0.1", true},
		{"127.0.0.1", "127.0.0.2", false},
		{"::1", "0:0:0:0:0:0:0:1", true},
	}
	for _, c := range cases {
		if got := ipsOverlap(c.a, c.b); got != c.want {
			t.Errorf("ipsOverlap(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestCheckPortConflictsNamesSdaService(t *testing.T) {
	d, r := portAPI(psPortsLine("sda-mysql", "0.0.0.0:3306->3306/tcp, [::]:3306->3306/tcp",
		"sda.managed=true", "sda.service=mysql", "sda.prefix=sda"), nil)

	err := d.CheckPortConflicts([]config.PortMapping{{Host: 3306, Container: 3306}}, "mariadb")
	var pce *PortConflictError
	if !errors.As(err, &pce) || len(pce.Conflicts) != 1 {
		t.Fatalf("err = %v", err)
	}
	if c := pce.Conflicts[0]; c.Service != "mysql" || c.Container != "sda-mysql" {
		t.Errorf("conflict = %+v", c)
	}
	for _, s := range []string{"port 3306", "service 'mysql'", "--port <HOST>:3306"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q lacks %q", err, s)
		}
	}
	if !slices.Contains(r.calls[0], "status=running") {
		t.Errorf("ps argv = %q, want a status=running filter", r.calls[0])
	}
}

func TestCheckPortConflictsForeignContainer(t *testing.T) {
	d, _ := portAPI(psPortsLine("other-db", "0.0.0.0:5432->5432/tcp"), nil)
	err := d.CheckPortConflicts([]config.PortMapping{{Host: 5432, Container: 5432}}, "postgres")
	if err == nil || !strings.Contains(err.Error(), "used by container other-db") {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckPortConflictsNoOverlap(t *testing.T) {
	d, _ := portAPI(psPortsLine("sda-mysql", "127.0.0.1:3306->3306/tcp", "sda.managed=true", "sda.service=mysql", "sda.prefix=sda"),
		func(string, int) bool { return false })
	mappings := []config.PortMapping{
		{HostIP: "127.0.0.2", Host: 3306, Container: 3306}, // other interface
		{Host: 3307, Container: 3306},                      // other port
	}
	if err := d.CheckPortConflicts(mappings, "mariadb"); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckPortConflictsIgnoresSelfIncludingHostProbe(t *testing.T) {
	probed := false
	d, _ := portAPI(psPortsLine("sda-postgres", "0.0.0.0:5432->5432/tcp", "sda.managed=true", "sda.service=postgres", "sda.prefix=sda"),
		func(string, int) bool { probed = true; return true })
	if err := d.CheckPortConflicts([]config.PortMapping{{Host: 5432, Container: 5432}}, "postgres"); err != nil {
		t.Fatalf("recreating should not conflict with itself: %v", err)
	}
	if probed {
		t.Error("host probe ran for a port the recreated container holds")
	}
}

func TestCheckPortConflictsHostListener(t *testing.T) {
	d, _ := portAPI("", func(ip string, port int) bool { return port == 8080 })
	err := d.CheckPortConflicts([]config.PortMapping{{Host: 8080, Container: 8080}, {Host: 9090, Container: 9090}}, "ravendb")
	var pce *PortConflictError
	if !errors.As(err, &pce) || len(pce.Conflicts) != 1 || pce.Conflicts[0].Mapping.Host != 8080 {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "in use on the host") {
		t.Errorf("err = %v", err)
	}
}

func TestCheckPortConflictsNoMappingsSkipsDocker(t *testing.T) {
	d, r := portAPI("", nil)
	if err := d.CheckPortConflicts(nil, "redis"); err != nil || len(r.calls) != 0 {
		t.Fatalf("err = %v, calls = %q", err, r.calls)
	}
}

func TestProbeHostPort(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port

	if !probeHostPort("127.0.0.1", port) {
		t.Errorf("port %d is held by this test but probe says free", port)
	}
	_ = l.Close()
	if probeHostPort("127.0.0.1", port) {
		t.Errorf("port %s reported busy after close", strconv.Itoa(port))
	}
}
