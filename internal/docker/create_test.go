package docker

import (
	"reflect"
	"testing"

	"github.com/stefanjarina/sda/internal/config"
)

func TestBuildCreateArgs_Mssql(t *testing.T) {
	service := &config.V1Service{
		Name:           "mssql",
		HasPassword:    true,
		CustomPassword: "",
		Docker: config.Docker{
			ImageName: "mcr.microsoft.com/mssql/server",
			EnvVars:   []string{"ACCEPT_EULA=Y", "SA_PASSWORD={{.PASSWORD}}"},
			Volumes: []config.Volume{
				{Source: "{{.NAME}}-data", Target: "/var/opt/mssql", IsNamed: true},
			},
			PortMappings: []config.PortMapping{
				{Host: 1433, Container: 1433},
			},
			AdditionalDockerArguments: []string{"--ulimit nofile=262144:262144"},
		},
	}
	service.Version = "2022-latest"

	got, err := buildCreateArgs(service, "sda-mssql", "sda", "s3cr3t", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{
		"create", "--name", "sda-mssql",
		"--network", "sda",
		"--env", "ACCEPT_EULA=Y",
		"--env", "SA_PASSWORD=s3cr3t",
		"--volume", "sda-mssql-data:/var/opt/mssql",
		"--publish", "1433:1433",
		"--ulimit", "nofile=262144:262144",
		"mcr.microsoft.com/mssql/server:2022-latest",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildCreateArgs() =\n  %v\nwant\n  %v", got, want)
	}
}

func TestBuildCreateArgs_CustomAppCommands(t *testing.T) {
	service := &config.V1Service{
		Name: "redis-stack",
		Docker: config.Docker{
			ImageName:         "redis/redis-stack-server",
			PortMappings:      []config.PortMapping{{Host: 6379, Container: 6379}},
			CustomAppCommands: []string{"--appendonly yes"},
		},
	}
	service.Version = "latest"

	got, err := buildCreateArgs(service, "sda-redis-stack", "sda", "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{
		"create", "--name", "sda-redis-stack",
		"--network", "sda",
		"--publish", "6379:6379",
		"redis/redis-stack-server:latest",
		"--appendonly", "yes",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildCreateArgs() =\n  %v\nwant\n  %v", got, want)
	}
}

func TestBuildCreateArgs_NoNetwork(t *testing.T) {
	service := &config.V1Service{
		Name:   "redis",
		Docker: config.Docker{ImageName: "redis"},
	}
	service.Version = "latest"

	got, err := buildCreateArgs(service, "sda-redis", "", "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{"create", "--name", "sda-redis", "redis:latest"}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildCreateArgs() =\n  %v\nwant\n  %v", got, want)
	}
}

func TestBuildCreateArgs_BadTemplate(t *testing.T) {
	service := &config.V1Service{
		Name: "postgres",
		Docker: config.Docker{
			ImageName: "postgres",
			EnvVars:   []string{"POSTGRES_PASSWORD={{.PASSWORD"},
		},
	}
	service.Version = "latest"

	_, err := buildCreateArgs(service, "sda-postgres", "sda", "secret", nil)
	if err == nil {
		t.Fatal("expected error for malformed template")
	}
}

