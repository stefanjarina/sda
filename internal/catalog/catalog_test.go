package catalog

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestEmbeddedServices(t *testing.T) {
	c := Embedded()
	names, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"postgres", "redis"} {
		if !slices.Contains(names, want) {
			t.Errorf("embedded catalog lacks %q (have %v)", want, names)
		}
		files, err := c.Files(want)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(files, "compose.yaml") || !slices.Contains(files, "sda.yaml") {
			t.Errorf("%s: files = %v, want compose.yaml and sda.yaml", want, files)
		}
	}
}

func TestDefaultGlobal(t *testing.T) {
	data := string(DefaultGlobal())
	for _, key := range []string{"prefix:", "defaultNetwork:", "defaultPassword:", "portConflict:"} {
		if !strings.Contains(data, key) {
			t.Errorf("default sda.yaml lacks %s", key)
		}
	}
}

func testCatalog() *Catalog {
	return New(fstest.MapFS{
		"svc/compose.yaml":           {Data: []byte("services: {}\n")},
		"svc/.env":                   {Data: []byte("A=1\n")},
		"svc/volumes/api/kong.yml":   {Data: []byte("x\n")},
		"other/compose.yaml":         {Data: []byte("services: {}\n")},
		"stray-file-at-the-root.txt": {Data: []byte("ignored")},
	})
}

func TestListFilesHash(t *testing.T) {
	c := testCatalog()

	names, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names, []string{"other", "svc"}) {
		t.Errorf("List() = %v", names)
	}

	files, err := c.Files("svc")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".env", "compose.yaml", "volumes/api/kong.yml"}; !slices.Equal(files, want) {
		t.Errorf("Files() = %v, want %v", files, want)
	}

	hashes, err := c.Hash("svc")
	if err != nil {
		t.Fatal(err)
	}
	if hashes["compose.yaml"] != HashBytes([]byte("services: {}\n")) {
		t.Errorf("Hash()[compose.yaml] = %s", hashes["compose.yaml"])
	}

	if _, err := c.Files("missing"); err == nil {
		t.Error("Files(missing) succeeded")
	}
	for _, bad := range []string{"", ".", "../x", "stray-file-at-the-root.txt"} {
		if c.Has(bad) {
			t.Errorf("Has(%q) = true", bad)
		}
	}
}

func TestHashBytesNormalizesLineEndings(t *testing.T) {
	lf := HashBytes([]byte("a\nb\n"))
	if crlf := HashBytes([]byte("a\r\nb\r\n")); crlf != lf {
		t.Errorf("CRLF hash %s != LF hash %s", crlf, lf)
	}
	if !strings.HasPrefix(lf, "sha256:") || len(lf) != len("sha256:")+64 {
		t.Errorf("unexpected hash format %q", lf)
	}
	if HashBytes([]byte("a\nb")) == lf {
		t.Error("different content hashed equal")
	}
}
