package cmd

import (
	"strings"
	"testing"
)

func TestURL(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	h := newHarness(t)
	h.fake.On("ps", "name=sda-postgres").Returns(psPostgres("exited", "Exited (0)"))
	h.fake.On("inspect", "sda-postgres").Returns(postgresBindings)

	// Bare string, so $(sda url postgres) works; stopped containers too.
	res := h.run("url", "postgres")
	res.expect(t, 0)
	if want := "postgresql://postgres:Default123++@localhost:6000/postgres\n"; res.stdout != want {
		t.Errorf("stdout = %q, want %q", res.stdout, want)
	}

	res = h.run("url", "postgres", "--json", "-p", "Pw1!")
	res.expect(t, 0)
	doc := decodeJSON[map[string]string](t, res.stdout)
	if doc["name"] != "postgres" || doc["connectionString"] != "postgresql://postgres:Pw1!@localhost:6000/postgres" {
		t.Errorf("JSON = %v", doc)
	}
}

func TestURLErrors(t *testing.T) {
	h := newHarness(t)

	res := h.run("url", "redis")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "no connectionString") {
		t.Errorf("stderr = %q", res.stderr)
	}

	// Not created yet.
	res = h.run("url", "postgres")
	res.expect(t, 1)
	if !strings.Contains(res.stderr, "not found") {
		t.Errorf("stderr = %q", res.stderr)
	}
}