func TestBuildCreateArgs_LiteralNamedVolume(t *testing.T) {
	service := &config.V1Service{
		Name: "postgres",
		Docker: config.Docker{
			ImageName: "postgres",
			Volumes: []config.Volume{
				{Source: "pgdata", Target: "/var/lib/postgresql/data", IsNamed: true},
			},
		},
	}
	service.Version = "16"

	got, err := buildCreateArgs(service, "sda-postgres", "sda", "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	found := false
	for i, arg := range got {
		if arg == "--volume" && i+1 < len(got) && got[i+1] == "pgdata:/var/lib/postgresql/data" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected --volume pgdata:/var/lib/postgresql/data in %v", got)
	}
}

func TestBuildCreateArgs_QuotedAdditionalArgs(t *testing.T) {
	service := &config.V1Service{
		Name: "foo",
		Docker: config.Docker{
			ImageName:                 "postgres",
			AdditionalDockerArguments: []string{`--label description="my service"`},
			CustomAppCommands:         []string{`--flag "quoted value"`},
		},
	}
	service.Version = "latest"

	got, err := buildCreateArgs(service, "sda-foo", "", "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{
		"create", "--name", "sda-foo",
		"--label", "description=my service",
		"postgres:latest",
		"--flag", "quoted value",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildCreateArgs() =\n  %#v\nwant\n  %#v", got, want)
	}
}

func TestBuildCreateArgs_CustomAppCommandsRenderPassword(t *testing.T) {
	service := &config.V1Service{
		Name:        "surrealdb",
		HasPassword: true,
		Docker: config.Docker{
			ImageName:         "surrealdb/surrealdb",
			CustomAppCommands: []string{"start", "--auth", "--user", "root", "--pass", "{{.PASSWORD}}", "memory"},
		},
	}
	service.Version = "latest"

	got, err := buildCreateArgs(service, "sda-surrealdb", "", "pass with space", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{
		"create", "--name", "sda-surrealdb",
		"surrealdb/surrealdb:latest",
		"start", "--auth", "--user", "root", "--pass", "pass with space", "memory",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildCreateArgs() =\n  %#v\nwant\n  %#v", got, want)
	}
}

func TestBuildCreateArgs_CustomAppCommandsBadTemplate(t *testing.T) {
	service := &config.V1Service{
		Name: "foo",
		Docker: config.Docker{
			ImageName:         "foo",
			CustomAppCommands: []string{"--x {{.NOPE}}"},
		},
	}
	service.Version = "latest"

	if _, err := buildCreateArgs(service, "sda-foo", "", "pw", nil); err == nil {
		t.Fatal("expected error for unknown template key")
	}
}

func TestBuildCreateArgs_PortHostIP(t *testing.T) {
	service := &config.V1Service{
		Name: "postgres",
		Docker: config.Docker{
			ImageName: "postgres",
			PortMappings: []config.PortMapping{
				{Host: 5432, Container: 5432},
				{HostIP: "127.0.0.1", Host: 15432, Container: 5432},
				{HostIP: "::1", Host: 25432, Container: 5432},
			},
		},
	}
	service.Version = "latest"

	got, err := buildCreateArgs(service, "sda-postgres", "", "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{
		"create", "--name", "sda-postgres",
		"--publish", "5432:5432",
		"--publish", "127.0.0.1:15432:5432",
		"--publish", "[::1]:25432:5432",
		"postgres:latest",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildCreateArgs() =\n  %v\nwant\n  %v", got, want)
	}
}

func TestBuildCreateArgs_VolumeOptions(t *testing.T) {
	service := &config.V1Service{
		Name: "postgres",
		Docker: config.Docker{
			ImageName: "postgres",
			Volumes: []config.Volume{
				{Source: "/srv/pg", Target: "/var/lib/postgresql/data", Options: "ro"},
			},
		},
	}
	service.Version = "16"

	got, err := buildCreateArgs(service, "sda-postgres", "sda", "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for i, arg := range got {
		if arg == "--volume" && i+1 < len(got) && got[i+1] == "/srv/pg:/var/lib/postgresql/data:ro" {
			return
		}
	}
	t.Fatalf("expected --volume /srv/pg:/var/lib/postgresql/data:ro in %v", got)
}

func TestBuildCreateArgs_Labels(t *testing.T) {
	service := &config.V1Service{
		Name:   "redis",
		Docker: config.Docker{ImageName: "redis"},
	}
	service.Version = "7"

	got, err := buildCreateArgs(service, "sda-redis", "", "", testAPI("sda").managedLabels("redis"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{
		"create", "--name", "sda-redis",
		"--label", "sda.managed=true",
		"--label", "sda.service=redis",
		"--label", "sda.prefix=sda",
		"redis:7",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildCreateArgs() =\n  %v\nwant\n  %v", got, want)
	}
}
