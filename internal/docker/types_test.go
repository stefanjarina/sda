package docker

import (
	"encoding/json"
	"testing"
)

func TestServiceInfoJSONKeys(t *testing.T) {
	b, err := json.Marshal(ServiceInfo{
		Name:          "postgres",
		ContainerName: "sda-postgres",
		ID:            "abc",
		Image:         "postgres:latest",
		Version:       "latest",
		Ports:         []string{"5432:5432"},
		Status:        "Up 1 minute",
		State:         "running",
		StatusIcon:    "●",
		Compose:       false,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"name", "containerName", "id", "image", "version", "ports", "status", "state", "statusIcon", "compose"}
	if len(got) != len(want) {
		t.Fatalf("got %d keys (%s), want %d", len(got), b, len(want))
	}
	for _, k := range want {
		if _, ok := got[k]; !ok {
			t.Errorf("missing key %q in %s", k, b)
		}
	}
}
