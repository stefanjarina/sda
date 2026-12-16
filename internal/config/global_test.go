package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stefanjarina/sda/internal/catalog"
)

func TestParseGlobalDefaults(t *testing.T) {
	for _, doc := range []string{"", "# only a comment\n", "prefix: sda\n"} {
		g, unknown, err := ParseGlobal([]byte(doc))
		if err != nil {
			t.Fatalf("%q: %v", doc, err)
		}
		if g != DefaultGlobal() {
			t.Errorf("%q: got %+v, want defaults", doc, g)
		}
		if len(unknown) != 0 {
			t.Errorf("%q: unknown = %v", doc, unknown)
		}
	}
}

func TestDefaultPortConflictIsIncrement(t *testing.T) {
	if got := DefaultGlobal().PortConflict; got != PortConflictIncrement {
		t.Errorf("default portConflict = %q, want increment", got)
	}
}

func TestParseGlobalValuesAndUnknownKeys(t *testing.T) {
	doc := `
prefix: dev
defaultNetwork: devnet
defaultPassword: secret
portConflict: fail
portConflit: random
services:
  - name: postgres
`
	g, unknown, err := ParseGlobal([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := Global{Prefix: "dev", Network: "devnet", Password: "secret", PortConflict: PortConflictFail}
	if g != want {
		t.Errorf("got %+v, want %+v", g, want)
	}
	if !slices.Equal(unknown, []string{"portConflit", "services"}) {
		t.Errorf("unknown = %v", unknown)
	}

	g2, unknown2, err := ParseGlobal([]byte("portConflict: random\n"))
	if err != nil || len(unknown2) != 0 || g2.PortConflict != PortConflictRandom {
		t.Errorf("portConflict: random -> %+v unknown=%v err=%v", g2, unknown2, err)
	}
}

// Keys match exactly: a wrong-case key is unknown, not a silent alias.
func TestParseGlobalKeysAreCaseSensitive(t *testing.T) {
	g, unknown, err := ParseGlobal([]byte("portconflict: random\nPrefix: dev\n"))
	if err != nil {
		t.Fatal(err)
	}
	if g != DefaultGlobal() {
		t.Errorf("wrong-case keys were applied: %+v", g)
	}
	if !slices.Equal(unknown, []string{"Prefix", "portconflict"}) {
		t.Errorf("unknown = %v", unknown)
	}
}

func TestParseMetaKeysAreCaseSensitive(t *testing.T) {
	m, unknown, err := ParseMeta([]byte("Name: X\nconnect:\n  - CLI: sh\n"), "svc")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name == "X" || (len(m.Connect) > 0 && m.Connect[0].CLI != "") {
		t.Errorf("wrong-case keys were applied: %+v", m)
	}
	if !slices.Equal(unknown, []string{"Name", "connect[0].CLI"}) {
		t.Errorf("unknown = %v", unknown)
	}
}

func TestParseGlobalInvalidYAML(t *testing.T) {
	if _, _, err := ParseGlobal([]byte("prefix: [unclosed")); err == nil {
		t.Error("expected an error")
	}
}

func TestEmbeddedDefaultGlobalMatchesDefaults(t *testing.T) {
	g, unknown, err := ParseGlobal(catalog.DefaultGlobal())
	if err != nil {
		t.Fatal(err)
	}
	if g != DefaultGlobal() || len(unknown) != 0 {
		t.Errorf("embedded default-sda.yaml = %+v (unknown %v), want %+v", g, unknown, DefaultGlobal())
	}
	if err := g.Validate(); err != nil {
		t.Error(err)
	}
}

func TestGlobalValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Global)
		want   string
	}{
		{"defaults", func(*Global) {}, ""},
		{"prefix with dash inside", func(g *Global) { g.Prefix = "sda-dev" }, ""},
		{"empty prefix", func(g *Global) { g.Prefix = "" }, "prefix"},
		{"prefix ending with dash", func(g *Global) { g.Prefix = "sda-" }, "prefix"},
		{"upper-case prefix", func(g *Global) { g.Prefix = "SDA" }, "prefix"},
		{"bad network", func(g *Global) { g.Network = "-net" }, "defaultNetwork"},
		{"bad strategy", func(g *Global) { g.PortConflict = "retry" }, "portConflict"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := DefaultGlobal()
			tt.mutate(&g)
			err := g.Validate()
			if tt.want == "" {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one mentioning %q", err, tt.want)
			}
		})
	}
}

func TestLoadGlobal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, GlobalFileName)
	if err := os.WriteFile(path, []byte("prefix: x\n"), 0600); err != nil {
		t.Fatal(err)
	}
	g, _, err := LoadGlobal(path)
	if err != nil {
		t.Fatal(err)
	}
	if g.Prefix != "x" || g.Dir != dir {
		t.Errorf("got prefix %q dir %q, want x and %q", g.Prefix, g.Dir, dir)
	}

	if _, _, err := LoadGlobal(filepath.Join(dir, "missing.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: err = %v", err)
	}
}

func TestValidateServiceName(t *testing.T) {
	tests := []struct {
		name     string
		ok       bool
		reserved bool
	}{
		{"postgres", true, false},
		{"redis_7", true, false},
		{"0x-db", true, false},
		{strings.Repeat("a", MaxServiceNameLength), true, false},
		{strings.Repeat("a", MaxServiceNameLength+1), false, false},
		{"", false, false},
		{"Postgres", false, false},
		{"-db", false, false},
		{"_db", false, false},
		{"my.db", false, false},
		{"my db", false, false},
		{"ls", false, true},
		{"rm", false, true},
	}
	for _, tt := range tests {
		err := ValidateServiceName(tt.name)
		if (err == nil) != tt.ok {
			t.Errorf("ValidateServiceName(%q) = %v, want ok=%v", tt.name, err, tt.ok)
		}
		if errors.Is(err, ErrReservedName) != tt.reserved {
			t.Errorf("ValidateServiceName(%q) reserved = %v, want %v", tt.name, errors.Is(err, ErrReservedName), tt.reserved)
		}
	}
}

func TestGlobalValidateAggregatesErrors(t *testing.T) {
	g := Global{Prefix: "BAD-", Network: "-bad", PortConflict: "nope"}
	err := g.Validate()
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"prefix", "defaultNetwork", "portConflict"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestValidateNetworkName(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"simple-docker-apps", true},
		{"ab", true},
		{"My_Net.1", true},
		{"0a", true},
		{"a-", true},
		{"", false},
		{"a", false},
		{"-net", false},
		{"_net", false},
		{".net", false},
		{"net work", false},
		{"net/1", false},
	}
	for _, tt := range tests {
		err := ValidateNetworkName(tt.name)
		if (err == nil) != tt.ok {
			t.Errorf("ValidateNetworkName(%q) = %v, want ok=%v", tt.name, err, tt.ok)
		}
	}
}
