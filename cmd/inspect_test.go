package cmd

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/compose"
)

// --- ls ---------------------------------------------------------------------------

func lsStatus(h *harness) {
	h.status(
		container("postgres", "postgres", "running", "0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp"),
		container("redis", "redis", "exited", ""),
		container("stack", "web", "running", "0.0.0.0:8080->80/tcp"),
		container("stack", "api", "exited", ""),
		container("stack", "db", "running", "5432/tcp"),
		container("gone", "app", "created", ""),
		container("postgres", "postgres", "running", "", "com.docker.compose.oneoff=True"),
	)
}

func TestLsModes(t *testing.T) {
	h := newHarness(t)
	lsStatus(h)
	golden(t, "ls_running", h.run("ls", "--no-color").ok(t).stdout)
	golden(t, "ls_created", h.run("ls", "-c", "--no-color").ok(t).stdout)
	golden(t, "ls_stopped", h.run("ls", "-s", "--no-color").ok(t).stdout)

	res := h.run("ls", "-c", "--json").ok(t)
	items := decodeJSON[[]lsItem](t, res.stdout)
	var stack, gone lsItem
	for _, it := range items {
		switch it.Name {
		case "stack":
			stack = it
		case "gone":
			gone = it
		}
	}
	if stack.State != compose.StatePartial || stack.StatusIcon != "◐" || stack.Containers != (lsContainers{2, 3}) ||
		stack.Image != "web:latest" || stack.DisplayName != "Stack" || stack.Category != "platform" || !stack.Installed {
		t.Errorf("stack = %+v", stack)
	}
	if len(stack.Ports) != 1 || stack.Ports[0] != (lsPort{Member: "web", Host: 8080, Container: 80}) {
		t.Errorf("stack ports = %+v", stack.Ports)
	}
	if !gone.Orphaned || gone.Installed {
		t.Errorf("gone = %+v", gone)
	}
	if res := h.run("ls", "-f", "json").ok(t); !strings.HasPrefix(strings.TrimSpace(res.stdout), "[") {
		t.Errorf("-f json = %q", res.stdout)
	}
	h.run("ls", "-a", "-r").expect(t, 1).errContains(t, "only one of")
	h.run("ls", "--new").expect(t, 1).errContains(t, "require --catalog")
	h.run("ls", "--catalog", "--new", "--not-installed").expect(t, 1).errContains(t, "only one of --new or --not-installed")
	h.run("ls", "-f", "xml").expect(t, 1)
}

func TestLsFormatPortsAndEmpty(t *testing.T) {
	// formatPorts: non-wildcard HostIP and >4 truncation.
	ports := []lsPort{
		{Host: 5432, Container: 5432, HostIP: "127.0.0.1"},
		{Host: 8002, Container: 82},
		{Host: 8003, Container: 83},
		{Host: 8004, Container: 84},
		{Host: 8005, Container: 85},
		{Host: 8006, Container: 86},
	}
	if got, want := formatPorts(ports), "127.0.0.1:5432→5432, 8002→82, 8003→83, 8004→84, +2"; got != want {
		t.Errorf("formatPorts = %q, want %q", got, want)
	}
	if got, want := formatPorts(ports[:4]), "127.0.0.1:5432→5432, 8002→82, 8003→83, 8004→84"; got != want {
		t.Errorf("formatPorts(4) = %q, want %q", got, want)
	}

	// Non-wildcard HostIP through ls end to end.
	h := newHarness(t)
	h.status(container("postgres", "postgres", "running", "127.0.0.1:5432->5432/tcp"))
	h.run("ls", "--no-color").ok(t).contains(t, "127.0.0.1:5432→5432")

	// ls --catalog --new with 0 matches (all catalog services installed).
	for _, name := range testCatalogServices {
		writeFile(t, h.svcFile(name, "compose.yaml"), "services:\n  "+name+":\n    image: x\n")
	}
	if res := h.run("ls", "--catalog", "--new", "--no-color").ok(t); res.stdout != "No services found.\n" {
		t.Errorf("0-match catalog stdout = %q", res.stdout)
	}
	if res := h.run("ls", "--catalog", "--new", "--json").ok(t); strings.TrimSpace(res.stdout) != "[]" {
		t.Errorf("0-match catalog json = %q", res.stdout)
	}
}

func TestLsColor(t *testing.T) {
	h := newHarness(t)
	lsStatus(h)
	t.Setenv("NO_COLOR", "")
	os.Unsetenv("NO_COLOR")
	// Output is a pipe, so color is off unless forced; check the renderer.
	var b strings.Builder
	if err := writeLsTable(&b, []lsItem{{Name: "x", State: compose.StateRunning, StatusIcon: "●"}}, false, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), colorGreen+"●"+ansiReset) {
		t.Errorf("no color: %q", b.String())
	}
	if res := h.run("ls"); strings.Contains(res.stdout, "\033[") {
		t.Errorf("color on a pipe: %q", res.stdout)
	}
}

