package config

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestParseEnvValues(t *testing.T) {
	doc := `# comment
  # indented comment

PLAIN=value
SPACED = spaced value
INLINE=abc # a comment
HASH=abc#def
export EXPORTED=1
EMPTY=
SINGLE_LIT='a $b \n # c' # trailing
DOUBLE="line1\nline2\t\"q\" \$x \\ \q"
MULTI="first
second"
DUP=1
DUP=2
`
	f, err := ParseEnv([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"PLAIN":      "value",
		"SPACED":     "spaced value",
		"INLINE":     "abc",
		"HASH":       "abc#def",
		"EXPORTED":   "1",
		"EMPTY":      "",
		"SINGLE_LIT": `a $b \n # c`,
		"DOUBLE":     "line1\nline2\t\"q\" $x \\ \\q",
		"MULTI":      "first\nsecond",
		"DUP":        "2",
	}
	got := f.Values()
	if !maps.Equal(got, want) {
		for k := range want {
			if got[k] != want[k] {
				t.Errorf("%s = %q, want %q", k, got[k], want[k])
			}
		}
		t.Errorf("Values() = %v", got)
	}
	if v, ok := f.Get("DUP"); !ok || v != "2" {
		t.Errorf("Get(DUP) = %q %v, last value must win", v, ok)
	}
	if _, ok := f.Get("MISSING"); ok {
		t.Error("Get(MISSING) ok")
	}
	keys := f.Keys()
	if keys[0] != "PLAIN" || keys[len(keys)-1] != "DUP" || len(keys) != 10 {
		t.Errorf("Keys() = %v", keys)
	}
}

func TestParseEnvErrors(t *testing.T) {
	for _, doc := range []string{
		"NOEQUALS\n",
		"1BAD=x\n",
		"A=\"unterminated\n",
		"A=\"trailing\\",
		"A=\"escaped\\\"",
		"A='unterminated\nB=1\n",
		"A='x' trailing\n",
	} {
		if _, err := ParseEnv([]byte(doc)); err == nil {
			t.Errorf("ParseEnv(%q) succeeded", doc)
		}
	}
}

func TestEnvRoundTripPreservesEverything(t *testing.T) {
	docs := []string{
		"# Header\n\nA=1\n  # indented\nexport B = 'two' # keep\nC=\"x\ny\"\nUNKNOWN_KEY=whatever\n",
		"A=1\r\n# crlf comment\r\nB=2\r\n",
		"A=\"first\r\nsecond\"\r\nB=2\r\n",
		"",
	}
	for _, doc := range docs {
		f, err := ParseEnv([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		if got := string(f.Bytes()); got != doc {
			t.Errorf("round trip changed the file:\n got %q\nwant %q", got, doc)
		}
	}
}

func TestEnvSetUpdatesInPlace(t *testing.T) {
	doc := "# my notes\nSDA_PORT_5432=5432 # moved for the other project\nOTHER=keep\r\n"
	f, err := ParseEnv([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	must(t, f.Set("SDA_PORT_5432", "5433"))
	must(t, f.Set("SDA_PASSWORD", "p@ss word"))
	want := "# my notes\r\nSDA_PORT_5432=5433 # moved for the other project\r\nOTHER=keep\r\nSDA_PASSWORD='p@ss word'\r\n"
	if got := string(f.Bytes()); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// An inline comment right after "=" leaves the value empty; a "#" with no
// blank before it is part of the value.
func TestParseEnvEmptyValueWithComment(t *testing.T) {
	f, err := ParseEnv([]byte("A= # note\nB=\t# note\nC=#x\nD=  v # note\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "", "B": "", "C": "#x", "D": "v"}
	if got := f.Values(); !maps.Equal(got, want) {
		t.Errorf("Values() = %q, want %q", got, want)
	}
	must(t, f.Set("A", "1"))
	must(t, f.Set("D", "w"))
	if got := string(f.Bytes()); got != "A=1 # note\nB=\t# note\nC=#x\nD=  w # note\n" {
		t.Errorf("got %q", got)
	}
}

// Setting a commented key to "" (or any value) keeps the comment a comment.
func TestEnvSetKeepsInlineCommentReadable(t *testing.T) {
	for _, doc := range []string{"SDA_PASSWORD=secret # note\n", "SDA_PASSWORD='secret'#note\n"} {
		for _, value := range []string{"", "x"} {
			f, err := ParseEnv([]byte(doc))
			if err != nil {
				t.Fatal(err)
			}
			must(t, f.Set("SDA_PASSWORD", value))
			back, err := ParseEnv(f.Bytes())
			if err != nil {
				t.Fatalf("%q: %v", f.Bytes(), err)
			}
			if v, _ := back.Get("SDA_PASSWORD"); v != value {
				t.Errorf("%q after Set(%q) = %q, reads back as %q", doc, value, f.Bytes(), v)
			}
			if !strings.Contains(string(f.Bytes()), "note") {
				t.Errorf("comment lost: %q", f.Bytes())
			}
		}
	}
}

func TestEnvSetDuplicateUpdatesEffectiveLine(t *testing.T) {
	f, err := ParseEnv([]byte("A=1\nA=2\n"))
	if err != nil {
		t.Fatal(err)
	}
	must(t, f.Set("A", "3"))
	if got := string(f.Bytes()); got != "A=1\nA=3\n" {
		t.Errorf("got %q", got)
	}
}

func TestEnvSetMultiLineAndExport(t *testing.T) {
	f, err := ParseEnv([]byte("M=\"a\nb\"\nexport E=1\n"))
	if err != nil {
		t.Fatal(err)
	}
	must(t, f.Set("M", "c"))
	must(t, f.Set("E", "2"))
	if got := string(f.Bytes()); got != "M=c\nexport E=2\n" {
		t.Errorf("got %q", got)
	}
}

func TestEnvSetRejectsBadKey(t *testing.T) {
	f := &EnvFile{}
	if err := f.Set("BAD KEY", "x"); err == nil {
		t.Error("Set accepted an invalid key")
	}
}

func TestEnvUnset(t *testing.T) {
	f, err := ParseEnv([]byte("# c\nA=1\nB=2\nA=3\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !f.Unset("A") || f.Unset("A") {
		t.Error("Unset reported wrong result")
	}
	if got := string(f.Bytes()); got != "# c\nB=2\n" {
		t.Errorf("got %q", got)
	}
}

func TestFormatEnvValueRoundTrips(t *testing.T) {
	values := []string{
		"", "5433", "Start123++", "postgres:16-alpine", "a=b", "has space", "has#hash", "it's",
		"$HOME", "a'b $c", "line1\nline2", `back\slash`, `"quoted"`, "tab\there", "cr\rlf",
	}
	for _, v := range values {
		f := &EnvFile{}
		must(t, f.Set("K", v))
		parsed, err := ParseEnv(f.Bytes())
		if err != nil {
			t.Errorf("%q: written as %q, which does not parse: %v", v, f.Bytes(), err)
			continue
		}
		if got, _ := parsed.Get("K"); got != v {
			t.Errorf("%q: written as %q, read back as %q", v, f.Bytes(), got)
		}
	}
	if got := FormatEnvValue("$x"); !strings.HasPrefix(got, "'") {
		t.Errorf("FormatEnvValue($x) = %s, want quoted", got)
	}
	if got, want := FormatEnvValue("a'b $c"), `"a'b \$c"`; got != want {
		t.Errorf("FormatEnvValue(a'b $c) = %s, want %s", got, want)
	}
}

func TestUpdateEnvFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "services", "postgres", OverrideEnvName)

	must(t, UpdateEnvFile(path, map[string]string{"SDA_PORT_5432": "5433", "SDA_PASSWORD": "x"}))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0600 {
			t.Errorf("mode = %o, want 0600", got)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := EnvFileHeader + "\nSDA_PASSWORD=x\nSDA_PORT_5432=5433\n"
	if string(data) != want {
		t.Errorf("new file:\n got %q\nwant %q", data, want)
	}

	// The user adds a comment and a key of their own; sda updates one key.
	must(t, os.WriteFile(path, append(data, []byte("# mine\nMY_KEY=1\n")...), 0600))
	must(t, UpdateEnvFile(path, map[string]string{"SDA_PORT_5432": "5434"}))
	data, _ = os.ReadFile(path)
	want = EnvFileHeader + "\nSDA_PASSWORD=x\nSDA_PORT_5432=5434\n# mine\nMY_KEY=1\n"
	if string(data) != want {
		t.Errorf("updated file:\n got %q\nwant %q", data, want)
	}

	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestUpdateEnvFileDoesNotOverwriteOnError(t *testing.T) {
	dir := t.TempDir()

	// Invalid key fails before writing, leaving existing content intact.
	validPath := filepath.Join(dir, "valid.env")
	origValid := "A=1\n"
	must(t, os.WriteFile(validPath, []byte(origValid), 0600))
	if err := UpdateEnvFile(validPath, map[string]string{"A": "2", "BAD KEY": "x"}); err == nil {
		t.Fatal("UpdateEnvFile succeeded with an invalid key")
	}
	if got, err := os.ReadFile(validPath); err != nil || string(got) != origValid {
		t.Errorf("valid.env after invalid-key error = %q, %v; want %q", got, err, origValid)
	}

	// Parse error on existing file leaves it untouched.
	badPath := filepath.Join(dir, "bad.env")
	origBad := "NOT_A_VALID_LINE\n"
	must(t, os.WriteFile(badPath, []byte(origBad), 0600))
	if err := UpdateEnvFile(badPath, map[string]string{"A": "1"}); err == nil {
		t.Fatal("UpdateEnvFile succeeded on unparseable file")
	}
	if got, err := os.ReadFile(badPath); err != nil || string(got) != origBad {
		t.Errorf("bad.env after parse error = %q, %v; want %q", got, err, origBad)
	}
}

func TestReadEnvFile(t *testing.T) {
	dir := t.TempDir()
	f, err := ReadEnvFile(filepath.Join(dir, "missing.env"))
	if err != nil || len(f.Keys()) != 0 {
		t.Errorf("missing file: %v %v", f.Keys(), err)
	}
	bad := filepath.Join(dir, "bad.env")
	must(t, os.WriteFile(bad, []byte("oops\n"), 0600))
	if _, err := ReadEnvFile(bad); err == nil || !strings.Contains(err.Error(), "bad.env") {
		t.Errorf("bad file error = %v, want one naming the file", err)
	}
	good := filepath.Join(dir, "good.env")
	must(t, os.WriteFile(good, []byte("A=1\nB=2\n"), 0600))
	f, err = ReadEnvFile(good)
	if err != nil || !slices.Equal(f.Keys(), []string{"A", "B"}) {
		t.Errorf("good file: %v %v", f.Keys(), err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
