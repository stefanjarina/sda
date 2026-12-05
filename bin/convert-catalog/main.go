// convert-catalog is the throw-away phase 3 generator: it converts the v1
// services of cmd/defaultConfig.yaml into catalog folders
// (internal/catalog/services/<name>/{compose.yaml,sda.yaml}), and with
// -parity compares every converted service against v1 using the real
// `docker compose config` and writes spec/phase_3-parity.md.
//
// Deleted at the end of phase 3 (spec 04 › Conversion of the v1 services).
package main

import (
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type v1Config struct {
	Services []v1Service `yaml:"services"`
}

type v1Service struct {
	Name              string   `yaml:"name"`
	OutputName        string   `yaml:"outputName"`
	DefaultVersion    string   `yaml:"defaultVersion"`
	HasPassword       bool     `yaml:"hasPassword"`
	CliConnectCommand string   `yaml:"cliConnectCommand"`
	HasCliConnect     bool     `yaml:"hasCliConnect"`
	HasWebConnect     bool     `yaml:"hasWebConnect"`
	WebConnectURL     string   `yaml:"webConnectUrl"`
	ConnectionString  string   `yaml:"connectionString"`
	Docker            v1Docker `yaml:"docker"`

	comment  string // comment above the entry (section headers removed)
	category string // from the last "# --- X ---" section header
}

type v1Docker struct {
	ImageName    string   `yaml:"imageName"`
	EnvVars      []string `yaml:"envVars"`
	AdditionalDA []string `yaml:"additionalDockerArguments"`
	Commands     []string `yaml:"customAppCommands"`
	PortMappings []struct {
		Host      int    `yaml:"host"`
		Container int    `yaml:"container"`
		HostIP    string `yaml:"hostIp"`
	} `yaml:"portMappings"`
	Volumes []struct {
		Source  string `yaml:"source"`
		Target  string `yaml:"target"`
		IsNamed bool   `yaml:"isNamed"`
		Options string `yaml:"options"`
	} `yaml:"volumes"`
}

// health is a compose healthcheck. slow = JVM / heavy start (5s x 60).
type health struct {
	test []string
	slow bool
}

func cmd(args ...string) *health  { return &health{test: append([]string{"CMD"}, args...)} }
func shell(s string) *health      { return &health{test: []string{"CMD-SHELL", s}} }
func (h *health) slowly() *health { h.slow = true; return h }
func httpGet(tool, u string) *health {
	if tool == "wget" {
		return cmd("wget", "-q", "--spider", u)
	}
	return cmd("curl", "-fs", "-o", "/dev/null", u)
}

// extra is what manual review added on top of the mechanical mapping.
type extra struct {
	desc string
	// header replaces the v1 comment (nil = keep it as is).
	header []string
	// ephemeral services keep no data: said in the header.
	ephemeral bool
	health    *health
	// imageHealth: the image declares its own HEALTHCHECK, so compose needs none.
	imageHealth bool
}

const pgLayout = "Data lives in /var/lib/postgresql, the layout of Postgres 18+ images; with SDA_VERSION 17 or older the data lands in an anonymous volume, because those images use /var/lib/postgresql/data."

var extras = map[string]extra{
	"mssql": {desc: "Microsoft SQL Server, Developer edition",
		health: shell(`/opt/mssql-tools18/bin/sqlcmd -C -S localhost -U sa -P "$$MSSQL_SA_PASSWORD" -Q "SELECT 1" -b -o /dev/null`).slowly()},
	"postgres":    {desc: "Relational database", header: []string{pgLayout}, health: shell("pg_isready -U postgres")},
	"pgvector":    {desc: "PostgreSQL with the pgvector extension", header: []string{pgLayout}, health: shell("pg_isready -U postgres")},
	"timescaledb": {desc: "PostgreSQL with the TimescaleDB extension", header: []string{pgLayout}, health: shell("pg_isready -U postgres")},
	"mariadb":     {desc: "Relational database, MySQL fork", health: cmd("healthcheck.sh", "--connect", "--innodb_initialized")},
	"mysql":       {desc: "Relational database", health: shell(`mysqladmin ping -h 127.0.0.1 -uroot -p"$$MYSQL_ROOT_PASSWORD" --silent`)},
	"firebird":    {desc: "Relational database"},
	"cockroachdb": {desc: "Distributed SQL database (single node, insecure)", health: httpGet("curl", "http://127.0.0.1:8080/health?ready=1")},
	"crate":       {desc: "Distributed SQL database for time series and search"},
	"clickhouse":  {desc: "Column-oriented analytics database", health: httpGet("wget", "http://127.0.0.1:8123/ping")},
	"trino":       {desc: "Distributed SQL query engine", imageHealth: true},
	"influxdb": {desc: "Time-series database", health: cmd("influx", "ping"),
		header: []string{"Initial setup (user, org, bucket) only runs on the first start: changing the password later needs `sda up influxdb --recreate --volumes`."}},
	"mongodb": {desc: "Document database", health: cmd("mongosh", "--quiet", "--eval", "db.adminCommand('ping')").slowly()},
	"ravendb": {desc: "Document database", imageHealth: true},
	"couchbase": {desc: "Document database with SQL++ queries",
		header: []string{"The cluster has to be set up once in the web UI (sda connect couchbase --web) before cbq works; the Administrator password is chosen there."},
		health: httpGet("curl", "http://127.0.0.1:8091/ui/index.html").slowly()},
	"rethinkdb": {desc: "Realtime JSON document database", health: httpGet("curl", "http://127.0.0.1:8080/")},
	"surrealdb": {desc: "Multi-model database", ephemeral: true, health: cmd("/surreal", "is-ready", "--endpoint", "http://localhost:8000")},
	"dynamodb":  {desc: "Amazon DynamoDB local", ephemeral: true},
	"cassandra": {desc: "Wide-column database", health: cmd("cqlsh", "-e", "describe keyspaces").slowly()},
	"scylladb":  {desc: "Cassandra-compatible wide-column database", health: cmd("cqlsh", "-e", "describe keyspaces").slowly()},
	"aerospike": {desc: "Key-value and document database", health: cmd("asinfo", "-v", "status"),
		header: []string{"The config (/etc/aerospike/aerospike.conf) is rendered from env vars on every start, so only the data directory is kept."}},
	"neo4j":    {desc: "Graph database", health: httpGet("wget", "http://127.0.0.1:7474").slowly()},
	"arangodb": {desc: "Multi-model graph and document database", health: httpGet("wget", "http://127.0.0.1:8529/_admin/server/availability")},
	"redis": {desc: "In-memory key-value store", health: cmd("redis-cli", "ping"),
		header: []string{"In-memory only (no volume): data is gone when the container is removed."}},
	"redispersistent": {desc: "Redis with append-only persistence", health: cmd("redis-cli", "ping")},
	"valkey":          {desc: "In-memory key-value store, Redis fork", ephemeral: true, health: cmd("valkey-cli", "ping")},
	"memcached":       {desc: "In-memory cache", ephemeral: true},
	"etcd":            {desc: "Distributed key-value store", health: cmd("etcdctl", "endpoint", "health")},
	"redpanda": {desc: "Kafka-compatible streaming platform", health: cmd("rpk", "cluster", "info"),
		header: []string{"Two Kafka listeners: redpanda:9092 for containers on the sda network, localhost:19092 for the host."}},
	"rabbitmq": {desc: "Message broker with management UI", health: cmd("rabbitmq-diagnostics", "-q", "ping").slowly(),
		header: []string{"hostname keeps the RabbitMQ node name (rabbit@rabbitmq) stable, so the data volume is still found after the container is recreated."}},
	"nats":   {desc: "Messaging system with JetStream", ephemeral: true},
	"rustfs": {desc: "S3-compatible object storage", health: httpGet("curl", "http://127.0.0.1:9000/health")},
	"elasticsearch": {desc: "Search and analytics engine (security disabled)",
		health: httpGet("curl", "http://127.0.0.1:9200/_cluster/health?wait_for_status=yellow&timeout=1s").slowly()},
	"solr":        {desc: "Search platform", health: httpGet("curl", "http://127.0.0.1:8983/solr/admin/info/system").slowly()},
	"meilisearch": {desc: "Search engine", health: httpGet("curl", "http://127.0.0.1:7700/health")},
	"qdrant":      {desc: "Vector database"},
	"adminer": {desc: "Web UI for SQL databases", health: httpGet("wget", "http://127.0.0.1:8080/"),
		header: []string{"One web UI for every SQL database on the sda network: use the service name (postgres, mysql, ...) as the server."}},
	"mailpit":  {desc: "SMTP mail catcher with web UI", ephemeral: true, imageHealth: true},
	"keycloak": {desc: "Identity and access management (dev mode)"},
	"portainer": {desc: "Docker management web UI",
		header: []string{"Mounts the host Docker socket (/var/run/docker.sock), so it manages the local Docker daemon."}},
}

var categories = map[string]string{
	"SQL":                     "sql",
	"Analytics / time-series": "analytics",
	"Document / multi-model":  "document",
	"Wide-column":             "wide-column",
	"Graph":                   "graph",
	"Caches / key-value":      "cache",
	"Messaging":               "messaging",
	"Object storage":          "storage",
	"Search / vector":         "search",
	"Dev utilities":           "tools",
}

const defaultPassword = "Start123++"

func main() {
	in := flag.String("in", "cmd/defaultConfig.yaml", "v1 config")
	out := flag.String("out", "internal/catalog/services", "catalog services folder")
	parity := flag.String("parity", "", "write the parity checklist to this file (needs docker) instead of generating")
	smokeOnly := flag.String("smoke", "", "run up --wait for services with pulled images (\"all\" or a comma list)")
	flag.Parse()

	services, err := readV1(*in)
	if err != nil {
		log.Fatal(err)
	}
	if *smokeOnly != "" {
		only := *smokeOnly
		if only == "all" {
			only = ""
		}
		if err := smoke(services, only); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *parity != "" {
		if err := writeParity(services, *parity); err != nil {
			log.Fatal(err)
		}
		return
	}
	for _, s := range services {
		ex, ok := extras[s.Name]
		if !ok {
			log.Fatalf("%s: no review entry", s.Name)
		}
		dir := filepath.Join(*out, s.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(composeFile(s, ex)), 0o644); err != nil {
			log.Fatal(err)
		}
		meta := metaFile(s, ex)
		var check map[string]any
		if err := yaml.Unmarshal([]byte(meta), &check); err != nil {
			log.Fatalf("%s: sda.yaml does not parse: %v\n%s", s.Name, err, meta)
		}
		if err := os.WriteFile(filepath.Join(dir, "sda.yaml"), []byte(meta), 0o644); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Printf("wrote %d services\n", len(services))
}

func readV1(path string) ([]v1Service, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg v1Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	// Comments: yaml.v3 drops most of them on this file, so scan the lines.
	// A "  # ..." block right above "  - name: x" belongs to x; "# --- X ---"
	// lines set the section.
	section := ""
	sectionRe := regexp.MustCompile(`^\s*#\s*---\s*(.+?)\s*---\s*$`)
	nameRe := regexp.MustCompile(`^  - name: (\S+)`)
	comments := map[string]string{}
	sections := map[string]string{}
	var block []string
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		if m := sectionRe.FindStringSubmatch(line); m != nil {
			section, block = m[1], nil
			continue
		}
		if t := strings.TrimSpace(line); strings.HasPrefix(line, "  #") {
			block = append(block, strings.TrimSpace(strings.TrimPrefix(t, "#")))
			continue
		}
		if m := nameRe.FindStringSubmatch(line); m != nil {
			comments[m[1]] = strings.Join(block, " ")
			sections[m[1]] = section
		}
		block = nil
	}
	for i := range cfg.Services {
		s := &cfg.Services[i]
		s.comment = comments[s.Name]
		cat, ok := categories[sections[s.Name]]
		if !ok {
			return nil, fmt.Errorf("%s: unknown section %q", s.Name, sections[s.Name])
		}
		s.category = cat
	}
	return cfg.Services, nil
}

// renamed rewrites v1 container names (sda-<name>) to the v2 shared-network
// alias (<name>).
func renamed(s v1Service, v string) string {
	return strings.ReplaceAll(v, "sda-"+s.Name, s.Name)
}

func password(v string) string {
	return strings.ReplaceAll(v, "{{.PASSWORD}}", "${SDA_PASSWORD:-"+defaultPassword+"}")
}

// commandArgs splits v1 customAppCommands items that contain spaces.
func commandArgs(s v1Service) []string {
	var args []string
	for _, item := range s.Docker.Commands {
		for _, f := range strings.Fields(item) {
			f = strings.Trim(f, "'")
			args = append(args, renamed(s, password(f)))
		}
	}
	return args
}

func volumeName(s v1Service, source string) string {
	switch {
	case source == "{{.NAME}}" || source == "{{.NAME}}-data":
		return "data"
	case strings.HasPrefix(source, "{{.NAME}}-"):
		return strings.TrimPrefix(source, "{{.NAME}}-")
	}
	log.Fatalf("%s: unexpected named volume %q", s.Name, source)
	return ""
}

var plainRe = regexp.MustCompile(`^[A-Za-z0-9_./@${}+:,=-]+$`)
var ambiguous = regexp.MustCompile(`^(?i:y|n|yes|no|true|false|on|off|null|~|[0-9][0-9_.:eE+-]*)$`)

// scalar writes a compose value plain when that is unambiguous, else quoted.
func scalar(v string) string {
	if v != "" && plainRe.MatchString(v) && !ambiguous.MatchString(v) && !strings.HasPrefix(v, "-") {
		return v
	}
	return strconv.Quote(v)
}

func flow(items []string) string {
	q := make([]string, len(items))
	for i, it := range items {
		q[i] = strconv.Quote(it)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

func wrap(text string, width int) []string {
	var lines []string
	cur := ""
	for _, w := range strings.Fields(text) {
		if cur != "" && len(cur)+1+len(w) > width {
			lines = append(lines, cur)
			cur = w
			continue
		}
		if cur != "" {
			cur += " "
		}
		cur += w
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func composeFile(s v1Service, ex extra) string {
	var b strings.Builder
	head := []string{s.OutputName + ": " + ex.desc + "."}
	notes := ex.header
	if notes == nil && s.comment != "" {
		notes = []string{s.comment}
	}
	if ex.ephemeral {
		notes = append(notes, "In-memory only (no volume): data is gone when the container is removed.")
	}
	if ex.imageHealth {
		notes = append(notes, "No healthcheck here: the image declares its own.")
	}
	for _, n := range notes {
		head = append(head, wrap(n, 94)...)
	}
	for _, l := range head {
		b.WriteString("# " + l + "\n")
	}
	d := s.Docker
	fmt.Fprintf(&b, "services:\n  %s:\n", s.Name)
	fmt.Fprintf(&b, "    image: %s:${SDA_VERSION:-%s}\n", d.ImageName, s.DefaultVersion)
	if args := commandArgs(s); len(args) > 0 {
		fmt.Fprintf(&b, "    command: %s\n", flow(args))
	}
	var ulimit string
	for _, a := range d.AdditionalDA {
		f := strings.Fields(a)
		switch {
		case len(f) == 2 && f[0] == "--hostname":
			fmt.Fprintf(&b, "    hostname: %s\n", renamed(s, f[1]))
		case len(f) == 2 && f[0] == "--ulimit" && strings.HasPrefix(f[1], "nofile="):
			soft, hard, _ := strings.Cut(strings.TrimPrefix(f[1], "nofile="), ":")
			ulimit = fmt.Sprintf("    ulimits:\n      nofile:\n        soft: %s\n        hard: %s\n", soft, hard)
		default:
			log.Fatalf("%s: unmapped docker argument %q", s.Name, a)
		}
	}
	if len(d.EnvVars) > 0 {
		b.WriteString("    environment:\n")
		for _, e := range d.EnvVars {
			k, v, _ := strings.Cut(e, "=")
			v = strings.ReplaceAll(password(v), "{{.NAME}}", s.Name)
			fmt.Fprintf(&b, "      %s: %s\n", k, scalar(v))
		}
	}
	if len(d.PortMappings) > 0 {
		b.WriteString("    ports:\n")
		for _, p := range d.PortMappings {
			ip := ""
			if p.HostIP != "" {
				ip = p.HostIP + ":"
			}
			fmt.Fprintf(&b, "      - \"%s${SDA_PORT_%d:-%d}:%d\"\n", ip, p.Container, p.Host, p.Container)
		}
	}
	var named []string
	if len(d.Volumes) > 0 {
		b.WriteString("    volumes:\n")
		for _, v := range d.Volumes {
			src := v.Source
			if v.IsNamed {
				src = volumeName(s, v.Source)
				named = append(named, src)
			}
			opt := ""
			if v.Options != "" {
				opt = ":" + v.Options
			}
			fmt.Fprintf(&b, "      - %s:%s%s\n", src, v.Target, opt)
		}
	}
	b.WriteString(ulimit)
	if h := ex.health; h != nil {
		interval, timeout, retries := "2s", "5s", 30
		if h.slow {
			interval, timeout, retries = "5s", "10s", 60
		}
		fmt.Fprintf(&b, "    healthcheck:\n      test: %s\n      interval: %s\n      timeout: %s\n      retries: %d\n",
			flow(h.test), interval, timeout, retries)
	}
	if len(named) > 0 {
		b.WriteString("\nvolumes:\n")
		for _, n := range named {
			fmt.Fprintf(&b, "  %s:\n", n)
		}
	}
	return b.String()
}

// webTemplate rewrites http://localhost:<host>/path to
// http://{{.HOST}}:{{port <container>}}/path.
func webTemplate(s v1Service) string {
	u, err := url.Parse(s.WebConnectURL)
	if err != nil {
		log.Fatalf("%s: %v", s.Name, err)
	}
	host, _ := strconv.Atoi(u.Port())
	for _, p := range s.Docker.PortMappings {
		if p.Host == host {
			path := ""
			if u.Path != "" {
				path = u.RequestURI()
			}
			return fmt.Sprintf("%s://{{.HOST}}:{{port %d}}%s", u.Scheme, p.Container, path)
		}
	}
	log.Fatalf("%s: web URL port %d is not published", s.Name, host)
	return ""
}

func endpointTemplate(s v1Service) string {
	t := s.ConnectionString
	if strings.Contains(t, "{{.PORT}}") {
		t = strings.ReplaceAll(t, "{{.PORT}}", fmt.Sprintf("{{port %d}}", s.Docker.PortMappings[0].Container))
	}
	if strings.Contains(t, "{{.NAME}}") {
		log.Fatalf("%s: {{.NAME}} in connectionString needs review", s.Name)
	}
	return t
}

func yamlString(v string, forceQuote bool) string {
	if !forceQuote && !strings.ContainsAny(v[:1], `{}[]'"*&!|>%@#,`+"`") && !strings.Contains(v, ": ") && !strings.Contains(v, " #") {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

func metaFile(s v1Service, ex extra) string {
	var b strings.Builder
	fmt.Fprintf(&b, "name: %s\ndescription: %s\ncategory: %s\n", yamlString(s.OutputName, false), yamlString(ex.desc, false), s.category)
	cli := s.HasCliConnect && s.CliConnectCommand != ""
	web := s.HasWebConnect && s.WebConnectURL != ""
	if cli || web {
		b.WriteString("connect:\n")
		prefix := "  - "
		if cli {
			fmt.Fprintf(&b, "%scli: %s\n", prefix, yamlString(s.CliConnectCommand, false))
			prefix = "    "
		}
		if web {
			fmt.Fprintf(&b, "%sweb: %s\n", prefix, yamlString(webTemplate(s), true))
		}
	}
	if s.ConnectionString != "" {
		fmt.Fprintf(&b, "endpoints:\n  - url: %s\n", yamlString(endpointTemplate(s), true))
	}
	return b.String()
}
