package config

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/stefanjarina/sda/internal/catalog"
)

func TestParseMetaStaticDefaults(t *testing.T) {
	m, unknown, err := ParseMeta([]byte(""), "myapp")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "myapp" || len(unknown) != 0 {
		t.Errorf("got %+v unknown %v", m, unknown)
	}
	if !equalMeta(m, DefaultMeta("myapp")) {
		t.Errorf("empty sda.yaml %+v differs from DefaultMeta", m)
	}

	m, _, err = ParseMeta([]byte(`
name: PostgreSQL
endpoints:
  - url: a
  - name: admin
    url: b
`), "postgres")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "PostgreSQL" {
		t.Errorf("Name = %q", m.Name)
	}
	if m.Endpoints[0].Name != DefaultEndpointName || m.Endpoints[1].Name != "admin" {
		t.Errorf("endpoint names = %q, %q", m.Endpoints[0].Name, m.Endpoints[1].Name)
	}
}

func TestParseMetaFullAndUnknownKeys(t *testing.T) {
	doc := `
name: Supabase
description: Postgres, Auth, Storage, Realtime and Studio
category: platform
primary: kong
entry: [kong, studio, db]
colour: blue
connect:
  - member: db
    cli: psql -U postgres
  - member: studio
    web: 'http://{{.HOST}}:{{port "studio" 3000}}'
    clii: typo
endpoints:
  - name: api
    url: 'http://{{.HOST}}:{{port 8000}}'
  - name: db
    member: db
    url: 'postgresql://postgres:{{env "POSTGRES_PASSWORD"}}@{{.HOST}}:{{port 5432}}/postgres'
`
	m, unknown, err := ParseMeta([]byte(doc), "supabase")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(unknown, []string{"colour", "connect[1].clii"}) {
		t.Errorf("unknown = %v", unknown)
	}
	if m.Primary != "kong" || !slices.Equal(m.Entry, []string{"kong", "studio", "db"}) {
		t.Errorf("primary/entry = %q %v", m.Primary, m.Entry)
	}
	if len(m.Connect) != 2 || m.Connect[1].Web == "" || len(m.Endpoints) != 2 {
		t.Errorf("connect/endpoints not decoded: %+v", m)
	}
	if err := m.Validate(); err != nil {
		t.Error(err)
	}
	if err := m.Resolve([]string{"kong", "studio", "db", "auth", "rest"}); err != nil {
		t.Fatal(err)
	}
	if m.Endpoints[0].Member != "kong" || m.Endpoints[1].Member != "db" {
		t.Errorf("endpoint members = %q, %q", m.Endpoints[0].Member, m.Endpoints[1].Member)
	}
	if !m.IsEntry("studio") || m.IsEntry("auth") {
		t.Error("IsEntry wrong")
	}
	if c := m.ConnectFor("db"); c == nil || c.CLI != "psql -U postgres" {
		t.Errorf("ConnectFor(db) = %+v", c)
	}
	if m.ConnectFor("kong") != nil {
		t.Error("ConnectFor(kong) should be nil")
	}
	if e := m.Endpoint(""); e == nil || e.Name != "api" {
		t.Errorf("primary endpoint = %+v", e)
	}
	if e := m.Endpoint("db"); e == nil || e.Member != "db" {
		t.Errorf("Endpoint(db) = %+v", e)
	}
	if m.Endpoint("nope") != nil {
		t.Error("Endpoint(nope) should be nil")
	}
}

func TestParseMetaTypeError(t *testing.T) {
	if _, _, err := ParseMeta([]byte("entry: {a: 1}\n"), "x"); err == nil {
		t.Error("expected a decode error")
	}
	if _, _, err := ParseMeta([]byte("name: [\n"), "x"); err == nil {
		t.Error("expected a YAML error")
	}
}

func TestMetaValidate(t *testing.T) {
	tests := []struct {
		name string
		meta Meta
		want []string
	}{
		{"empty", Meta{}, nil},
		{"multi-line description", Meta{Description: "a\nb"}, []string{"one line"}},
		{"bad category", Meta{Category: "SQL DBs"}, []string{"category"}},
		{"port conflict override", Meta{PortConflict: PortConflictFail}, nil},
		{"bad port conflict", Meta{PortConflict: "retry"}, []string{"portConflict 'retry' is invalid"}},
		{"connect without cli or web", Meta{Connect: []Connect{{Member: "x"}}}, []string{"connect[0]"}},
		{"endpoint without url", Meta{Endpoints: []Endpoint{{Name: "a"}}}, []string{"url is required"}},
		{"duplicate endpoint", Meta{Endpoints: []Endpoint{{Name: "a", URL: "u"}, {Name: "a", URL: "v"}}}, []string{"more than once"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrContains(t, tt.meta.Validate(), tt.want)
		})
	}
}

