package catalog_test

// Catalog conventions (spec 04 › Conventions for shipped services), checked
// for every shipped service without Docker: compose.yaml is parsed with
// go.yaml.in/yaml/v3, sda.yaml with the config decoder, and every template is
// rendered against the ports the compose file publishes by default.

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/stefanjarina/sda/internal/catalog"
	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/compose/dockertest"
	"github.com/stefanjarina/sda/internal/config"
)

// v1Services are the 40 services of sda v1, all converted in phase 3.
var v1Services = []string{
	"mssql", "postgres", "pgvector", "timescaledb", "mariadb", "mysql", "firebird", "cockroachdb", "crate",
	"clickhouse", "trino", "influxdb",
	"mongodb", "ravendb", "couchbase", "rethinkdb", "surrealdb", "dynamodb",
	"cassandra", "scylladb", "aerospike",
	"neo4j", "arangodb",
	"redis", "redispersistent", "valkey", "memcached", "etcd",
	"redpanda", "rabbitmq", "nats",
	"rustfs",
	"elasticsearch", "solr", "meilisearch", "qdrant",
	"adminer", "mailpit", "keycloak", "portainer",
}

// withoutHealthcheck lists entry members that ship no healthcheck, and why
// (rule 9: only where the image has a usable probe). "service" or
// "service/member".
var withoutHealthcheck = map[string]string{
	"trino":     "the image declares its own HEALTHCHECK",
	"ravendb":   "the image declares its own HEALTHCHECK",
	"mailpit":   "the image declares its own HEALTHCHECK",
	"memcached": "no probe tool (curl, wget, nc) in the image",
	"nats":      "scratch image, no probe tool",
	"portainer": "scratch-like image, no probe tool",
	"qdrant":    "no probe tool (curl, wget, nc) in the image",
	"keycloak":  "no probe tool in the image; health endpoints need KC_HEALTH_ENABLED",
	"firebird":  "no HTTP endpoint and no verified isql probe",
	"crate":     "probe tools not verified for the image",
	"dynamodb":  "probe tools not verified for the image",
}

const defaultPassword = "Start123++"

type composeFile struct {
	Services map[string]map[string]any `yaml:"services"`
	Volumes  map[string]any            `yaml:"volumes"`
	Networks map[string]any            `yaml:"networks"`
	Rest     map[string]any            `yaml:",inline"`
}

var (
	portRe        = regexp.MustCompile(`^\$\{(SDA_PORT_[A-Z0-9_]+):-([0-9]+)\}:([0-9]+)$`)
	passwordRe    = regexp.MustCompile(`\$\{SDA_PASSWORD[^}]*\}`)
	versionRe     = regexp.MustCompile(`:\$\{SDA_VERSION:-[^}]+\}$`)
	volumeNameRe  = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	categoryRe    = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	forbiddenKeys = []string{"build", "container_name", "profiles", "restart"}
)

func loadCompose(t *testing.T, c *catalog.Catalog, name string) composeFile {
	t.Helper()
	data, err := c.ReadFile(name, "compose.yaml")
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var f composeFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		t.Fatalf("%s/compose.yaml: %v", name, err)
	}
	return f
}

func loadMeta(t *testing.T, c *catalog.Catalog, name string, members []string) config.Meta {
	t.Helper()
	data, err := c.ReadFile(name, config.MetaFileName)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	m, unknown, err := config.ParseMeta(data, name)
	if err != nil {
		t.Fatalf("%s/sda.yaml: %v", name, err)
	}
	if len(unknown) > 0 {
		t.Errorf("%s/sda.yaml: unknown keys %v", name, unknown)
	}
	if err := m.Validate(); err != nil {
		t.Errorf("%s/sda.yaml: %v", name, err)
	}
	if err := m.Resolve(members); err != nil {
		t.Errorf("%s/sda.yaml: %v", name, err)
	}
	return m
}

func members(f composeFile) []string {
	var out []string
	for m := range f.Services {
		out = append(out, m)
	}
	slices.Sort(out)
	return out
}

func TestCatalogHasV1Services(t *testing.T) {
	names, err := catalog.Embedded().List()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range v1Services {
		if !slices.Contains(names, want) {
			t.Errorf("catalog lacks v1 service %q", want)
		}
	}
}

func TestCatalogConventions(t *testing.T) {
	c := catalog.Embedded()
	names, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			checkService(t, c, name)
		})
	}
}

