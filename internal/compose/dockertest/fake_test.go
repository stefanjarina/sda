package dockertest

import (
	"testing"

	"github.com/stefanjarina/sda/internal/compose"
)

func TestCalledInOrder(t *testing.T) {
	f := &FakeRunner{}
	_ = f.Run("docker", compose.Invocation{
		Args: []string{"compose", "-p", "sda-postgres", "-f", "compose.yaml", "exec", "-T", "postgres", "psql", "-U", "postgres", "-W", "pw"},
	})

	if !f.CalledInOrder("sda-postgres", "exec", "-T", "postgres", "psql", "-U", "postgres", "-W", "pw") {
		t.Error("expected exact subsequence to match")
	}
	if f.CalledInOrder("sda-postgres", "psql", "exec") {
		t.Error("out-of-order tokens must not match")
	}
	if f.CalledInOrder("sda-postgres", "exec", "-T", "postgres", "psql", "-W", "pw", "-U", "postgres") {
		t.Error("swapped flags must not match")
	}
	if f.CalledInOrder("postgres", "postgres", "postgres") {
		t.Error("duplicate token exceeding occurrences must not match")
	}
	if len(f.CallsInOrder("compose", "exec", "psql")) != 1 {
		t.Errorf("CallsInOrder = %v, want 1 match", f.CallsInOrder("compose", "exec", "psql"))
	}
}
