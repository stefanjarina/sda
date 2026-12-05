package docker

import (
	"testing"

	"github.com/stefanjarina/sda/internal/config"
)

func TestParseComposeLs(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want []composeProject
	}{
		{"empty", "", nil},
		{"null", "null", nil},
		{"empty array", "[]", []composeProject{}},
		{
			"array",
			`[{"Name":"dagu","Status":"running(2)","ConfigFiles":"/home/u/.config/sda/dagu/docker-compose.yml"},{"Name":"other","Status":"exited(1)","ConfigFiles":"/x.yml"}]`,
			[]composeProject{
				{Name: "dagu", Status: "running(2)", ConfigFiles: "/home/u/.config/sda/dagu/docker-compose.yml"},
				{Name: "other", Status: "exited(1)", ConfigFiles: "/x.yml"},
			},
		},
		{
			"ndjson",
			"{\"Name\":\"dagu\",\"Status\":\"running(1)\"}\n{\"Name\":\"b\",\"Status\":\"exited(1)\"}\n",
			[]composeProject{{Name: "dagu", Status: "running(1)"}, {Name: "b", Status: "exited(1)"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseComposeLs(tt.out)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d projects, want %d: %+v", len(got), len(tt.want), got)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("project %d = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestParseComposeLs_Invalid(t *testing.T) {
	if _, err := parseComposeLs("[{not json"); err == nil {
		t.Fatal("expected error for invalid array")
	}
	if _, err := parseComposeLs("{not json"); err == nil {
		t.Fatal("expected error for invalid line")
	}
}

func TestComposeState(t *testing.T) {
	tests := []struct {
		status string
		want   string
	}{
		{"running(2)", composeStateRunning},
		{"exited(1), running(1)", composeStateRunning},
		{"paused(1)", composeStateRunning},
		{"restarting(1)", composeStateRunning},
		{"exited(3)", composeStateExited},
		{"created(1), exited(1)", composeStateExited},
		{"dead(1)", composeStateExited},
		{"created(2)", composeStateCreated},
		{"", composeStateCreated},
	}

	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			if got := composeState(tt.status); got != tt.want {
				t.Errorf("composeState(%q) = %q, want %q", tt.status, got, tt.want)
			}
		})
	}
}

func composeTestServices() []config.V1Service {
	return []config.V1Service{
		{Name: "postgres", Docker: config.Docker{ImageName: "postgres"}},
		{Name: "dagu", Compose: "./dagu"},
		{Name: "airflow", Compose: "./airflow"},
		{Name: "gitea", Compose: "./gitea"},
		{Name: "unused", Compose: "./unused"},
	}
}

func composeTestProjects() []composeProject {
	return []composeProject{
		{Name: "dagu", Status: "running(2)"},
		{Name: "AIRFLOW", Status: "exited(4)"},
		{Name: "gitea", Status: "created(1)"},
		// Not configured in sda - must be ignored.
		{Name: "someone-else", Status: "running(1)"},
		// Matches a docker (non-compose) service name - must be ignored.
		{Name: "postgres", Status: "running(1)"},
	}
}

func TestComposeStates(t *testing.T) {
	got := composeStates(composeTestServices(), composeTestProjects())
	want := map[string]string{
		"dagu":    composeStateRunning,
		"airflow": composeStateExited,
		"gitea":   composeStateCreated,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("state[%q] = %q, want %q", k, got[k], v)
		}
	}
}

func TestFilterComposeServices(t *testing.T) {
	services := composeTestServices()
	states := composeStates(services, composeTestProjects())

	names := func(infos []ServiceInfo) []string {
		var out []string
		for _, i := range infos {
			if !i.Compose {
				t.Errorf("entry %q not marked as compose", i.Name)
			}
			out = append(out, i.Name)
		}
		return out
	}

	tests := []struct {
		status string
		want   []string
	}{
		{"", []string{"dagu", "airflow", "gitea"}},
		{"running", []string{"dagu"}},
		{"exited", []string{"airflow"}},
	}

	for _, tt := range tests {
		t.Run("status="+tt.status, func(t *testing.T) {
			got := names(filterComposeServices(services, states, tt.status))
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("got %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestComposeServiceInfo(t *testing.T) {
	svc := config.V1Service{Name: "dagu", Compose: "./dagu"}

	tests := []struct {
		state      string
		wantStatus string
		wantIcon   string
	}{
		{composeStateRunning, "running", "●"},
		{composeStateExited, "stopped", "✗"},
		{composeStateCreated, "created", "○"},
		{composeStateNotCreated, "not created", "○"},
	}

	for _, tt := range tests {
		t.Run(tt.wantStatus, func(t *testing.T) {
			info := composeServiceInfo(svc, tt.state)
			if info.Status != tt.wantStatus || info.StatusIcon != tt.wantIcon {
				t.Errorf("got status=%q icon=%q, want %q %q", info.Status, info.StatusIcon, tt.wantStatus, tt.wantIcon)
			}
			if !info.Compose || info.Image != "compose" || info.Version != "n/a" || info.ContainerName != "" {
				t.Errorf("unexpected compose info: %+v", info)
			}
		})
	}
}

func TestComposeStatesFromDocker_SkipsWithoutComposeServices(t *testing.T) {
	// No docker binary path is set: any attempt to shell out would fail.
	d := testAPI("sda", config.V1Service{Name: "postgres", Docker: config.Docker{ImageName: "postgres"}})
	states, err := d.composeStatesFromDocker()
	if err != nil {
		t.Fatalf("expected no docker call, got error: %v", err)
	}
	if len(states) != 0 {
		t.Fatalf("expected no states, got %v", states)
	}
}

func TestListAvailable_ComposeService(t *testing.T) {
	d := testAPI("sda", config.V1Service{Name: "dagu", Compose: "./dagu"})
	got := d.ListAvailable()
	if len(got) != 1 {
		t.Fatalf("len=%d", len(got))
	}
	info := got[0]
	if !info.Compose || info.Image != "compose" || info.Version != "n/a" || info.ContainerName != "" {
		t.Fatalf("unexpected compose entry: %+v", info)
	}
}
