//go:build integration

package compose_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/catalog"
	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
)

// TestIntegrationRedis drives the real docker CLI: up, status, ports,
// templates, forward, down. Run with `go test -tags integration ./internal/compose/`.
// It uses its own prefix and shared network, and removes both.
func TestIntegrationRedis(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	dir := t.TempDir()
	if _, err := config.Initialize(filepath.Join(dir, config.GlobalFileName), catalog.Embedded(), "it"); err != nil {
		t.Fatal(err)
	}
	g := config.DefaultGlobal()
	g.Dir, g.Prefix, g.Network = dir, "sdait", "sdait-net"
	e, err := compose.New(&g)
	if err != nil {
		t.Fatal(err)
	}
	e.CacheDir = filepath.Join(dir, ".cache")

	svc, ok := config.LoadService(dir, "redis")
	if !ok {
		t.Fatal("redis not materialized")
	}
	p, err := e.Prepare(svc, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.RemoveForwards(compose.ForwardFilter{Service: "redis"})
		_ = e.Down(p, true)
		_ = exec.Command("docker", "network", "rm", "sdait-net").Run()
	})

	if _, err := e.EnsureNetwork(p.Network); err != nil {
		t.Fatal(err)
	}
	ports, remaps, err := e.ResolvePorts(p, config.PortConflictRandom)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ports %+v remaps %+v", ports, remaps)
	if err := e.Up(p, compose.UpOptions{Wait: true}); err != nil {
		t.Fatal(err)
	}

	stacks, err := e.Status()
	if err != nil {
		t.Fatal(err)
	}
	st := stacks["redis"]
	if st == nil || st.State != compose.StateRunning {
		t.Fatalf("status = %+v", st)
	}

	cs, err := e.Ps(p)
	if err != nil {
		t.Fatal(err)
	}
	eps, err := compose.RenderEndpoints(p, compose.BindingsFromPs(cs), "")
	if err != nil {
		t.Fatal(err)
	}
	want := "redis://localhost:" + strconv.Itoa(ports[0].Host)
	if len(eps) != 1 || eps[0].URL != want {
		t.Errorf("endpoints = %+v, want %s", eps, want)
	}

	// The member joined the shared network with the service alias.
	out, err := exec.Command("docker", "inspect", "--format", "{{json .NetworkSettings.Networks}}", cs[0].Name).Output()
	if err != nil {
		t.Fatal(err)
	}
	var networks map[string]struct {
		Aliases []string `json:"Aliases"`
	}
	if err := json.Unmarshal(out, &networks); err != nil {
		t.Fatalf("unmarshal networks %s: %v", out, err)
	}
	net, ok := networks["sdait-net"]
	if !ok {
		t.Fatalf("container did not join shared network sdait-net: %s", out)
	}
	if !slices.Contains(net.Aliases, "redis") {
		t.Errorf("sdait-net aliases = %v, want %q", net.Aliases, "redis")
	}

	fwd, err := e.StartForward(p, st, compose.ForwardOptions{Member: "redis", Port: 6379, Strategy: config.PortConflictRandom})
	if err != nil {
		t.Fatal(err)
	}
	list, err := e.ListForwards()
	if err != nil || len(list) != 1 || list[0].HostPort != fwd.HostPort {
		t.Errorf("forwards = %+v, %v (started %+v)", list, err, fwd)
	}
	if removed, err := e.RemoveForwards(compose.ForwardFilter{Service: "redis"}); err != nil || len(removed) != 1 {
		t.Errorf("remove forwards: %+v %v", removed, err)
	}

	if err := e.Down(p, true); err != nil {
		t.Fatal(err)
	}
	if st, err := e.StackOf("redis"); err != nil || st.State != compose.StateNotCreated {
		t.Errorf("after down: %+v %v", st, err)
	}
}

// TestIntegrationCatalogConfig runs the real `docker compose config` for
// every shipped service, with sda's generated override and environment: the
// merged file is valid, every published port is remappable through a
// variable, and every endpoint renders against the resolved model. It
// starts nothing and pulls nothing.
func TestIntegrationCatalogConfig(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	dir := t.TempDir()
	if _, err := config.Initialize(filepath.Join(dir, config.GlobalFileName), catalog.Embedded(), "it"); err != nil {
		t.Fatal(err)
	}
	g := config.DefaultGlobal()
	g.Dir = dir
	e, err := compose.New(&g)
	if err != nil {
		t.Fatal(err)
	}
	e.CacheDir = filepath.Join(dir, ".cache")
	e.Environ = func() []string { // the shell's SDA_* must not change the defaults
		var env []string
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "SDA_") {
				env = append(env, kv)
			}
		}
		return env
	}

	names, err := catalog.Embedded().List()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			svc, ok := config.LoadService(dir, name)
			if !ok {
				t.Fatal("not materialized")
			}
			p, err := e.Prepare(svc, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := e.ValidateConfig(p); err != nil {
				t.Fatal(err)
			}
			resolved, err := e.ResolvedModel(p)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := e.RawModel(p)
			if err != nil {
				t.Fatal(err)
			}
			ports := compose.PublishedPorts(resolved, raw)
			for _, pp := range ports {
				if !pp.Remappable() {
					t.Errorf("port %d of %s is not remappable", pp.Container, pp.Member)
				}
			}
			if _, err := compose.RenderEndpoints(p, compose.BindingsFromPorts(ports), ""); err != nil {
				t.Error(err)
			}
		})
	}
}
