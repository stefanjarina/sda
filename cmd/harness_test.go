package cmd

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/spf13/viper"

	"github.com/stefanjarina/sda/internal/catalog"
	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/compose/dockertest"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// testCatalogServices is the catalog the harness ships instead of the
// embedded one: real service folders copied from it, so commands see real
// files, but a fixed set, so adding a service to the catalog changes no cmd
// test or golden file.
var testCatalogServices = []string{"cassandra", "mariadb", "mongodb", "mysql", "postgres", "qdrant", "redis", "valkey"}

var testCatalog = sync.OnceValue(func() *catalog.Catalog {
	src := catalog.Embedded().FS()
	m := fstest.MapFS{}
	for _, name := range testCatalogServices {
		err := fs.WalkDir(src, name, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := fs.ReadFile(src, path)
			m[path] = &fstest.MapFile{Data: data, Mode: 0o644}
			return err
		})
		if err != nil {
			panic(fmt.Sprintf("test catalog: %s: %v", name, err))
		}
	}
	return catalog.New(m)
})

var update = flag.Bool("update", false, "rewrite golden files in testdata/")

const testGlobal = `prefix: sda
defaultNetwork: sda-net
defaultPassword: Default123++
portConflict: fail
`

// Fixture services. postgres and redis shadow catalog names (their state is
// "modified": on disk, not in the manifest, different from the catalog);
// stack is a custom multi-member service.
const pgCompose = `services:
  postgres:
    image: postgres:${SDA_VERSION:-16}
    environment:
      POSTGRES_PASSWORD: ${SDA_PASSWORD:-Start123++}
    ports:
      - "${SDA_PORT_5432:-5432}:5432"
    volumes:
      - data:/var/lib/postgresql
volumes:
  data:
`

const pgMeta = `name: PostgreSQL
description: Relational database
category: sql
connect:
  - cli: psql -U postgres -W {{.PASSWORD}}
endpoints:
  - name: db
    url: 'postgresql://postgres:{{.PASSWORD}}@{{.HOST}}:{{port 5432}}/postgres'
`

const redisCompose = `services:
  redis:
    image: redis:7
    ports:
      - "${SDA_PORT_6379:-6379}:6379"
`

const stackCompose = `services:
  web:
    image: nginx:1
    ports:
      - "${SDA_PORT_WEB_80:-8080}:80"
  api:
    image: api:1
    ports:
      - "${SDA_PORT_API_3000:-3000}:3000"
      - "9000:9000"
  db:
    image: postgres:16
    expose: ["5432"]
`

const stackMeta = `name: Stack
description: Web, API and database
category: platform
primary: web
entry: [api]
connect:
  - member: db
    cli: psql -U postgres
  - member: api
    web: 'http://{{.HOST}}:{{port 3000}}'
endpoints:
  - name: web
    url: 'http://{{.HOST}}:{{port 80}}'
  - name: api
    member: api
    url: 'http://{{.HOST}}:{{port "api" 3000}}/v1'
  - name: db
    member: db
    url: 'postgresql://postgres:{{env "DB_PASSWORD"}}@{{.NAME}}:5432'
`

// harness runs sda commands end to end - real cobra tree, real config
// directory - with docker replaced by a FakeRunner and prompts answered from
// a script.
type harness struct {
	t       *testing.T
	dir     string
	cfgPath string
	fake    *dockertest.FakeRunner
	answers []bool
	prompts []string
	opened  []string
	openErr error // returned by the stubbed openURL
	edited  [][]string
}

