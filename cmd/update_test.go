package cmd

import (
	"reflect"
	"strings"
	"testing"
)

// assertOrder fails unless each of want appears in h's recorded commands, in
// that order (as substrings of successive calls).
func assertOrder(t *testing.T, h *harness, want ...string) {
	t.Helper()
	cmds := strings.Join(h.fake.Commands(), "\n")
	last := -1
	for _, c := range want {
		i := strings.Index(cmds[last+1:], c)
		if i < 0 {
			t.Fatalf("expected %q in order %q, got\n%s", c, want, cmds)
		}
		last += 1 + i
	}
}

// --- create --pull ----------------------------------------------------------

func TestCreatePullRefreshesImageBeforeRecreating(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up")).Times(1)

	h.run("create", "postgres", "--recreate", "--pull", "-y").expect(t, 0)
	assertOrder(t, h, "pull postgres:16", "rm --force sda-postgres", "create --name sda-postgres", "start sda-postgres")
}

func TestCreatePullUsesVersionOverride(t *testing.T) {
	h := newHarness(t)
	h.run("create", "postgres", "--pull", "--version", "15", "-y").expect(t, 0)
	if !h.fake.Called("pull", "postgres:15") {
		t.Errorf("calls = %q", h.fake.Commands())
	}
}

func TestCreatePullFailureLeavesServiceUntouched(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))
	h.fake.On("pull").Fails("Error response from daemon: manifest unknown")

	res := h.run("create", "postgres", "--recreate", "--pull", "-y")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "Failed to pull image") {
		t.Errorf("stderr = %q", res.stderr)
	}
	if h.fake.Called("rm") || h.fake.Called("create", "--name") {
		t.Errorf("destructive calls after failed pull: %q", h.fake.Commands())
	}
}

func TestCreateWithoutPullDoesNotPullExistingImage(t *testing.T) {
	h := newHarness(t)
	h.run("create", "postgres", "-y").expect(t, 0)
	if h.fake.Called("pull") {
		t.Errorf("pulled without --pull: %q", h.fake.Commands())
	}
}

func TestCreateComposePull(t *testing.T) {
	h := newHarness(t)
	prefix := "compose -f " + h.composeFile() + " -p dagu "

	h.run("create", "dagu", "--recreate", "--pull", "-y").expect(t, 0)
	want := []string{
		prefix + "pull --ignore-buildable",
		prefix + "down --remove-orphans",
		prefix + "up --detach --remove-orphans --force-recreate",
	}
	if got := h.fake.Commands(); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls\n got %q\nwant %q", got, want)
	}
}

// --- update -----------------------------------------------------------------

// stubImages makes the pulled image ID latest and the container's image ID
// current.
func stubImages(h *harness, latest, current string) {
	h.fake.On("image", "inspect", "{{.Id}}").Returns(latest)
	h.fake.On("container", "inspect", "{{.Image}}").Returns(current)
}

func TestUpdateRecreatesWhenNewerImage(t *testing.T) {
	h := newHarness(t).answer(true)
	// Present for requireContainer and GetInfo; gone when Create re-checks.
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up")).Times(2)
	stubImages(h, "sha256:new", "sha256:old")

	res := h.run("update", "postgres")
	res.expect(t, 0)

	if len(h.prompts) != 1 || !strings.Contains(h.prompts[0], "Volumes are preserved") {
		t.Fatalf("prompts = %q", h.prompts)
	}
	assertOrder(t, h, "pull postgres:16", "rm --force sda-postgres", "create --name sda-postgres", "start sda-postgres")
	if h.fake.Called("rm", "--volumes") || h.fake.Called("volume", "rm") {
		t.Errorf("volumes removed: %q", h.fake.Commands())
	}
	if !strings.Contains(res.stdout, "Updated and started service 'PostgreSQL'") {
		t.Errorf("stdout = %q", res.stdout)
	}
}

func TestUpdateKeepsContainerTag(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").
		Returns(`{"Names":"sda-postgres","Image":"postgres:15","State":"running","Status":"Up"}` + "\n").Times(2)
	stubImages(h, "sha256:new", "sha256:old")

	h.run("update", "postgres", "-y").expect(t, 0)
	if !h.fake.Called("pull", "postgres:15") || !h.fake.Called("create", "postgres:15") {
		t.Errorf("calls = %q", h.fake.Commands())
	}
}

func TestUpdateAlreadyUpToDate(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))
	stubImages(h, "sha256:same", "sha256:same")

	res := h.run("update", "postgres")
	res.expect(t, 0)
	if !strings.Contains(res.stdout, "already up to date") {
		t.Errorf("stdout = %q", res.stdout)
	}
	if h.fake.Called("rm") || h.fake.Called("create", "--name") {
		t.Errorf("recreated an up-to-date service: %q", h.fake.Commands())
	}
}

func TestUpdateStoppedServiceStaysStopped(t *testing.T) {
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("exited", "Exited (0)")).Times(2)
	stubImages(h, "sha256:new", "sha256:old")

	h.run("update", "postgres", "-y").expect(t, 0)
	if !h.fake.Called("create", "--name", "sda-postgres") {
		t.Fatalf("not recreated: %q", h.fake.Commands())
	}
	if h.fake.Called("start") {
		t.Error("stopped service was started")
	}
}

func TestUpdateDeclinedLeavesServiceUntouched(t *testing.T) {
	h := newHarness(t).answer(false)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("running", "Up"))
	stubImages(h, "sha256:new", "sha256:old")

	h.run("update", "postgres").expect(t, 0)
	if h.fake.Called("rm") || h.fake.Called("create", "--name") {
		t.Errorf("destructive calls after decline: %q", h.fake.Commands())
	}
}

func TestUpdateMissingService(t *testing.T) {
	h := newHarness(t)
	res := h.run("update", "postgres", "-y")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "not found") {
		t.Errorf("stderr = %q", res.stderr)
	}
	if h.fake.Called("pull") {
		t.Errorf("pulled for a missing service: %q", h.fake.Commands())
	}
}

func TestUpdateCompose(t *testing.T) {
	cases := []struct {
		status string
		up     string
	}{
		{"running(1)", "up --detach --remove-orphans"},
		{"exited(1)", "create --remove-orphans"},
	}
	for _, tc := range cases {
		t.Run(tc.status, func(t *testing.T) {
			h := newHarness(t)
			prefix := "compose -f " + h.composeFile() + " -p dagu "
			h.fake.On("compose", "ls").Returns(`[{"Name":"dagu","Status":"` + tc.status + `"}]`)

			h.run("update", "dagu", "-y").expect(t, 0)
			got := h.fake.Commands()
			want := []string{"compose ls --all --format json", prefix + "pull --ignore-buildable", prefix + tc.up}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("calls\n got %q\nwant %q", got, want)
			}
		})
	}
}

func TestUpdateComposeNotCreated(t *testing.T) {
	h := newHarness(t)
	h.fake.On("compose", "ls").Returns(`[]`)

	res := h.run("update", "dagu", "-y")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "not found") {
		t.Errorf("stderr = %q", res.stderr)
	}
	if h.fake.Called("pull") {
		t.Errorf("pulled for a missing stack: %q", h.fake.Commands())
	}
}
