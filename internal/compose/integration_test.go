//go:build integration

package compose_test

import (
	"os/exec"
	"path/filepath"
	"strconv"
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
	t.Logf("networks: %s", out)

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