func checkService(t *testing.T, c *catalog.Catalog, name string) {
	files, err := c.Files(name)
	if err != nil {
		t.Fatal(err)
	}
	// compose.yaml: rule 1 (file name).
	for _, alt := range []string{"compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		if slices.Contains(files, alt) {
			t.Errorf("ships %s: the compose file must be compose.yaml", alt)
		}
	}
	if !slices.Contains(files, "compose.yaml") || !slices.Contains(files, config.MetaFileName) {
		t.Fatalf("files = %v, want compose.yaml and sda.yaml", files)
	}
	for _, f := range files {
		if config.IsLocalFile(f) {
			t.Errorf("ships local file %s", f)
		}
	}
	raw, _ := c.ReadFile(name, "compose.yaml")
	text := string(raw)

	// Rule 11: header comment.
	if !strings.HasPrefix(text, "# ") {
		t.Error("compose.yaml must start with a header comment")
	}

	f := loadCompose(t, c, name)
	mem := members(f)
	if len(mem) == 0 {
		t.Fatal("compose.yaml defines no services")
	}
	// Rule 1: no name:, no version:.
	for _, key := range []string{"name", "version"} {
		if _, ok := f.Rest[key]; ok {
			t.Errorf("top-level %s: is not allowed", key)
		}
	}
	// Rule 3: never mention the shared network.
	g := config.DefaultGlobal()
	for _, s := range []string{g.Network, "SDA_NETWORK"} {
		if strings.Contains(text, s) {
			t.Errorf("compose.yaml mentions the shared network (%s)", s)
		}
	}
	for net, def := range f.Networks {
		if m, ok := def.(map[string]any); ok && m["external"] == true {
			t.Errorf("network %s is external: the shared network is added by sda", net)
		}
	}
	// Rule 5: passwords through SDA_PASSWORD with the v1 default.
	for _, ref := range passwordRe.FindAllString(text, -1) {
		if ref != "${SDA_PASSWORD:-"+defaultPassword+"}" {
			t.Errorf("password reference %s, want ${SDA_PASSWORD:-%s}", ref, defaultPassword)
		}
	}
	// Rule 8: top-level volumes with short names, not external.
	for v, def := range f.Volumes {
		if !volumeNameRe.MatchString(v) {
			t.Errorf("volume name %q is not short (data, config, ...)", v)
		}
		if m, ok := def.(map[string]any); ok && (m["external"] == true || m["name"] != nil) {
			t.Errorf("volume %s must be a project volume (no external:, no name:)", v)
		}
	}

	meta := loadMeta(t, c, name, mem)
	// sda.yaml rules 1 and 2.
	if !hasKey(c, name, "name") || meta.Name == "" {
		t.Error("sda.yaml: name is not set")
	}
	if meta.Description == "" {
		t.Error("sda.yaml: description is not set")
	}
	if !categoryRe.MatchString(meta.Category) {
		t.Errorf("sda.yaml: category %q is not a lower-case word", meta.Category)
	}
	if primarySet := hasKey(c, name, "primary"); primarySet != (len(mem) > 1) {
		t.Errorf("sda.yaml: primary must be set exactly for multi-member stacks (members %v)", mem)
	}

	for _, m := range mem {
		checkMember(t, name, m, f, meta, len(mem) == 1)
	}
}

func checkMember(t *testing.T, service, member string, f composeFile, meta config.Meta, single bool) {
	svc := f.Services[member]
	// Rules 2 and 10.
	for _, key := range forbiddenKeys {
		if _, ok := svc[key]; ok {
			t.Errorf("%s: %s: is not allowed", member, key)
		}
	}
	// Rule 4: image tag through SDA_VERSION for single-member services.
	image, _ := svc["image"].(string)
	if image == "" {
		t.Errorf("%s: no image", member)
	} else if single && !versionRe.MatchString(image) {
		t.Errorf("%s: image %q must end with :${SDA_VERSION:-<default>}", member, image)
	}
	// Rules 6 and 7: published ports.
	ports, _ := svc["ports"].([]any)
	if len(ports) > 0 && !meta.IsEntry(member) {
		t.Errorf("%s: internal members must not publish ports (use expose:)", member)
	}
	for _, p := range ports {
		s, ok := p.(string)
		if !ok {
			t.Errorf("%s: port %v must use the short string syntax", member, p)
			continue
		}
		m := portRe.FindStringSubmatch(s)
		if m == nil {
			t.Errorf("%s: port %q must be \"${SDA_PORT_<N>:-<host>}:<N>\" (no host IP)", member, s)
			continue
		}
		want := "SDA_PORT_" + m[3]
		if !single {
			want = "SDA_PORT_" + strings.ToUpper(strings.ReplaceAll(member, "-", "_")) + "_" + m[3]
		}
		if m[1] != want {
			t.Errorf("%s: port %q uses %s, want %s", member, s, m[1], want)
		}
	}
	// Rule 8: named volumes; bind mounts only for read-only companion files
	// and the Docker socket.
	vols, _ := svc["volumes"].([]any)
	for _, v := range vols {
		s, ok := v.(string)
		if !ok {
			t.Errorf("%s: volume %v must use the short syntax", member, v)
			continue
		}
		parts := strings.Split(s, ":")
		src := parts[0]
		switch {
		case len(parts) < 2:
			t.Errorf("%s: anonymous volume %q: name it", member, s)
		case src == "/var/run/docker.sock":
		case strings.HasPrefix(src, "./"):
			if len(parts) < 3 || !strings.Contains(parts[2], "ro") {
				t.Errorf("%s: bind mount %q must be read-only", member, s)
			}
		case strings.ContainsAny(src, "/.~$"):
			t.Errorf("%s: bind mount %q is not allowed (named volumes only)", member, s)
		default:
			if _, ok := f.Volumes[src]; !ok {
				t.Errorf("%s: volume %s is not declared under top-level volumes:", member, src)
			}
		}
	}
	// Rule 9: healthchecks for entry members, unless listed with a reason.
	if meta.IsEntry(member) {
		key := service
		if !single {
			key += "/" + member
		}
		_, has := svc["healthcheck"]
		reason, exempt := withoutHealthcheck[key]
		switch {
		case !has && !exempt:
			t.Errorf("%s: entry member without healthcheck (add one, or list it in withoutHealthcheck with a reason)", member)
		case has && exempt:
			t.Errorf("%s: has a healthcheck but withoutHealthcheck says %q", member, reason)
		}
		if hc, ok := svc["healthcheck"].(map[string]any); ok {
			test, _ := hc["test"].([]any)
			if len(test) < 2 || (test[0] != "CMD" && test[0] != "CMD-SHELL") {
				t.Errorf("%s: healthcheck test %v must be [\"CMD\", ...] or [\"CMD-SHELL\", ...]", member, hc["test"])
			}
		}
	}
}