func TestMetaResolve(t *testing.T) {
	t.Run("single member defaults", func(t *testing.T) {
		m := Meta{Connect: []Connect{{CLI: "psql"}}, Endpoints: []Endpoint{{Name: "default", URL: "u"}}}
		if err := m.Resolve([]string{"postgres"}); err != nil {
			t.Fatal(err)
		}
		if m.Primary != "postgres" || !slices.Equal(m.Entry, []string{"postgres"}) ||
			m.Connect[0].Member != "postgres" || m.Endpoints[0].Member != "postgres" {
			t.Errorf("defaults not applied: %+v", m)
		}
	})
	t.Run("primary added to entry", func(t *testing.T) {
		m := Meta{Primary: "kong", Entry: []string{"studio"}}
		if err := m.Resolve([]string{"kong", "studio", "db"}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(m.Entry, []string{"kong", "studio"}) {
			t.Errorf("Entry = %v", m.Entry)
		}
	})
	t.Run("primary already in entry not duplicated", func(t *testing.T) {
		m := Meta{Primary: "kong", Entry: []string{"studio", "kong"}}
		if err := m.Resolve([]string{"kong", "studio", "db"}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(m.Entry, []string{"studio", "kong"}) {
			t.Errorf("Entry = %v, want [studio kong]", m.Entry)
		}
	})

	tests := []struct {
		name    string
		meta    Meta
		members []string
		want    []string
	}{
		{"no members", Meta{}, nil, []string{"defines no services"}},
		{"empty members slice", Meta{}, []string{}, []string{"defines no services"}},
		{"primary set with empty members", Meta{Primary: "a"}, []string{}, []string{"primary: 'a'"}},
		{"multi member without primary", Meta{}, []string{"a", "b"}, []string{"set primary"}},
		{"unknown primary", Meta{Primary: "x"}, []string{"a"}, []string{"primary: 'x'"}},
		{"unknown entry", Meta{Entry: []string{"x"}}, []string{"a"}, []string{"entry[0]: 'x'"}},
		{"unknown connect member", Meta{Connect: []Connect{{Member: "x", CLI: "c"}}}, []string{"a"}, []string{"connect[0].member"}},
		{"unknown endpoint member", Meta{Endpoints: []Endpoint{{Member: "x", URL: "u"}}}, []string{"a"}, []string{"endpoints[0].member"}},
		{"two connect items for one member", Meta{Connect: []Connect{{CLI: "a"}, {Member: "a", Web: "w"}}}, []string{"a"}, []string{"more than one connect"}},
		{"collects every error", Meta{Primary: "x", Entry: []string{"y"}}, []string{"a"}, []string{"primary", "entry[0]: 'y'"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrContains(t, tt.meta.Resolve(tt.members), tt.want)
		})
	}

	// An unknown primary is reported once: not again as an entry item or as
	// the defaulted member of connect / endpoints items.
	t.Run("unknown primary reported once", func(t *testing.T) {
		m := Meta{Primary: "x", Entry: []string{"a"}, Connect: []Connect{{CLI: "c"}}, Endpoints: []Endpoint{{Name: "e", URL: "u"}}}
		err := m.Resolve([]string{"a"})
		if err == nil || strings.Count(err.Error(), "'x'") != 1 || strings.Contains(err.Error(), "entry[") {
			t.Errorf("err = %v", err)
		}
		if !slices.Equal(m.Entry, []string{"a"}) {
			t.Errorf("Entry = %v, an unknown primary must not be added", m.Entry)
		}
	})
}

// The embedded fixtures must stay valid: later phases build on them.
func TestEmbeddedCatalogMeta(t *testing.T) {
	c := catalog.Embedded()
	names, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err := ValidateServiceName(name); err != nil {
			t.Error(err)
		}
		data, err := c.ReadFile(name, MetaFileName)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		m, unknown, err := ParseMeta(data, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(unknown) != 0 {
			t.Errorf("%s: unknown keys %v", name, unknown)
		}
		// The display name may equal the folder name (etcd); that the key is
		// set is checked by the catalog convention tests.
		if m.Description == "" || m.Category == "" {
			t.Errorf("%s: description and category must be set: %+v", name, m)
		}
		if err := m.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		composeData, err := c.ReadFile(name, "compose.yaml")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var doc struct {
			Services map[string]yaml.Node `yaml:"services"`
		}
		if err := yaml.Unmarshal(composeData, &doc); err != nil {
			t.Fatalf("%s/compose.yaml: %v", name, err)
		}
		if err := m.Resolve(slices.Sorted(maps.Keys(doc.Services))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func assertErrContains(t *testing.T, err error, want []string) {
	t.Helper()
	if len(want) == 0 {
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("no error, want one containing %q", want)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not contain %q", err, w)
		}
	}
}

func equalMeta(a, b Meta) bool {
	return a.Name == b.Name && a.Description == b.Description && a.Category == b.Category &&
		a.Primary == b.Primary && a.PortConflict == b.PortConflict &&
		slices.Equal(a.Entry, b.Entry) &&
		slices.Equal(a.Connect, b.Connect) && slices.Equal(a.Endpoints, b.Endpoints)
}

func TestMetaEndpointEmptyList(t *testing.T) {
	var m Meta
	if got := m.Endpoint(""); got != nil {
		t.Errorf("Endpoint(\"\") on empty list = %+v, want nil", got)
	}
	if got := m.Endpoint("default"); got != nil {
		t.Errorf("Endpoint(\"default\") on empty list = %+v, want nil", got)
	}
}

func TestMetaPortConflictOr(t *testing.T) {
	if got := (Meta{}).PortConflictOr(PortConflictIncrement); got != PortConflictIncrement {
		t.Errorf("unset = %q, want the global strategy", got)
	}
	m, unknown, err := ParseMeta([]byte("portConflict: fail\n"), "pg")
	if err != nil || len(unknown) != 0 {
		t.Fatalf("err = %v, unknown = %v", err, unknown)
	}
	if got := m.PortConflictOr(PortConflictIncrement); got != PortConflictFail {
		t.Errorf("override = %q, want fail", got)
	}
}
