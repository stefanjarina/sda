// Package catalog holds the service folders shipped inside the sda binary and
// the default global sda.yaml written on first run.
//
// A Catalog wraps any fs.FS whose top-level directories are service folders,
// so tests can use fstest.MapFS instead of the embedded files.
package catalog

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"sort"
)

// The all: prefix is required: without it, .env and other dotfiles in a
// service folder are silently left out of the binary.
//
//go:embed all:services
var embedded embed.FS

//go:embed default-sda.yaml
var defaultGlobal []byte

// DefaultGlobal returns the global sda.yaml written on first run.
func DefaultGlobal() []byte {
	return bytes.Clone(defaultGlobal)
}

// Catalog is a set of service folders: <name>/<files...> at the root of FS.
type Catalog struct {
	fsys fs.FS
}

// New wraps fsys, whose top-level directories are service folders.
func New(fsys fs.FS) *Catalog {
	return &Catalog{fsys: fsys}
}

// Embedded returns the catalog compiled into this binary.
func Embedded() *Catalog {
	sub, err := fs.Sub(embedded, "services")
	if err != nil {
		panic(err) // the embed directive guarantees the directory exists
	}
	return New(sub)
}

// FS returns the underlying file system (service folders at the root).
func (c *Catalog) FS() fs.FS {
	return c.fsys
}

// List returns the names of all catalog services, sorted.
func (c *Catalog) List() ([]string, error) {
	entries, err := fs.ReadDir(c.fsys, ".")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// Has reports whether the catalog ships a service called name.
func (c *Catalog) Has(name string) bool {
	if name == "" || name == "." || !fs.ValidPath(name) {
		return false
	}
	info, err := fs.Stat(c.fsys, name)
	return err == nil && info.IsDir()
}

// Files returns the slash-separated paths of every file of a service,
// relative to its folder, sorted (e.g. "compose.yaml", "volumes/api/kong.yml").
func (c *Catalog) Files(name string) ([]string, error) {
	if !c.Has(name) {
		return nil, fmt.Errorf("service '%s' is not in the catalog", name)
	}
	var files []string
	err := fs.WalkDir(c.fsys, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, p[len(name)+1:])
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// ReadFile returns the content of one file of a service.
func (c *Catalog) ReadFile(name, file string) ([]byte, error) {
	return fs.ReadFile(c.fsys, path.Join(name, file))
}

// Hash returns the hash (see HashBytes) of every file of a service, keyed by
// the paths Files returns.
func (c *Catalog) Hash(name string) (map[string]string, error) {
	files, err := c.Files(name)
	if err != nil {
		return nil, err
	}
	hashes := make(map[string]string, len(files))
	for _, f := range files {
		data, err := c.ReadFile(name, f)
		if err != nil {
			return nil, err
		}
		hashes[f] = HashBytes(data)
	}
	return hashes, nil
}

// HashBytes returns "sha256:<hex>" of data with CRLF line endings normalized
// to LF, so a checkout or an editor switching line endings does not count as
// a modification.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}