func TestLsAvailable(t *testing.T) {
	h := newHarness(t)
	lsStatus(h)
	golden(t, "ls_available", h.run("ls", "-a", "--no-color").ok(t).stdout)

	res := h.run("ls", "-a", "--json").ok(t)
	items := decodeJSON[[]lsItem](t, res.stdout)
	var names []string
	for _, it := range items {
		names = append(names, it.Name)
	}
	// By category (platform, sql, uncategorized last), then name.
	if !slices.Equal(names, []string{"stack", "postgres", "redis"}) {
		t.Errorf("names = %v", names)
	}
	if strings.Contains(res.stdout, "new services") {
		t.Error("summary line in JSON")
	}
}

func TestLsAvailableWithoutDocker(t *testing.T) {
	h := newHarness(t)
	h.status().Fails("Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?")
	res := h.run("ls", "-a", "--no-color").expect(t, 0).errContains(t, "Docker is not running", "service states are unknown")
	if !strings.Contains(res.stdout, "unknown") {
		t.Errorf("stdout = %q", res.stdout)
	}
	h.run("ls").expect(t, 1).errContains(t, "Docker is not running")
	h.run("ls", "-f", "json").jsonError(t, "Docker is not running")
}

func TestLsAvailableSummary(t *testing.T) {
	h := newHarness(t)
	h.status()
	// No manifest: every catalog service but postgres/redis is new.
	res := h.run("ls", "-a", "--no-color").ok(t)
	lines := strings.Split(strings.TrimSpace(res.stdout), "\n")
	want := fmt.Sprintf("%d new services in the catalog (sda ls --catalog)", len(testCatalogServices)-2)
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, want) {
		t.Errorf("summary = %q", last)
	}
}

// The summary counts only outdated services as upgradable (what config
// reset upgrades); conflicts are reported apart, removed ones not at all.
func TestLsAvailableSummaryUpgrades(t *testing.T) {
	h := newHarness(t)
	catalogEnv(t, h) // valkey outdated, qdrant modified, mysql conflict, cassandra removed
	h.status()
	res := h.run("ls", "-a", "--no-color").ok(t)
	lines := strings.Split(strings.TrimSpace(res.stdout), "\n")
	want := ", 1 can be upgraded (sda config reset), 1 has conflicts (sda config diff)"
	if last := lines[len(lines)-1]; !strings.HasSuffix(last, want) || !strings.Contains(last, "new service") {
		t.Errorf("summary = %q", last)
	}

	// A second conflict: plural verb, upgradable count unchanged.
	writeFile(t, h.svcFile("valkey", "compose.yaml"), "# mine\n")
	h.status()
	res = h.run("ls", "-a", "--no-color").ok(t)
	lines = strings.Split(strings.TrimSpace(res.stdout), "\n")
	if last := lines[len(lines)-1]; !strings.HasSuffix(last, "), 2 have conflicts (sda config diff)") || strings.Contains(last, "can be upgraded") {
		t.Errorf("summary = %q", last)
	}
}