// hasKey reports whether a service's sda.yaml sets a top-level key.
func hasKey(c *catalog.Catalog, name, key string) bool {
	data, _ := c.ReadFile(name, config.MetaFileName)
	var m map[string]any
	_ = yaml.Unmarshal(data, &m)
	_, ok := m[key]
	return ok
}

// TestCatalogTemplatesRender renders every connect / endpoint template of
// every service against its default model: the catalog is materialized into
// a temp config dir, prepared by the engine (no docker process), and the
// ports are the defaults of its ${SDA_PORT_<N>:-<host>} expressions.
func TestCatalogTemplatesRender(t *testing.T) {
	dir := t.TempDir()
	if _, err := config.Initialize(filepath.Join(dir, config.GlobalFileName), catalog.Embedded(), "test"); err != nil {
		t.Fatal(err)
	}
	g := config.DefaultGlobal()
	g.Dir = dir
	e, err := compose.NewWithRunner(&g, &dockertest.FakeRunner{})
	if err != nil {
		t.Fatal(err)
	}
	c := catalog.Embedded()
	names, _ := c.List()
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			svc, ok := config.LoadService(dir, name)
			if !ok {
				t.Fatal("not materialized")
			}
			p, err := e.Prepare(svc, nil)
			if err != nil {
				t.Fatal(err)
			}
			bindings := defaultBindings(loadCompose(t, c, name))
			eps, err := compose.RenderEndpoints(p, bindings, "")
			if err != nil {
				t.Fatal(err)
			}
			for _, ep := range eps {
				checkRendered(t, "endpoint "+ep.Name, ep.URL)
			}
			for _, conn := range p.Meta.Connect {
				for kind, text := range map[string]string{"cli": conn.CLI, "web": conn.Web} {
					if text == "" {
						continue
					}
					out, err := compose.Render(text, compose.RenderContext{Project: p, Member: conn.Member, Bindings: bindings})
					if err != nil {
						t.Fatalf("connect %s %s: %v", conn.Member, kind, err)
					}
					checkRendered(t, "connect "+kind, out)
				}
			}
		})
	}
}

func checkRendered(t *testing.T, what, out string) {
	t.Helper()
	if out == "" || strings.Contains(out, "{{") || strings.Contains(out, "<no value>") {
		t.Errorf("%s rendered to %q", what, out)
	}
	if strings.Contains(out, "${") {
		t.Errorf("%s contains an uninterpolated variable: %q", what, out)
	}
}

func defaultBindings(f composeFile) []compose.PortBinding {
	var out []compose.PortBinding
	for member, svc := range f.Services {
		ports, _ := svc["ports"].([]any)
		for _, p := range ports {
			s, _ := p.(string)
			m := portRe.FindStringSubmatch(s)
			if m == nil {
				continue // reported by TestCatalogConventions
			}
			host, _ := strconv.Atoi(m[2])
			container, _ := strconv.Atoi(m[3])
			out = append(out, compose.PortBinding{Member: member, Container: container, Host: host})
		}
	}
	return out
}
