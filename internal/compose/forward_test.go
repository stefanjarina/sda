package compose_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/compose/dockertest"
	"github.com/stefanjarina/sda/internal/config"
)

// runningStack scripts `docker ps` for the stack (db running unless dbState
// says otherwise) and returns its status.
func runningStack(t *testing.T, e *env, dbState string) *compose.Stack {
	t.Helper()
	e.fake.On("ps", "--all", "label=com.docker.compose.project=sda-stack").Returns(
		dockertest.ComposeContainerLine("sda-stack", "web", "running", "") +
			dockertest.ComposeContainerLine("sda-stack", "api", "running", "") +
			dockertest.ComposeContainerLine("sda-stack", "db", dbState, ""))
	st, err := e.engine.StackOf("stack")
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestStartForward(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("stack", nil)
	st := runningStack(t, e, "running")
	e.fake.On("inspect", "sda-stack-db-1").Returns(`{"simple-docker-apps":{},"sda-stack_default":{}}`)

	fwd, err := e.engine.StartForward(p, st, compose.ForwardOptions{Member: "db", Port: 5432, HostPort: 5433})
	if err != nil {
		t.Fatal(err)
	}
	if fwd.String() != "127.0.0.1:5433 -> db:5432" || fwd.Container != "sda-forward-stack-db-5432" {
		t.Errorf("forward = %+v (%s)", fwd, fwd)
	}
	want := []string{"run", "-d", "--rm",
		"--name", "sda-forward-stack-db-5432",
		"--label", "sda.forward=true",
		"--label", "sda.forward.service=stack",
		"--label", "sda.forward.member=db",
		"--label", "sda.forward.port=5432",
		"--network", "sda-stack_default",
		"-p", "127.0.0.1:5433:5432",
		compose.SocatImage,
		"tcp-listen:5432,fork,reuseaddr", "tcp-connect:db:5432",
	}
	if got := lastCall(t, e.fake).Args; !slices.Equal(got, want) {
		t.Errorf("argv\n got %q\nwant %q", got, want)
	}
	if !e.fake.Called("ps", "--all", "name=^/sda-forward-stack-db-5432$") {
		t.Error("existing forward not checked")
	}

	// Attached: no -d; host port defaults to the container port.
	if _, err := e.engine.StartForward(p, st, compose.ForwardOptions{Member: "db", Port: 5432, Attach: true}); err != nil {
		t.Fatal(err)
	}
	args := lastCall(t, e.fake).Args
	if slices.Contains(args, "-d") || !slices.Contains(args, "127.0.0.1:5432:5432") {
		t.Errorf("attached argv = %q", args)
	}

	// Real `docker inspect` network JSON fixture: skips the shared network and
	// picks the project's private network.
	rp := e.prepare("redis", nil)
	e.fake.On("ps", "--all", "label=com.docker.compose.project=sda-redis").Returns(
		dockertest.ComposeContainerLine("sda-redis", "redis", "running", ""))
	rst, err := e.engine.StackOf("redis")
	if err != nil {
		t.Fatal(err)
	}
	e.fake.On("inspect", "sda-redis-redis-1").ReturnsFile(fixture("inspect-networks-redis.json"))
	if _, err := e.engine.StartForward(rp, rst, compose.ForwardOptions{Member: "redis", Port: 6379}); err != nil {
		t.Fatal(err)
	}
	if !lastCall(t, e.fake).HasInOrder("--network", "sdatest-redis_default") {
		t.Errorf("fixture network not picked: %v", lastCall(t, e.fake).Args)
	}
}

func TestStartForwardErrors(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("stack", nil)

	if _, err := e.engine.StartForward(p, nil, compose.ForwardOptions{Member: "db", Port: 5432}); err == nil ||
		err.Error() != "Service 'stack' is not running (sda up stack)" {
		t.Errorf("nil stack: %v", err)
	}
	notCreated := &compose.Stack{Service: "stack", State: compose.StateNotCreated}
	if _, err := e.engine.StartForward(p, notCreated, compose.ForwardOptions{Member: "db", Port: 5432}); err == nil ||
		err.Error() != "Service 'stack' is not running (sda up stack)" {
		t.Errorf("not running: %v", err)
	}
	if _, err := e.engine.StartForward(p, notCreated, compose.ForwardOptions{Member: "nope", Port: 1}); err == nil ||
		!strings.Contains(err.Error(), "no member 'nope'") {
		t.Errorf("unknown member: %v", err)
	}

	st := runningStack(t, e, "exited")
	if _, err := e.engine.StartForward(p, st, compose.ForwardOptions{Member: "db", Port: 5432}); err == nil ||
		err.Error() != "stack/db is not running" {
		t.Errorf("member stopped: %v", err)
	}

	e2 := newEnv(t)
	p2 := e2.prepare("stack", nil)
	st2 := runningStack(t, e2, "running")
	e2.fake.On("inspect").Returns(`{"simple-docker-apps":{}}`)
	if _, err := e2.engine.StartForward(p2, st2, compose.ForwardOptions{Member: "db", Port: 5432}); err == nil ||
		!strings.Contains(err.Error(), "only on the shared network") {
		t.Errorf("shared network only: %v", err)
	}

	e2.fake.On("inspect").Returns(`{"sda-stack_default":{}}`)
	e2.fake.On("ps", "name=^/sda-forward-stack-db-5432$").Returns(dockertest.PsLine("f", "sda-forward-stack-db-5432", compose.SocatImage, "running", "Up", ""))
	if _, err := e2.engine.StartForward(p2, st2, compose.ForwardOptions{Member: "db", Port: 5432}); err == nil ||
		!strings.Contains(err.Error(), "already exists (sda forward rm stack db 5432)") {
		t.Errorf("existing forward: %v", err)
	}
}

func TestStartForwardPortConflict(t *testing.T) {
	e := newEnv(t)
	p := e.prepare("stack", nil)
	st := runningStack(t, e, "running")
	e.fake.On("inspect").Returns(`{"sda-stack_default":{}}`)
	holdPorts(e.fake, dockertest.ComposeContainerLine("sda-postgres", "postgres", "running", "0.0.0.0:5432->5432/tcp"))

	_, err := e.engine.StartForward(p, st, compose.ForwardOptions{Member: "db", Port: 5432, Strategy: config.PortConflictFail})
	var pce *compose.PortConflictError
	if !errors.As(err, &pce) || !strings.Contains(err.Error(), "Use 5432:5433") {
		t.Errorf("fail strategy: %v", err)
	}
	if e.fake.Called("run") {
		t.Error("forward started despite the clash")
	}

	var ready *compose.Forward
	onReady := func(f *compose.Forward) { ready = f }
	if _, err := e.engine.StartForward(p, st, compose.ForwardOptions{Member: "db", Port: 5432, Strategy: config.PortConflictFail, OnReady: onReady}); err == nil || ready != nil {
		t.Errorf("OnReady called for a failed forward: %+v %v", ready, err)
	}

	fwd, err := e.engine.StartForward(p, st, compose.ForwardOptions{Member: "db", Port: 5432, Strategy: config.PortConflictIncrement, OnReady: onReady})
	if err != nil || fwd.HostPort != 5433 {
		t.Errorf("increment: %+v %v", fwd, err)
	}
	if ready == nil || ready.HostPort != 5433 {
		t.Errorf("OnReady got %+v, want the resolved host port 5433", ready)
	}

	// PortConflictRandom on a local daemon uses FreePort (49152 first in NewWithRunner).
	fwd, err = e.engine.StartForward(p, st, compose.ForwardOptions{Member: "db", Port: 5432, Strategy: config.PortConflictRandom})
	if err != nil || fwd.HostPort != 49152 {
		t.Errorf("random (local): %+v %v", fwd, err)
	}

	// PortConflictRandom on a remote daemon falls back to increment.
	e.engine.DockerIsLocal = func() bool { return false }
	fwd, err = e.engine.StartForward(p, st, compose.ForwardOptions{Member: "db", Port: 5432, Strategy: config.PortConflictRandom})
	if err != nil || fwd.HostPort != 5433 {
		t.Errorf("random (remote): %+v %v", fwd, err)
	}
}

func TestListAndRemoveForwards(t *testing.T) {
	e := newEnv(t)
	fwdLine := func(name, service, member, port, ports string) string {
		return dockertest.PsLine("id-"+name, name, compose.SocatImage, "running", "Up", ports,
			"sda.forward=true", "sda.forward.service="+service, "sda.forward.member="+member, "sda.forward.port="+port)
	}
	e.fake.On("ps", "label=sda.forward=true").Returns(
		fwdLine("sda-forward-stack-db-5432", "stack", "db", "5432", "127.0.0.1:5433->5432/tcp") +
			fwdLine("sda-forward-stack-api-3000", "stack", "api", "3000", "127.0.0.1:3000->3000/tcp") +
			fwdLine("sda-forward-other-db-5432", "other", "db", "5432", "127.0.0.1:6000->5432/tcp") +
			fwdLine("dev-forward-stack-db-5432", "stack", "db", "5432", "127.0.0.1:7000->5432/tcp")) // other prefix

	all, err := e.engine.ListForwards()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[2].Container != "sda-forward-stack-db-5432" || all[2].HostPort != 5433 || all[2].Port != 5432 {
		t.Errorf("forwards = %+v", all)
	}

	removed, err := e.engine.RemoveForwards(compose.ForwardFilter{Service: "stack"})
	if err != nil || len(removed) != 2 {
		t.Fatalf("removed = %+v, %v", removed, err)
	}
	if got := lastCall(t, e.fake).String(); got != "rm -f sda-forward-stack-api-3000 sda-forward-stack-db-5432" {
		t.Errorf("rm argv = %s", got)
	}

	// Positive member filter.
	removed, err = e.engine.RemoveForwards(compose.ForwardFilter{Service: "stack", Member: "api"})
	if err != nil || len(removed) != 1 || removed[0].Container != "sda-forward-stack-api-3000" {
		t.Fatalf("member filter = %+v, %v", removed, err)
	}
	if got := lastCall(t, e.fake).String(); got != "rm -f sda-forward-stack-api-3000" {
		t.Errorf("rm argv = %s", got)
	}

	// Positive service + member + port filter.
	removed, err = e.engine.RemoveForwards(compose.ForwardFilter{Service: "stack", Member: "db", Port: 5432})
	if err != nil || len(removed) != 1 || removed[0].Container != "sda-forward-stack-db-5432" {
		t.Fatalf("port filter = %+v, %v", removed, err)
	}
	if got := lastCall(t, e.fake).String(); got != "rm -f sda-forward-stack-db-5432" {
		t.Errorf("rm argv = %s", got)
	}

	// Empty filter (--all) removes every forward of this prefix, ignoring others.
	removed, err = e.engine.RemoveForwards(compose.ForwardFilter{})
	if err != nil || len(removed) != 3 {
		t.Fatalf("all filter = %+v, %v", removed, err)
	}
	if got := lastCall(t, e.fake).String(); got != "rm -f sda-forward-other-db-5432 sda-forward-stack-api-3000 sda-forward-stack-db-5432" {
		t.Errorf("rm argv = %s", got)
	}

	removed, err = e.engine.RemoveForwards(compose.ForwardFilter{Service: "stack", Member: "db", Port: 3000})
	if err != nil || removed != nil {
		t.Errorf("no match: %+v %v", removed, err)
	}
	if got := lastCall(t, e.fake).String(); strings.HasPrefix(got, "rm") {
		t.Error("rm called without a match")
	}
}