func TestLsCatalog(t *testing.T) {
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.dir, "catalog.lock.json"), []byte(`{"version":1,"services":{"qdrant":{"files":{"compose.yaml":"sha256:x"}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	res := h.run("ls", "--catalog", "--no-color").ok(t)
	res.contains(t, "NAME", "CATEGORY", "DESCRIPTION", "STATUS", "Install with: sda up <name>")
	if len(h.fake.Calls()) != 0 {
		t.Errorf("ls --catalog must not call docker: %v", h.fake.Commands())
	}
	n := len(testCatalogServices)
	items := decodeJSON[[]catalogItem](t, h.run("ls", "--catalog", "--json").ok(t).stdout)
	status := map[string]string{}
	for _, it := range items {
		status[it.Name] = it.Status
	}
	if status["postgres"] != "installed" || status["qdrant"] != "removed" || status["mysql"] != "new" || len(items) != n {
		t.Errorf("status = %v (%d)", status, len(items))
	}
	if _, ok := status["stack"]; ok {
		t.Error("custom services are not in the catalog")
	}
	newOnly := decodeJSON[[]catalogItem](t, h.run("ls", "--catalog", "--new", "--json").ok(t).stdout)
	notInstalled := decodeJSON[[]catalogItem](t, h.run("ls", "--catalog", "--not-installed", "--json").ok(t).stdout)
	// postgres and redis are installed, qdrant was removed.
	if len(newOnly) != n-3 || len(notInstalled) != n-2 {
		t.Errorf("--new = %d, --not-installed = %d", len(newOnly), len(notInstalled))
	}
	var b strings.Builder
	_ = writeCatalogTable(&b, []catalogItem{{Name: "a", Status: catalogNew}, {Name: "b", Status: catalogRemoved}}, true)
	if !strings.Contains(b.String(), colorGreen+"a") || !strings.Contains(b.String(), colorDim+"b") {
		t.Errorf("catalog colors: %q", b.String())
	}
}

// --- show ---------------------------------------------------------------------

func TestShowInstalled(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.svcFile("stack", "override.env"), "SDA_PASSWORD=hidden\nSDA_PORT_WEB_80=8080\n")
	writeFile(t, h.svcFile("stack", "compose.override.yaml"), "services: {}\n")
	h.stack("stack", container("stack", "web", "running", ""), container("stack", "db", "running", ""))
	h.fake.On("sda-stack", "ps", "--all", "--format", "json").Returns(
		composePs("stack", "web", "running", "healthy", pub(8080, 80), compose.Publisher{URL: "::", TargetPort: 80, PublishedPort: 8080, Protocol: "tcp"}) +
			composePs("stack", "api", "running", "", pub(3000, 3000)) +
			composePs("stack", "db", "running", "healthy"))
	res := h.run("show", "stack").ok(t)
	out := strings.ReplaceAll(res.stdout, h.svcFile("stack", ""), "<folder>")
	golden(t, "show_stack", out)

	doc := decodeJSON[showResult](t, h.run("show", "stack", "--json", "-p", "pw").ok(t).stdout)
	if doc.OverrideEnv["SDA_PASSWORD"] != "****" || !doc.ComposeOverride || doc.State != compose.StateRunning || len(doc.Members) != 3 {
		t.Errorf("doc = %+v", doc)
	}
	if doc.Endpoints[0].URL != "http://localhost:8080" || doc.Endpoints[2].URL != "postgresql://postgres:fromdotenv@stack-db:5432" {
		t.Errorf("endpoints = %+v", doc.Endpoints)
	}
}

func TestShowNotCreatedAndPassword(t *testing.T) {
	h := newHarness(t)
	res := h.run("show", "postgres", "-p", "Other1").ok(t)
	res.contains(t, "PostgreSQL", "not created", "postgres:16", "db: postgresql://postgres:Other1@localhost:5432/postgres")
	if h.fake.Called("sda-postgres", "ps") {
		t.Error("compose ps for a stack that is not created")
	}
	if n := len(h.fake.CallsWith("sda-postgres", "config")); n != 1 {
		t.Errorf("compose config ran %d times, want 1 (images and endpoints share it): %v", n, h.fake.Commands())
	}
}

func TestShowStoppedStack(t *testing.T) {
	h := newHarness(t)
	h.stack("postgres", container("postgres", "postgres", "exited", ""))
	h.fake.On("sda-postgres", "ps", "--all", "--format", "json").Returns(composePs("postgres", "postgres", "exited", ""))
	res := h.run("show", "postgres").expect(t, 0)
	res.errContains(t, "warning: service 'postgres' is stopped, endpoints show configured ports")
	res.contains(t, "stopped", "db: postgresql://postgres:Default123++@localhost:5432/postgres")

	doc := decodeJSON[showResult](t, h.run("show", "postgres", "--json").ok(t).stdout)
	if doc.State != compose.StateStopped {
		t.Errorf("state = %q, want stopped", doc.State)
	}
	if len(doc.Warnings) != 1 || !strings.Contains(doc.Warnings[0], "service 'postgres' is stopped, endpoints show configured ports") {
		t.Errorf("warnings = %v", doc.Warnings)
	}
	if len(doc.Endpoints) != 1 || doc.Endpoints[0].URL != "postgresql://postgres:Default123++@localhost:5432/postgres" {
		t.Errorf("endpoints = %+v", doc.Endpoints)
	}
}

func TestShowConfiguredImages(t *testing.T) {
	h := newHarness(t)
	// web has a container (its actual image wins); api and db do not (configured image).
	h.stack("stack", container("stack", "web", "running", ""))
	h.fake.On("sda-stack", "ps", "--all", "--format", "json").Returns(composePs("stack", "web", "running", "healthy"))
	doc := decodeJSON[showResult](t, h.run("show", "stack", "--json").ok(t).stdout)
	images := map[string]string{}
	for _, m := range doc.Members {
		images[m.Member] = m.Image
	}
	want := map[string]string{"web": "web:latest", "api": "api:1", "db": "postgres:16"}
	if !maps.Equal(images, want) {
		t.Errorf("images = %v, want %v", images, want)
	}
	if n := len(h.fake.CallsWith("sda-stack", "config")); n != 1 {
		t.Errorf("compose config ran %d times, want 1: %v", n, h.fake.Commands())
	}
}

func TestShowConfiguredImagesFailureWarns(t *testing.T) {
	h := newHarness(t)
	h.fake.On("sda-postgres", "config", "--format", "json").Fails("invalid compose file")
	res := h.run("show", "postgres").expect(t, 0)
	res.errContains(t, "cannot read the configured images", "cannot render endpoints")
	res.contains(t, "not created")
}

func TestShowRenderFailureWarns(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.svcFile("postgres", "sda.yaml"), "endpoints:\n  - url: 'x://{{port 1}}'\n")
	h.run("show", "postgres").expect(t, 0).errContains(t, "warning: endpoint default")
}

func TestShowCatalogService(t *testing.T) {
	h := newHarness(t)
	res := h.run("show", "qdrant").ok(t)
	res.contains(t, "Qdrant", "Members:", "qdrant", "Not installed (sda up qdrant)")
	if len(h.fake.Calls()) != 0 {
		t.Errorf("show of a catalog service must not call docker: %v", h.fake.Commands())
	}
	if _, err := os.Stat(h.svcFile("qdrant", "")); err == nil {
		t.Error("show installed the service")
	}
	doc := decodeJSON[catalogShow](t, h.run("show", "qdrant", "--json").ok(t).stdout)
	if doc.Installed || doc.Name != "qdrant" || !slices.Equal(doc.Members, []string{"qdrant"}) {
		t.Errorf("doc = %+v", doc)
	}
	h.run("show", "nope").expect(t, 1).errContains(t, "Unknown service 'nope'")
}

// --- logs ----------------------------------------------------------------------

func TestLogs(t *testing.T) {
	h := newHarness(t)
	h.run("logs", "stack").expect(t, 1).errContains(t, "is not created")
	h.stack("stack", container("stack", "web", "running", ""))
	h.fake.On("sda-stack", "logs").Returns("web-1 | hello\n")
	h.run("logs", "stack").ok(t).contains(t, "web-1 | hello")
	if !h.fake.Called("sda-stack", "logs", "--tail", "100") {
		t.Errorf("calls = %v", h.fake.Commands())
	}
	h.run("logs", "stack", "db", "-f", "--tail", "5", "--timestamps").ok(t)
	last := h.fake.CallsWith("sda-stack", "logs")
	if args := last[len(last)-1].Args; !slices.Equal(args[len(args)-6:], []string{"logs", "--follow", "--tail", "5", "--timestamps", "db"}) {
		t.Errorf("argv = %v", args)
	}
	h.run("logs", "stack", "nope").expect(t, 1).errContains(t, "Unknown member 'nope' of stack (members: api, db, web)")
	// --json: logs stay a raw stream.
	h.run("logs", "stack", "--json").ok(t).contains(t, "web-1 | hello")
}

// --- connect / open / exec / url ---------------------------------------------------------

func stackRunning(h *harness) {
	h.stack("stack", container("stack", "web", "running", ""), container("stack", "api", "running", ""), container("stack", "db", "running", ""))
	h.fake.On("sda-stack", "ps", "--all", "--format", "json").Returns(
		composePs("stack", "web", "running", "", pub(8080, 80)) +
			composePs("stack", "api", "running", "", pub(3001, 3000)) +
			composePs("stack", "db", "running", ""))
}

func TestConnect(t *testing.T) {
	h := newHarness(t)
	h.run("connect", "postgres").expect(t, 1).errContains(t, "Service 'postgres' is not running (sda up postgres)")

	h.stack("postgres", container("postgres", "postgres", "running", ""))
	h.run("connect", "postgres", "-p", "pw").ok(t)
	if !h.fake.CalledInOrder("sda-postgres", "exec", "-T", "postgres", "psql", "-U", "postgres", "-W", "pw") {
		t.Errorf("calls = %v", h.fake.Commands())
	}

	stackRunning(h)
	h.run("connect", "stack").ok(t) // first item: db cli
	if !h.fake.CalledInOrder("sda-stack", "exec", "-T", "db", "psql", "-U", "postgres") {
		t.Errorf("calls = %v", h.fake.Commands())
	}
	h.run("connect", "stack", "api").ok(t).contains(t, "Opening http://localhost:3001")
	// --web without a member: the first item with a web UI, not the CLI-only first item.
	h.run("connect", "stack", "--web").ok(t).contains(t, "Opening http://localhost:3001")
	h.run("connect", "stack", "db", "--web").expect(t, 1).errContains(t, "No web UI for stack/db")
	h.run("connect", "stack", "web").expect(t, 1).errContains(t, "No connect command for stack/web (try: sda exec stack web -- sh)")
	h.run("connect", "redis").expect(t, 1).errContains(t, "No connect command for redis/redis (try: sda exec redis redis -- sh)")
	h.run("connect", "postgres", "--web").expect(t, 1).errContains(t, "No web UI for postgres/postgres")
	if !slices.Equal(h.opened, []string{"http://localhost:3001", "http://localhost:3001"}) {
		t.Errorf("opened = %v", h.opened)
	}

	h.fake.On("sda-postgres", "exec").FailsWith(exitErr(t, 3))
	h.run("connect", "postgres").expect(t, 3)
}

func TestConnectPartialWebJSONAndTTY(t *testing.T) {
	h := newHarness(t)

	// Partial stack: web is running, db is exited -> connect targeting db reports member not running.
	h.stack("stack", container("stack", "web", "running", ""), container("stack", "db", "exited", ""))
	h.run("connect", "stack").expect(t, 1).errContains(t, "stack/db is not running (sda up stack)")
	h.run("connect", "stack", "db").expect(t, 1).errContains(t, "stack/db is not running (sda up stack)")

	// --web --json emits a urlResult JSON document and opens the URL.
	stackRunning(h)
	res := h.run("connect", "stack", "--web", "--json").ok(t)
	if doc := decodeJSON[urlResult](t, res.stdout); doc != (urlResult{Name: "stack", Endpoint: "", URL: "http://localhost:3001"}) {
		t.Errorf("doc = %+v", doc)
	}
	if !slices.Equal(h.opened, []string{"http://localhost:3001"}) {
		t.Errorf("opened = %v", h.opened)
	}

	// TTY mode: stdioIsTerminal() == true omits -T from docker compose exec.
	h.stack("postgres", container("postgres", "postgres", "running", ""))
	stdioIsTerminal = func() bool { return true }
	h.run("connect", "postgres").ok(t)
	execCalls := h.fake.CallsWith("sda-postgres", "exec")
	if len(execCalls) != 1 {
		t.Fatalf("exec calls = %v", execCalls)
	}
	if slices.Contains(execCalls[0].Args, "-T") {
		t.Errorf("-T passed in TTY mode: %v", execCalls[0].Args)
	}
}

func TestOpen(t *testing.T) {
	h := newHarness(t)
	h.run("open", "stack").expect(t, 1).errContains(t, "Service 'stack' is not running (sda up stack)")
	stackRunning(h)
	h.run("open", "stack").ok(t).contains(t, "Opening http://localhost:3001")
	res := h.run("open", "stack", "web", "--json").ok(t)
	if doc := decodeJSON[urlResult](t, res.stdout); doc != (urlResult{Name: "stack", Endpoint: "web", URL: "http://localhost:8080"}) {
		t.Errorf("doc = %+v", doc)
	}
	h.run("open", "stack", "db").expect(t, 1).errContains(t, "Endpoint 'db' of stack is not a web URL (postgresql://postgres:fromdotenv@stack-db:5432); use sda url stack db")
	h.run("open", "stack", "nope").expect(t, 1).errContains(t, "Unknown endpoint 'nope' of stack (web endpoints: web, api)")

	// No web connect: the first http endpoint.
	writeFile(t, h.svcFile("stack", "sda.yaml"), strings.Replace(stackMeta, "    web: 'http://{{.HOST}}:{{port 3000}}'", "    cli: sh", 1))
	h.run("open", "stack").ok(t).contains(t, "Opening http://localhost:8080")

	h.stack("redis", container("redis", "redis", "running", ""))
	h.run("open", "redis").expect(t, 1).errContains(t, "Service 'redis' has nothing to open")

	// A browser that cannot be launched: only the error, one JSON document.
	h.openErr = errors.New("no browser")
	res = h.run("open", "stack", "--json").expect(t, 1)
	if doc := decodeJSON[map[string]string](t, res.stdout); doc["error"] != "Failed to open http://localhost:8080: no browser" {
		t.Errorf("stdout = %q", res.stdout)
	}
	if res := h.run("open", "stack").expect(t, 1); strings.Contains(res.stdout, "Opening") {
		t.Errorf("text mode printed %q although the launch failed", res.stdout)
	}
	h.openErr = nil
	if !slices.Equal(h.opened, []string{"http://localhost:3001", "http://localhost:8080", "http://localhost:8080"}) {
		t.Errorf("opened = %v", h.opened)
	}
}

func TestExec(t *testing.T) {
	h := newHarness(t)
	h.run("exec", "stack").expect(t, 1).errContains(t, "put the command after '--'")
	h.run("exec", "stack", "--").expect(t, 1).errContains(t, "requires a command")
	h.run("exec", "stack", "db", "x", "--", "sh").expect(t, 1)
	h.run("exec", "stack", "--", "sh").expect(t, 1).errContains(t, "Service 'stack' is not running")

	h.stack("stack", container("stack", "web", "running", ""), container("stack", "db", "exited", ""))
	h.run("exec", "stack", "--", "nginx", "-v").ok(t)
	if !h.fake.CalledInOrder("sda-stack", "exec", "-T", "web", "nginx", "-v") {
		t.Errorf("calls = %v", h.fake.Commands())
	}
	h.run("exec", "stack", "db", "--", "psql").expect(t, 1).errContains(t, "stack/db is not running")
	h.run("exec", "stack", "nope", "--", "sh").expect(t, 1).errContains(t, "Unknown member 'nope'")

	stdioIsTerminal = func() bool { return true }
	h.run("exec", "stack", "web", "--", "sh").ok(t)
	last := h.fake.CallsWith("sda-stack", "exec")
	if slices.Contains(last[len(last)-1].Args, "-T") {
		t.Errorf("-T with a terminal: %v", last[len(last)-1].Args)
	}

	h.fake.On("sda-stack", "exec").FailsWith(exitErr(t, 7))
	if res := h.run("exec", "stack", "--", "false").expect(t, 7); res.stderr != "" {
		t.Errorf("exec failure must add no output: %q", res.stderr)
	}
}

func TestURL(t *testing.T) {
	h := newHarness(t)
	res := h.run("url", "postgres").expect(t, 0)
	if res.stdout != "postgresql://postgres:Default123++@localhost:5432/postgres\n" {
		t.Errorf("stdout = %q", res.stdout)
	}
	if !strings.Contains(res.stderr, "not created, showing configured ports") {
		t.Errorf("stderr = %q", res.stderr)
	}
	res = h.run("url", "postgres", "--json").ok(t)
	if doc := decodeJSON[urlResult](t, res.stdout); doc != (urlResult{Name: "postgres", Endpoint: "db", URL: "postgresql://postgres:Default123++@localhost:5432/postgres"}) {
		t.Errorf("doc = %+v", doc)
	}

	stackRunning(h)
	if res := h.run("url", "stack").ok(t); res.stdout != "http://localhost:8080\n" {
		t.Errorf("stdout = %q", res.stdout)
	}
	h.run("url", "stack", "api").ok(t).contains(t, "http://localhost:3001/v1")
	res = h.run("url", "stack", "db", "--json").ok(t)
	if doc := decodeJSON[urlResult](t, res.stdout); doc.Endpoint != "db" || doc.URL != "postgresql://postgres:fromdotenv@stack-db:5432" {
		t.Errorf("doc = %+v", doc)
	}
	h.run("url", "stack", "nope").expect(t, 1).errContains(t, "Unknown endpoint 'nope' of stack (endpoints: web, api, db)")
	h.run("url", "redis").expect(t, 1).errContains(t, "Service 'redis' defines no endpoints")
	h.stack("postgres", container("postgres", "postgres", "running", ""))
	h.fake.On("sda-postgres", "ps", "--all", "--format", "json").Returns(composePs("postgres", "postgres", "running", "", pub(5555, 5432)))
	h.run("url", "postgres", "-p", "x").ok(t).contains(t, "postgresql://postgres:x@localhost:5555/postgres")

	writeFile(t, h.svcFile("postgres", "sda.yaml"), "endpoints:\n  - url: '{{port 1}}'\n")
	h.run("url", "postgres").expect(t, 1).errContains(t, "Endpoint 'default' of postgres", "not published")
}

// --- forward -------------------------------------------------------------------------

func TestForward(t *testing.T) {
	h := newHarness(t)
	h.run("forward", "stack", "db", "abc").expect(t, 1).errContains(t, "invalid port")
	h.run("forward", "stack", "db", "5432").expect(t, 1).errContains(t, "Service 'stack' is not running (sda up stack)")

	stackRunning(h)
	h.fake.On("inspect", "--type", "container").Returns(`{"sda-stack_default":{},"sda-net":{}}`)
	h.run("forward", "stack", "db", "5432:5433").ok(t).contains(t, "Forwarding 127.0.0.1:5433 -> stack/db:5432 (sda forward rm stack db)\n")
	run := h.fake.CallsWith("run", "-d", "--rm")
	if len(run) != 1 {
		t.Fatalf("calls = %v", h.fake.Commands())
	}
	for _, tok := range []string{"sda-forward-stack-db-5432", "sda-stack_default", "127.0.0.1:5433:5432", compose.SocatImage, "tcp-connect:db:5432"} {
		if !slices.Contains(run[0].Args, tok) {
			t.Errorf("run lacks %q: %v", tok, run[0].Args)
		}
	}
	res := h.run("forward", "stack", "db", "5432", "--json").ok(t)
	if doc := decodeJSON[compose.Forward](t, res.stdout); doc.HostPort != 5432 || doc.Member != "db" {
		t.Errorf("doc = %+v", doc)
	}
	h.run("forward", "stack", "nope", "1").expect(t, 1).errContains(t, "Unknown member 'nope'")

	h.fake.On("ps", "status=running").Returns(container("other", "x", "running", "0.0.0.0:5432->5432/tcp"))
	h.run("forward", "stack", "db", "5432").expect(t, 1).errContains(t, "port 127.0.0.1:5432 is used by sda service other", "Use 5432:5433")
	// Attached: a forward that fails its checks announces nothing.
	if res := h.run("forward", "stack", "db", "5432", "-a").expect(t, 1); res.stdout != "" {
		t.Errorf("failed attached forward printed %q", res.stdout)
	}

	h.run("forward", "stack", "db", "5432:6000", "-a").ok(t).contains(t, "Forwarding 127.0.0.1:6000 -> stack/db:5432 (Ctrl+C to stop)\n")
	if !h.fake.Called("run", "--rm", "127.0.0.1:6000:5432") || h.fake.Called("run", "-d", "127.0.0.1:6000:5432") {
		t.Errorf("calls = %v", h.fake.Commands())
	}

	// Attached with portConflict: increment: the announced port is the bound one.
	writeFile(t, h.cfgPath, strings.Replace(testGlobal, "portConflict: fail", "portConflict: increment", 1))
	h.run("forward", "stack", "db", "5432", "-a").ok(t).contains(t, "Forwarding 127.0.0.1:5433 -> stack/db:5432 (Ctrl+C to stop)\n")
	if !h.fake.Called("run", "--rm", "127.0.0.1:5433:5432") {
		t.Errorf("calls = %v", h.fake.Commands())
	}

	// Service-level portConflict overrides global (fail overrides global increment,
	// and increment overrides global fail).
	writeFile(t, h.svcFile("stack", "sda.yaml"), stackMeta+"portConflict: fail\n")
	h.run("forward", "stack", "db", "5432").expect(t, 1).errContains(t, "port 127.0.0.1:5432 is used by sda service other")

	writeFile(t, h.cfgPath, testGlobal)
	writeFile(t, h.svcFile("stack", "sda.yaml"), stackMeta+"portConflict: increment\n")
	h.run("forward", "stack", "db", "5432").ok(t).contains(t, "Forwarding 127.0.0.1:5433 -> stack/db:5432")
}

func TestForwardAttachSignals(t *testing.T) {
	for _, code := range []int{130, 143} {
		t.Run("exit_"+itoa(code), func(t *testing.T) {
			h := newHarness(t)
			stackRunning(h)
			h.fake.On("inspect", "--type", "container").Returns(`{"sda-stack_default":{},"sda-net":{}}`)
			h.fake.On("run", "--rm").FailsWith(exitErr(t, code))
			res := h.run("forward", "stack", "db", "5432:6000", "-a").ok(t)
			if want := "Forwarding 127.0.0.1:6000 -> stack/db:5432 (Ctrl+C to stop)\n"; res.stdout != want {
				t.Errorf("stdout = %q, want %q", res.stdout, want)
			}
		})
	}
	t.Run("non-signal exit fails", func(t *testing.T) {
		h := newHarness(t)
		stackRunning(h)
		h.fake.On("inspect", "--type", "container").Returns(`{"sda-stack_default":{},"sda-net":{}}`)
		h.fake.On("run", "--rm").FailsWith(exitErr(t, 1))
		h.run("forward", "stack", "db", "5432:6000", "-a").expect(t, 1).errContains(t, "Failed to forward stack/db:5432:")
	})
}

func TestParseForwardPort(t *testing.T) {
	for _, tc := range []struct {
		in       string
		port     int
		hostPort int
		wantErr  bool
	}{
		{in: "1", port: 1},
		{in: "65535", port: 65535},
		{in: "5432:1", port: 5432, hostPort: 1},
		{in: "5432:65535", port: 5432, hostPort: 65535},
		{in: "0", wantErr: true},
		{in: "65536", wantErr: true},
		{in: "5432:0", wantErr: true},
		{in: "5432:70000", wantErr: true},
		{in: "5432:abc", wantErr: true},
		{in: "abc", wantErr: true},
		{in: "", wantErr: true},
	} {
		port, hostPort, err := parseForwardPort(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseForwardPort(%q) = (%d, %d, nil), want error", tc.in, port, hostPort)
			}
			continue
		}
		if err != nil || port != tc.port || hostPort != tc.hostPort {
			t.Errorf("parseForwardPort(%q) = (%d, %d, %v), want (%d, %d, nil)", tc.in, port, hostPort, err, tc.port, tc.hostPort)
		}
	}
}

func TestForwardLsRm(t *testing.T) {
	h := newHarness(t)
	h.run("forward", "ls").ok(t).contains(t, "No forwards.")
	h.run("forward", "rm", "stack").ok(t).contains(t, "No matching forwards.")
	if res := h.run("forward", "rm", "stack", "--json").ok(t); strings.TrimSpace(res.stdout) != "[]" {
		t.Errorf("empty rm --json = %q, want []", res.stdout)
	}
	h.run("forward", "rm").expect(t, 1)
	h.run("forward", "rm", "stack", "--all").expect(t, 1)

	h.fake.On("ps", "label=sda.forward=true").Returns(
		forwardLine("stack", "db", 5432, 5433) + forwardLine("stack", "api", 3000, 3000) +
			forwardLine("postgres", "postgres", 5432, 15432) +
			dockerPsLine("sdax-forward-stack-db-1", "", "sda.forward=true"))
	res := h.run("forward", "ls").ok(t)
	res.contains(t, "SERVICE", "MEMBER", "FORWARD", "AGE", "127.0.0.1:5433 -> db:5432")
	if strings.Contains(res.stdout, "sdax") {
		t.Error("forwards of another prefix listed")
	}
	wantForwards := []compose.Forward{
		{Service: "postgres", Member: "postgres", Port: 5432, HostPort: 15432, Container: "sda-forward-postgres-postgres-5432"},
		{Service: "stack", Member: "api", Port: 3000, HostPort: 3000, Container: "sda-forward-stack-api-3000"},
		{Service: "stack", Member: "db", Port: 5432, HostPort: 5433, Container: "sda-forward-stack-db-5432"},
	}
	if items := decodeJSON[[]compose.Forward](t, h.run("forward", "ls", "--json").ok(t).stdout); !slices.Equal(items, wantForwards) {
		t.Errorf("items = %+v, want %+v", items, wantForwards)
	}
	// 3-arg filter (service + member + port)
	h.run("forward", "rm", "stack", "db", "5432").ok(t).contains(t, "Removed forward stack/db (127.0.0.1:5433 -> db:5432)")
	rm := h.fake.CallsWith("rm", "-f")
	if len(rm) != 1 || !slices.Equal(rm[0].Args, []string{"rm", "-f", "sda-forward-stack-db-5432"}) {
		t.Errorf("rm 3-arg = %v", rm)
	}
	// 2-arg filter (service + member)
	h.run("forward", "rm", "stack", "api").ok(t).contains(t, "Removed forward stack/api (127.0.0.1:3000 -> api:3000)")
	if rm := h.fake.CallsWith("rm", "-f"); len(rm) != 2 || !slices.Equal(rm[1].Args, []string{"rm", "-f", "sda-forward-stack-api-3000"}) {
		t.Errorf("rm 2-arg = %v", rm)
	}
	// 1-arg filter (service) with --json
	rmJSON := h.run("forward", "rm", "stack", "--json").ok(t)
	if items := decodeJSON[[]compose.Forward](t, rmJSON.stdout); !slices.Equal(items, wantForwards[1:]) {
		t.Errorf("rm 1-arg --json = %+v, want %+v", items, wantForwards[1:])
	}
	if rm := h.fake.CallsWith("rm", "-f"); len(rm) != 3 || !slices.Equal(rm[2].Args, []string{"rm", "-f", "sda-forward-stack-api-3000", "sda-forward-stack-db-5432"}) {
		t.Errorf("rm 1-arg = %v", rm)
	}
	h.run("forward", "rm", "--all").ok(t)
	if rm := h.fake.CallsWith("rm", "-f"); len(rm) != 4 || !slices.Equal(rm[3].Args, []string{"rm", "-f", "sda-forward-postgres-postgres-5432", "sda-forward-stack-api-3000", "sda-forward-stack-db-5432"}) {
		t.Errorf("rm --all = %v", rm)
	}
	h.run("forward", "rm", "stack", "db", "x").expect(t, 1).errContains(t, "invalid port")
}

// --- eject ---------------------------------------------------------------------------

func TestEject(t *testing.T) {
	h := newHarness(t)
	h.fake.On("sda-postgres", "config").Returns("name: sda-postgres\nservices: {}")
	res := h.run("eject", "postgres").ok(t)
	if want := "# Generated by sda eject postgres. Contains the resolved password and absolute paths.\nname: sda-postgres\nservices: {}\n"; res.stdout != want {
		t.Errorf("stdout = %q", res.stdout)
	}
	out := filepath.Join(h.dir, "out.yaml")
	h.run("eject", "postgres", "-o", out).ok(t).contains(t, "Wrote "+out)
	if got := h.readFile(out); !strings.HasPrefix(got, "# Generated by sda eject postgres") {
		t.Errorf("file = %q", got)
	}
	doc := decodeJSON[map[string]string](t, h.run("eject", "postgres", "--json").ok(t).stdout)
	if doc["name"] != "postgres" || !strings.Contains(doc["compose"], "name: sda-postgres") {
		t.Errorf("doc = %v", doc)
	}
}