type result struct {
	code   int
	stdout string
	stderr string
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Setenv("DOCKER_HOST", "")
	for _, k := range []string{"SDA_PASSWORD", "SDA_VERSION", "SDA_NETWORK", "VISUAL", "EDITOR", "NO_COLOR"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	dir := t.TempDir()
	h := &harness{t: t, dir: dir, cfgPath: filepath.Join(dir, "sda.yaml"), fake: &dockertest.FakeRunner{}}
	writeFile(t, h.cfgPath, testGlobal)
	writeFile(t, h.svcFile("postgres", "compose.yaml"), pgCompose)
	writeFile(t, h.svcFile("postgres", "sda.yaml"), pgMeta)
	writeFile(t, h.svcFile("redis", "compose.yaml"), redisCompose)
	writeFile(t, h.svcFile("stack", "compose.yaml"), stackCompose)
	writeFile(t, h.svcFile("stack", "sda.yaml"), stackMeta)
	writeFile(t, h.svcFile("stack", ".env"), "DB_PASSWORD=fromdotenv\n")

	// Fallbacks: an empty model, no containers.
	h.fake.On("config", "--format", "json").Returns(`{"services":{}}`)
	h.model("postgres", pgModel(5432), pgRaw)
	h.model("redis", redisModel, redisRaw)
	h.model("stack", stackModel, stackRaw)

	oldEngine, oldConfirm, oldOpen, oldEditor, oldTTY, oldCatalog := newEngine, confirm, openURL, runEditor, stdioIsTerminal, shippedCatalog
	shippedCatalog = testCatalog
	newEngine = func(g *config.Global) (*compose.Engine, error) {
		e, err := compose.NewWithRunner(g, h.fake)
		if err != nil {
			return nil, err
		}
		e.Stdout, e.Stderr = os.Stdout, os.Stderr
		return e, nil
	}
	confirm = func(question string) (bool, error) {
		if utils.JSONMode() {
			return utils.Confirm(question) // refuses without prompting
		}
		h.prompts = append(h.prompts, question)
		if len(h.answers) == 0 {
			t.Errorf("unexpected prompt %q", question)
			return false, nil
		}
		answer := h.answers[0]
		h.answers = h.answers[1:]
		return answer, nil
	}
	openURL = func(u string) error {
		if h.openErr != nil {
			return h.openErr
		}
		h.opened = append(h.opened, u)
		return nil
	}
	runEditor = func(argv []string) error {
		h.edited = append(h.edited, argv)
		return nil
	}
	stdioIsTerminal = func() bool { return false }
	t.Cleanup(func() {
		newEngine, confirm, openURL, runEditor, stdioIsTerminal, shippedCatalog = oldEngine, oldConfirm, oldOpen, oldEditor, oldTTY, oldCatalog
		viper.Reset()
		cfgFile = ""
		app = nil
		if len(h.answers) != 0 {
			t.Errorf("unconsumed prompt answers: %v", h.answers)
		}
	})
	return h
}

func (h *harness) svcFile(service, file string) string {
	return filepath.Join(h.dir, "services", service, file)
}

// answer queues replies for the next confirmation prompts.
func (h *harness) answer(answers ...bool) *harness {
	h.answers = append(h.answers, answers...)
	return h
}

// model stubs the resolved and raw compose model of a service.
func (h *harness) model(service, resolved, raw string) {
	project := "sda-" + service
	h.fake.On(project, "config", "--format", "json").Returns(resolved)
	h.fake.On(project, "config", "--format", "json", "--no-interpolate").Returns(raw)
}

// stack stubs `docker ps` for one project (StackOf) with container lines.
func (h *harness) stack(service string, lines ...string) *dockertest.Stub {
	return h.fake.On("ps", "label=com.docker.compose.project=sda-"+service).Returns(strings.Join(lines, ""))
}

// status stubs `docker ps` for every project (Status).
func (h *harness) status(lines ...string) *dockertest.Stub {
	return h.fake.On("ps", "label=com.docker.compose.project").Returns(strings.Join(lines, ""))
}

func (h *harness) run(args ...string) result {
	h.t.Helper()
	viper.Reset()
	cfgFile = ""
	root := newRootCmd()
	// --config goes before a "--" so it is not passed on as part of an
	// exec'd command.
	cfg := []string{"--config", h.cfgPath}
	if i := slices.Index(args, "--"); i >= 0 {
		args = slices.Concat(args[:i], cfg, args[i:])
	} else {
		args = append(args, cfg...)
	}

	var res result
	res.stdout, res.stderr = captureOutput(h.t, func() {
		res.code = execute(root, args)
	})
	return res
}

// readFile returns a file's content ("" when missing).
func (h *harness) readFile(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

// captureOutput runs fn with os.Stdout and os.Stderr redirected to pipes.
func captureOutput(t *testing.T, fn func()) (string, string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW

	var stdout, stderr bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = io.Copy(&stdout, outR) }()
	go func() { defer wg.Done(); _, _ = io.Copy(&stderr, errR) }()

	restore := func() {
		os.Stdout, os.Stderr = oldOut, oldErr
		_ = outW.Close()
		_ = errW.Close()
		wg.Wait()
	}
	defer func() {
		if r := recover(); r != nil {
			restore()
			panic(r)
		}
	}()
	fn()
	restore()
	return stdout.String(), stderr.String()
}

func (r result) expect(t *testing.T, code int) result {
	t.Helper()
	if r.code != code {
		t.Fatalf("exit code = %d, want %d\nstdout: %s\nstderr: %s", r.code, code, r.stdout, r.stderr)
	}
	return r
}

// ok expects exit 0 and nothing on stderr.
func (r result) ok(t *testing.T) result {
	t.Helper()
	r.expect(t, 0)
	if r.stderr != "" {
		t.Errorf("stderr must be empty on success, got %q", r.stderr)
	}
	return r
}

func (r result) contains(t *testing.T, wants ...string) result {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(r.stdout, w) {
			t.Errorf("stdout lacks %q:\n%s", w, r.stdout)
		}
	}
	return r
}

func (r result) errContains(t *testing.T, wants ...string) result {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(r.stderr, w) {
			t.Errorf("stderr lacks %q:\n%s", w, r.stderr)
		}
	}
	return r
}

// jsonError expects exit 1, empty stderr, and a single {"error": ...} JSON
// object on stdout whose message contains every want.
func (r result) jsonError(t *testing.T, wants ...string) result {
	t.Helper()
	r.expect(t, 1)
	if r.stderr != "" {
		t.Errorf("stderr must be empty in JSON mode, got %q", r.stderr)
	}
	doc := decodeJSON[map[string]string](t, r.stdout)
	msg, ok := doc["error"]
	if !ok || len(doc) != 1 {
		t.Errorf("stdout must be a single {\"error\": ...} object, got %v", doc)
	}
	for _, w := range wants {
		if !strings.Contains(msg, w) {
			t.Errorf("JSON error %q lacks %q", msg, w)
		}
	}
	return r
}

func decodeJSON[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("stdout is not a single JSON document: %v\n%s", err, s)
	}
	return v
}

// golden compares got with testdata/<name>.golden (-update rewrites it).
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		writeFile(t, path, got)
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./cmd -update)", err)
	}
	if strings.ReplaceAll(string(want), "\r\n", "\n") != got {
		t.Errorf("%s differs (go test ./cmd -update to accept):\n--- got\n%s\n--- want\n%s", path, got, want)
	}
}

// --- compose model fixtures --------------------------------------------------

func pgModel(port int) string {
	return fmt.Sprintf(`{"name":"sda-postgres","services":{"postgres":{"image":"postgres:16","ports":[{"target":5432,"published":"%d","protocol":"tcp"}]}}}`, port)
}

const pgRaw = `{"name":"sda-postgres","services":{"postgres":{"image":"postgres:${SDA_VERSION:-16}","ports":["${SDA_PORT_5432:-5432}:5432"]}}}`

const redisModel = `{"name":"sda-redis","services":{"redis":{"image":"redis:7","ports":[{"target":6379,"published":"6379","protocol":"tcp"}]}}}`

const redisRaw = `{"name":"sda-redis","services":{"redis":{"image":"redis:7","ports":["${SDA_PORT_6379:-6379}:6379"]}}}`

const stackModel = `{"name":"sda-stack","services":{
 "web":{"image":"nginx:1","ports":[{"target":80,"published":"8080","protocol":"tcp"}]},
 "api":{"image":"api:1","ports":[{"target":3000,"published":"3000","protocol":"tcp"},{"target":9000,"published":"9000","protocol":"tcp"}]},
 "db":{"image":"postgres:16"}}}`

const stackRaw = `{"name":"sda-stack","services":{
 "web":{"image":"nginx:1","ports":["${SDA_PORT_WEB_80:-8080}:80"]},
 "api":{"image":"api:1","ports":["${SDA_PORT_API_3000:-3000}:3000","9000:9000"]},
 "db":{"image":"postgres:16"}}}`

// container is a docker ps line of member in project sda-<service>.
func container(service, member, state, ports string, extra ...string) string {
	return dockertest.ComposeContainerLine("sda-"+service, member, state, ports, extra...)
}

// withID is container with another container ID (a recreated container).
func withID(line, id string) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(line), &m)
	m["ID"] = id
	out, _ := json.Marshal(m)
	return string(out) + "\n"
}

// composePs renders `docker compose ps --format json` lines.
func composePs(service, member, state, health string, publishers ...compose.Publisher) string {
	c := compose.ComposeContainer{
		ID: "id", Name: "sda-" + service + "-" + member + "-1", Service: member, State: state,
		Health: health, Image: member + ":latest", Publishers: publishers,
	}
	out, _ := json.Marshal(c)
	return string(out) + "\n"
}

func pub(host, container int) compose.Publisher {
	return compose.Publisher{URL: "0.0.0.0", TargetPort: container, PublishedPort: host, Protocol: "tcp"}
}

func itoa(n int) string { return strconv.Itoa(n) }

// dockerPsLine is a plain docker ps line of a running container.
func dockerPsLine(name, ports string, labels ...string) string {
	return dockertest.PsLine("id-"+name, name, "img:1", "running", "Up 2 minutes", ports, labels...)
}

// exitErr returns a real *exec.ExitError with the given status.
func exitErr(t *testing.T, code int) error {
	t.Helper()
	c := exec.Command(os.Args[0], "-test.run=^TestHelperExit$")
	c.Env = append(os.Environ(), "SDA_HELPER_EXIT="+itoa(code))
	err := c.Run()
	if _, ok := compose.ExitCode(err); !ok {
		t.Fatalf("helper exit: %v", err)
	}
	return err
}

func TestHelperExit(t *testing.T) {
	if code := os.Getenv("SDA_HELPER_EXIT"); code != "" {
		n, _ := strconv.Atoi(code)
		os.Exit(n)
	}
}
