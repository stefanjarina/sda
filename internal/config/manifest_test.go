package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stefanjarina/sda/internal/catalog"
)

const (
	composeV1 = "services:\n  db:\n    image: db:1\n"
	composeV2 = "services:\n  db:\n    image: db:2\n"
	metaV1    = "name: DB\n"
)

func catalogV1() *catalog.Catalog {
	return catalog.New(fstest.MapFS{
		"db/compose.yaml":    {Data: []byte(composeV1)},
		"db/sda.yaml":        {Data: []byte(metaV1)},
		"db/.env":            {Data: []byte("A=1\n")},
		"cache/compose.yaml": {Data: []byte("services: {cache: {}}\n")},
	})
}

// catalogV2 changes db's compose file and drops .env, removes cache and adds queue.
func catalogV2() *catalog.Catalog {
	return catalog.New(fstest.MapFS{
		"db/compose.yaml":    {Data: []byte(composeV2)},
		"db/sda.yaml":        {Data: []byte(metaV1)},
		"queue/compose.yaml": {Data: []byte("services: {queue: {}}\n")},
	})
}

// installV1 runs the first run with catalogV1 and returns the config dir.
func installV1(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	first, err := Initialize(filepath.Join(dir, GlobalFileName), catalogV1(), "v2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !first {
		t.Fatal("Initialize did not report a first run")
	}
	return dir
}

func openStore(t *testing.T, dir string, cat *catalog.Catalog) *Store {
	t.Helper()
	s, err := OpenStore(dir, cat, "v2.1.0")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func stateOf(t *testing.T, s *Store, name string) State {
	t.Helper()
	st, err := s.State(name)
	if err != nil {
		t.Fatalf("State(%s): %v", name, err)
	}
	return st
}

func editFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(content), 0644))
}

func TestInitializeFirstRun(t *testing.T) {
	dir := installV1(t)

	global, unknown, err := LoadGlobal(filepath.Join(dir, GlobalFileName))
	if err != nil || len(unknown) != 0 || global.Prefix != "sda" {
		t.Errorf("default global: %+v %v %v", global, unknown, err)
	}
	for _, rel := range []string{"services/db/compose.yaml", "services/db/sda.yaml", "services/db/.env", "services/cache/compose.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s not materialized: %v", rel, err)
		}
	}

	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != ManifestVersion || m.SdaVersion != "v2.0.0" || len(m.Services) != 2 {
		t.Errorf("manifest = %+v", m)
	}
	if got := m.Services["db"].Files["compose.yaml"]; got != catalog.HashBytes([]byte(composeV1)) {
		t.Errorf("db compose hash = %s", got)
	}

	// Not a first run any more: nothing is rewritten.
	editFile(t, dir, "services/db/compose.yaml", "edited\n")
	first, err := Initialize(filepath.Join(dir, GlobalFileName), catalogV1(), "v2.0.0")
	if err != nil || first {
		t.Errorf("second Initialize: first=%v err=%v", first, err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "services", "db", "compose.yaml"))
	if string(data) != "edited\n" {
		t.Error("second Initialize overwrote a service")
	}
}

// A first run that fails part-way writes no global file, so the next run
// is a first run again and finishes the catalog; folders the failed run
// already wrote are recorded, not left without a manifest entry.
func TestInitializeRetriesAfterFailedFirstRun(t *testing.T) {
	dir := t.TempDir()
	global := filepath.Join(dir, GlobalFileName)
	writeFiles(t, dir, map[string]string{"services/db": "a file blocks the folder\n"})
	if _, err := Initialize(global, catalogV1(), "v"); err == nil {
		t.Fatal("first run succeeded although services/db is a file")
	}
	if _, err := os.Stat(global); !os.IsNotExist(err) {
		t.Fatal("global file written by a failed first run")
	}
	if !isDir(ServiceDir(dir, "cache")) {
		t.Fatal("test setup: cache should be materialized before db fails")
	}

	must(t, os.Remove(ServiceDir(dir, "db")))
	first, err := Initialize(global, catalogV1(), "v")
	if err != nil || !first {
		t.Fatalf("retry: first=%v err=%v", first, err)
	}
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Services) != 2 || len(m.Services["cache"].Files) == 0 || len(m.Services["db"].Files) == 0 {
		t.Errorf("manifest services = %+v", m.Services)
	}
	if _, err := os.Stat(global); err != nil {
		t.Error("global file not written by the completed first run")
	}
	// Recorded, so a newer catalog sees cache as untouched (retired here).
	assertStates(t, openStore(t, dir, catalogV2()), map[string]State{"db": StateOutdated, "cache": StateRetired, "queue": StateNew})
}

func TestInitializeKeepsExistingFolders(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"services/db/compose.yaml": "mine\n"})
	if _, err := Initialize(filepath.Join(dir, GlobalFileName), catalogV1(), "v"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "services", "db", "compose.yaml"))
	if string(data) != "mine\n" {
		t.Error("first run overwrote an existing folder")
	}
	if st := stateOf(t, openStore(t, dir, catalogV1()), "db"); st != StateModified {
		t.Errorf("pre-existing edited folder: state %s, want modified", st)
	}
}

func TestInitializeExistingGlobalIsNotFirstRun(t *testing.T) {
	dir := t.TempDir()
	global := filepath.Join(dir, GlobalFileName)
	must(t, os.WriteFile(global, []byte("prefix: dev\n"), 0600))
	first, err := Initialize(global, catalogV1(), "v")
	if err != nil || first {
		t.Fatalf("first=%v err=%v", first, err)
	}
	if _, err := os.Stat(ServicesDir(dir)); !os.IsNotExist(err) {
		t.Error("services materialized although the global file existed")
	}
	data, _ := os.ReadFile(global)
	if string(data) != "prefix: dev\n" {
		t.Error("global file rewritten")
	}
}

func TestInitializeRecreatesMissingGlobalOnly(t *testing.T) {
	dir := installV1(t)
	global := filepath.Join(dir, GlobalFileName)
	must(t, os.Remove(global))
	must(t, os.RemoveAll(ServiceDir(dir, "cache")))

	first, err := Initialize(global, catalogV1(), "v")
	if err != nil || first {
		t.Fatalf("first=%v err=%v", first, err)
	}
	if _, err := os.Stat(global); err != nil {
		t.Error("global file not recreated")
	}
	if isDir(ServiceDir(dir, "cache")) {
		t.Error("a deleted service came back")
	}
}

// Every state, including dropped.
func TestStates(t *testing.T) {
	dir := installV1(t)
	writeFiles(t, dir, map[string]string{"services/myapp/compose.yaml": "services: {app: {}}\n"})

	s := openStore(t, dir, catalogV1())
	want := map[string]State{"db": StateCurrent, "cache": StateCurrent, "myapp": StateCustom}
	assertStates(t, s, want)

	// Local and extra files never count as modifications.
	writeFiles(t, dir, map[string]string{
		"services/db/override.env":          "SDA_PORT_5432=5433\n",
		"services/db/compose.override.yaml": "services: {}\n",
		"services/db/notes.txt":             "extra\n",
	})
	// CRLF line endings are not a modification either.
	editFile(t, dir, "services/db/sda.yaml", strings.ReplaceAll(metaV1, "\n", "\r\n"))
	assertStates(t, s, want)

	// Upgrade the binary: db changes in the catalog, cache is dropped, queue is added.
	s = openStore(t, dir, catalogV2())
	assertStates(t, s, map[string]State{"db": StateOutdated, "cache": StateRetired, "queue": StateNew, "myapp": StateCustom})

	// The user edits db too: conflict.
	editFile(t, dir, "services/db/compose.yaml", "edited\n")
	if st := stateOf(t, s, "db"); st != StateConflict {
		t.Errorf("db edited + catalog changed: %s, want conflict", st)
	}

	// Under the old catalog the same edit is a plain modification.
	if st := stateOf(t, openStore(t, dir, catalogV1()), "db"); st != StateModified {
		t.Errorf("db edited: %s, want modified", st)
	}

	// Deleting a shipped file is a modification.
	dir2 := installV1(t)
	must(t, os.Remove(filepath.Join(ServiceDir(dir2, "db"), ".env")))
	if st := stateOf(t, openStore(t, dir2, catalogV1()), "db"); st != StateModified {
		t.Errorf("shipped file deleted: %s, want modified", st)
	}

	// Deleting the folder: removed (catalog) or dropped (retired service).
	must(t, os.RemoveAll(ServiceDir(dir, "db")))
	must(t, os.RemoveAll(ServiceDir(dir, "cache")))
	if st := stateOf(t, s, "db"); st != StateRemoved {
		t.Errorf("db folder deleted: %s, want removed", st)
	}
	if st := stateOf(t, s, "cache"); st != StateDropped {
		t.Errorf("cache folder deleted after retirement: %s, want dropped", st)
	}
	assertStates(t, s, map[string]State{"db": StateRemoved, "queue": StateNew, "myapp": StateCustom})

	// Save prunes the dropped entry and keeps the removed one.
	must(t, s.Save())
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Services["cache"]; ok {
		t.Error("dropped service still in the manifest")
	}
	if _, ok := m.Services["db"]; !ok {
		t.Error("removed service lost its manifest entry (it would turn into new)")
	}
	if m.SdaVersion != "v2.1.0" {
		t.Errorf("sdaVersion = %s", m.SdaVersion)
	}

	if _, err := s.State("nope"); !errors.Is(err, ErrUnknownService) {
		t.Errorf("unknown service: %v", err)
	}

	// Names that would resolve outside their own folder are never services.
	writeFiles(t, dir, map[string]string{"services/.hidden/compose.yaml": "services: {}\n"})
	for _, name := range []string{"", ".", "..", "../services", "myapp/..", `myapp\..`, ".hidden"} {
		if st, err := s.State(name); !errors.Is(err, ErrUnknownService) {
			t.Errorf("State(%q) = %q, %v; want unknown service", name, st, err)
		}
	}
}

// A newer catalog adds a file to an installed service: outdated while the
// path is free (or already holds the same content), conflict when the user
// has their own file there, which an upgrade would overwrite.
func TestStateCatalogAddsFile(t *testing.T) {
	dir := installV1(t)
	catV3 := catalog.New(fstest.MapFS{
		"db/compose.yaml":    {Data: []byte(composeV1)},
		"db/sda.yaml":        {Data: []byte(metaV1)},
		"db/.env":            {Data: []byte("A=1\n")},
		"db/init.sql":        {Data: []byte("CREATE TABLE t;\n")},
		"cache/compose.yaml": {Data: []byte("services: {cache: {}}\n")},
	})
	s := openStore(t, dir, catV3)
	if st := stateOf(t, s, "db"); st != StateOutdated {
		t.Errorf("new catalog file, untouched folder: %s, want outdated", st)
	}
	editFile(t, dir, "services/db/init.sql", "CREATE TABLE t;\n")
	if st := stateOf(t, s, "db"); st != StateOutdated {
		t.Errorf("new catalog file already on disk, same content: %s, want outdated", st)
	}
	editFile(t, dir, "services/db/init.sql", "mine\n")
	if st := stateOf(t, s, "db"); st != StateConflict {
		t.Errorf("new catalog file collides with a user file: %s, want conflict", st)
	}
}

func TestStateCatalogFolderWithoutManifest(t *testing.T) {
	dir := installV1(t)
	must(t, os.Remove(ManifestPath(dir)))
	s := openStore(t, dir, catalogV1())
	if st := stateOf(t, s, "db"); st != StateCurrent {
		t.Errorf("identical folder, no manifest: %s, want current", st)
	}
	editFile(t, dir, "services/db/compose.yaml", "edited\n")
	if st := stateOf(t, s, "db"); st != StateModified {
		t.Errorf("edited folder, no manifest: %s, want modified", st)
	}
}

func TestStateInstalled(t *testing.T) {
	installed := []State{StateCurrent, StateOutdated, StateModified, StateConflict, StateRetired, StateCustom}
	notInstalled := []State{StateNew, StateRemoved, StateDropped}
	for _, st := range installed {
		if !st.Installed() {
			t.Errorf("%s.Installed() = false", st)
		}
	}
	for _, st := range notInstalled {
		if st.Installed() {
			t.Errorf("%s.Installed() = true", st)
		}
	}
}

func TestMaterializeUpgrade(t *testing.T) {
	dir := installV1(t)
	writeFiles(t, dir, map[string]string{"services/db/override.env": "SDA_PASSWORD=x\n"})

	s := openStore(t, dir, catalogV2())
	must(t, s.Materialize("db"))
	must(t, s.Save())

	svcDir := ServiceDir(dir, "db")
	data, _ := os.ReadFile(filepath.Join(svcDir, "compose.yaml"))
	if string(data) != composeV2 {
		t.Errorf("compose.yaml not upgraded: %q", data)
	}
	if _, err := os.Stat(filepath.Join(svcDir, ".env")); !os.IsNotExist(err) {
		t.Error("untouched file the catalog no longer ships was kept")
	}
	if _, err := os.Stat(filepath.Join(svcDir, "override.env")); err != nil {
		t.Error("local file removed by an upgrade")
	}
	if st := stateOf(t, openStore(t, dir, catalogV2()), "db"); st != StateCurrent {
		t.Errorf("after upgrade: %s, want current", st)
	}
}

func TestMaterializeKeepsEditedObsoleteFile(t *testing.T) {
	dir := installV1(t)
	editFile(t, dir, "services/db/.env", "A=mine\n")
	s := openStore(t, dir, catalogV2())
	must(t, s.Materialize("db"))
	if _, err := os.Stat(filepath.Join(ServiceDir(dir, "db"), ".env")); err != nil {
		t.Error("edited file the catalog no longer ships was deleted")
	}
}

func TestInstall(t *testing.T) {
	dir := installV1(t)
	s := openStore(t, dir, catalogV2())

	// new
	installed, err := s.Install("queue")
	if err != nil || !installed {
		t.Fatalf("Install(queue) = %v, %v", installed, err)
	}
	if st := stateOf(t, openStore(t, dir, catalogV2()), "queue"); st != StateCurrent {
		t.Errorf("queue after install: %s", st)
	}

	// already installed: nothing is written, even when outdated
	editFile(t, dir, "services/db/sda.yaml", "name: Mine\n")
	installed, err = s.Install("db")
	if err != nil || installed {
		t.Errorf("Install(db) = %v, %v; want false, nil", installed, err)
	}
	data, _ := os.ReadFile(filepath.Join(ServiceDir(dir, "db"), "sda.yaml"))
	if string(data) != "name: Mine\n" {
		t.Error("Install overwrote an installed service")
	}

	// removed
	must(t, os.RemoveAll(ServiceDir(dir, "db")))
	if installed, err := s.Install("db"); err != nil || !installed {
		t.Errorf("Install(removed db) = %v, %v", installed, err)
	}

	// dropped (in manifest, not in catalog, not on disk)
	must(t, os.RemoveAll(ServiceDir(dir, "cache")))
	if st := stateOf(t, s, "cache"); st != StateDropped {
		t.Fatalf("cache state = %s, want dropped", st)
	}
	if installed, err := s.Install("cache"); installed || !errors.Is(err, ErrUnknownService) {
		t.Errorf("Install(dropped cache) = %v, %v; want false, ErrUnknownService", installed, err)
	}

	// not in the catalog
	if _, err := s.Install("nope"); !errors.Is(err, ErrUnknownService) {
		t.Errorf("Install(nope) error = %v", err)
	}
}

func TestRequireInstalled(t *testing.T) {
	dir := installV1(t)
	s := openStore(t, dir, catalogV2())
	if err := s.RequireInstalled("db"); err != nil {
		t.Errorf("db: %v", err)
	}
	if err := s.RequireInstalled("cache"); err != nil {
		t.Errorf("retired cache is installed: %v", err)
	}
	var notInstalled *NotInstalledError
	err := s.RequireInstalled("queue")
	if !errors.As(err, &notInstalled) {
		t.Fatalf("queue: %v, want NotInstalledError", err)
	}
	if want := "Service 'queue' is not installed (sda ls --catalog; install with sda up queue)"; err.Error() != want {
		t.Errorf("message = %q", err)
	}
	// removed (in catalog and manifest, folder deleted)
	must(t, os.RemoveAll(ServiceDir(dir, "db")))
	if st := stateOf(t, s, "db"); st != StateRemoved {
		t.Fatalf("db state = %s, want removed", st)
	}
	err = s.RequireInstalled("db")
	if !errors.As(err, &notInstalled) || notInstalled.Name != "db" {
		t.Errorf("removed db: %v, want NotInstalledError for db", err)
	}
	// dropped (in manifest only, folder deleted)
	must(t, os.RemoveAll(ServiceDir(dir, "cache")))
	if st := stateOf(t, s, "cache"); st != StateDropped {
		t.Fatalf("cache state = %s, want dropped", st)
	}
	if err := s.RequireInstalled("cache"); !errors.Is(err, ErrUnknownService) {
		t.Errorf("dropped cache: %v, want ErrUnknownService", err)
	}
	if err := s.RequireInstalled("nope"); !errors.Is(err, ErrUnknownService) {
		t.Errorf("nope: %v", err)
	}
}

func TestLoadManifestErrors(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(ManifestPath(dir), []byte("{not json"), 0644))
	if _, err := LoadManifest(dir); err == nil {
		t.Error("corrupt manifest accepted")
	}
	data, _ := json.Marshal(Manifest{Version: ManifestVersion + 1})
	must(t, os.WriteFile(ManifestPath(dir), data, 0644))
	if _, err := LoadManifest(dir); err == nil || !strings.Contains(err.Error(), "newer sda") {
		t.Errorf("future manifest: %v", err)
	}
	must(t, os.WriteFile(ManifestPath(dir), []byte(`{"version":1}`), 0644))
	m, err := LoadManifest(dir)
	if err != nil || m.Services == nil {
		t.Errorf("manifest without services: %+v %v", m, err)
	}
}

func TestBackup(t *testing.T) {
	dir := installV1(t)
	writeFiles(t, dir, map[string]string{"services/db/override.env": "SDA_PASSWORD=x\n"})
	s := openStore(t, dir, catalogV1())
	now := time.Date(2026, 12, 5, 14, 22, 33, 0, time.UTC)

	root, err := s.Backup([]string{"db", "missing"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, BackupsDirName, "20261205-142233"); root != want {
		t.Errorf("backup dir = %s, want %s", root, want)
	}
	for _, rel := range []string{"compose.yaml", "sda.yaml", ".env", "override.env"} {
		if _, err := os.Stat(filepath.Join(root, "services", "db", rel)); err != nil {
			t.Errorf("%s not backed up: %v", rel, err)
		}
	}
	if isDir(filepath.Join(root, "services", "missing")) {
		t.Error("backup created a folder for a service without one")
	}

	root2, err := s.Backup([]string{"db"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if root2 != root+"-2" {
		t.Errorf("second backup in the same second = %s, want %s-2", root2, root)
	}
}

// A backup folder that cannot be checked is an error, not an endless search
// for a free name (backups/ being a file gives ENOTDIR on Unix).
func TestBackupFailsWhenFolderCannotBeChecked(t *testing.T) {
	dir := installV1(t)
	writeFiles(t, dir, map[string]string{BackupsDirName: "not a folder\n"})
	s := openStore(t, dir, catalogV1())
	done := make(chan error, 1)
	go func() {
		_, err := s.Backup([]string{"db"}, time.Date(2026, 12, 5, 14, 22, 33, 0, time.UTC))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Backup succeeded although backups/ is a file")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Backup did not return")
	}
}

// Folders discovery ignores (no compose file, invalid name) are not custom
// services in States. A catalog service missing its compose file still
// counts: that is a modification. State keeps answering for single names,
// so commands can explain why a folder is skipped.
func TestStatesSkipsNonServiceFolders(t *testing.T) {
	dir := installV1(t)
	writeFiles(t, dir, map[string]string{
		"services/notes/readme.txt":      "not a service\n",
		"services/bad.name/compose.yaml": "services: {app: {}}\n",
		"services/ls/compose.yaml":       "services: {app: {}}\n",
		"services/myapp/compose.yaml":    "services: {app: {}}\n",
	})
	must(t, os.Remove(filepath.Join(ServiceDir(dir, "cache"), "compose.yaml")))
	s := openStore(t, dir, catalogV1())
	assertStates(t, s, map[string]State{"db": StateCurrent, "cache": StateModified, "myapp": StateCustom})
	if st := stateOf(t, s, "notes"); st != StateCustom {
		t.Errorf("State(notes) = %s, want custom (the folder exists)", st)
	}
}

func assertStates(t *testing.T, s *Store, want map[string]State) {
	t.Helper()
	got, err := s.States()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Errorf("States() = %v, want %v", got, want)
		return
	}
	for name, st := range want {
		if got[name] != st {
			t.Errorf("state of %s = %s, want %s", name, got[name], st)
		}
	}
}

func TestFirstRunWithEmbeddedCatalog(t *testing.T) {
	dir := t.TempDir()
	first, err := Initialize(filepath.Join(dir, GlobalFileName), catalog.Embedded(), "v2.0.0")
	if err != nil || !first {
		t.Fatalf("first=%v err=%v", first, err)
	}
	services, warnings, err := Discover(dir)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("Discover: %v %v", warnings, err)
	}
	found := map[string]bool{}
	for _, svc := range services {
		found[svc.Name] = true
		if svc.MetaErr != nil || len(svc.MetaUnknownKeys) != 0 {
			t.Errorf("%s: meta %v unknown %v", svc.Name, svc.MetaErr, svc.MetaUnknownKeys)
		}
	}
	if !found["postgres"] || !found["redis"] {
		t.Errorf("discovered %v, want postgres and redis", found)
	}
	states, err := openStore(t, dir, catalog.Embedded()).States()
	if err != nil {
		t.Fatal(err)
	}
	for name, st := range states {
		if st != StateCurrent {
			t.Errorf("%s: %s right after the first run", name, st)
		}
	}
}

// A backup is a faithful copy: contents, permission bits and nested folders.
func TestBackupCopiesContentsAndModes(t *testing.T) {
	dir := installV1(t)
	files := map[string]string{
		"services/db/override.env":          "SDA_PASSWORD=secret\n",
		"services/db/compose.override.yaml": "services:\n  db:\n    environment: {A: b}\n",
		"services/db/init/01-schema.sql":    "create table t (id int);\n",
		"services/db/init/deep/02-seed.sql": "insert into t values (1);\n",
		"services/db/scripts/entrypoint.sh": "#!/bin/sh\nexec \"$@\"\n",
		"services/db/certs/server.key":      "-----BEGIN KEY-----\n",
	}
	writeFiles(t, dir, files)
	must(t, os.Chmod(filepath.Join(dir, "services/db/scripts/entrypoint.sh"), 0755))
	must(t, os.Chmod(filepath.Join(dir, "services/db/certs/server.key"), 0600))
	files["services/db/compose.yaml"] = composeV1
	files["services/db/sda.yaml"] = metaV1
	files["services/db/.env"] = "A=1\n"

	root, err := openStore(t, dir, catalogV1()).Backup([]string{"db"}, time.Date(2026, 12, 5, 14, 22, 33, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range files {
		src := filepath.Join(dir, filepath.FromSlash(rel))
		dst := filepath.Join(root, filepath.FromSlash(rel))
		got, err := os.ReadFile(dst)
		if err != nil {
			t.Errorf("%s not backed up: %v", rel, err)
			continue
		}
		if string(got) != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
		srcInfo, err1 := os.Stat(src)
		dstInfo, err2 := os.Stat(dst)
		if err1 != nil || err2 != nil {
			t.Fatal(err1, err2)
		}
		if runtime.GOOS != "windows" && srcInfo.Mode().Perm() != dstInfo.Mode().Perm() {
			t.Errorf("%s mode = %v, want %v", rel, dstInfo.Mode().Perm(), srcInfo.Mode().Perm())
		}
	}
}

// A service folder that is a symlink is backed up through the link, as a
// real folder; symlinks and other non-regular entries inside are skipped.
func TestBackupFollowsSymlinkedServiceFolder(t *testing.T) {
	dir := installV1(t)
	real := t.TempDir()
	writeFiles(t, real, map[string]string{"compose.yaml": "services: {app: {}}\n", "conf/app.ini": "x=1\n"})
	if err := os.Symlink(real, filepath.Join(dir, "services", "app")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	must(t, os.Symlink(filepath.Join(real, "compose.yaml"), filepath.Join(real, "link.yaml")))
	mkfifo(t, filepath.Join(real, "fifo"))

	root, err := openStore(t, dir, catalogV1()).Backup([]string{"app"}, time.Date(2026, 12, 5, 14, 22, 33, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "services", "app")
	if info, err := os.Lstat(backup); err != nil || !info.IsDir() {
		t.Fatalf("backup of a symlinked folder is not a real folder: %v %v", info, err)
	}
	for rel, want := range map[string]string{"compose.yaml": "services: {app: {}}\n", "conf/app.ini": "x=1\n"} {
		if got, err := os.ReadFile(filepath.Join(backup, filepath.FromSlash(rel))); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", rel, got, err, want)
		}
	}
	for _, rel := range []string{"link.yaml", "fifo"} {
		if _, err := os.Lstat(filepath.Join(backup, rel)); !os.IsNotExist(err) {
			t.Errorf("non-regular %s copied into the backup: %v", rel, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(real, "compose.yaml")); err != nil {
		t.Errorf("backup touched the link target: %v", err)
	}
}

func TestMaterializeAndStateNestedSubdirs(t *testing.T) {
	catV1 := catalog.New(fstest.MapFS{
		"stack/compose.yaml":         {Data: []byte(composeV1)},
		"stack/conf/api/kong.yml":    {Data: []byte("services: []\n")},
		"stack/conf/db/init/01.sql":  {Data: []byte("SELECT 1;\n")},
	})
	catV2 := catalog.New(fstest.MapFS{
		"stack/compose.yaml":         {Data: []byte(composeV1)},
		"stack/conf/api/kong.yml":    {Data: []byte("services: [a]\n")},
		"stack/conf/db/init/02.sql":  {Data: []byte("SELECT 2;\n")},
	})

	dir := t.TempDir()
	s := openStore(t, dir, catV1)
	must(t, s.Materialize("stack"))
	must(t, s.Save())

	svcDir := ServiceDir(dir, "stack")
	for rel, want := range map[string]string{
		"compose.yaml":        composeV1,
		"conf/api/kong.yml":   "services: []\n",
		"conf/db/init/01.sql": "SELECT 1;\n",
	} {
		got, err := os.ReadFile(filepath.Join(svcDir, filepath.FromSlash(rel)))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", rel, got, err, want)
		}
	}
	if st := stateOf(t, openStore(t, dir, catV1), "stack"); st != StateCurrent {
		t.Errorf("after materialize: %s, want current", st)
	}

	// Editing a nested file marks the service modified.
	editFile(t, dir, "services/stack/conf/api/kong.yml", "edited\n")
	if st := stateOf(t, openStore(t, dir, catV1), "stack"); st != StateModified {
		t.Errorf("nested file edited: %s, want modified", st)
	}
	if st := stateOf(t, openStore(t, dir, catV2), "stack"); st != StateConflict {
		t.Errorf("nested file edited + catalog changed: %s, want conflict", st)
	}

	// Restoring and upgrading via catV2: outdated -> Materialize updates changed,
	// adds new nested file, and deletes untouched obsolete nested file.
	editFile(t, dir, "services/stack/conf/api/kong.yml", "services: []\n")
	s2 := openStore(t, dir, catV2)
	if st := stateOf(t, s2, "stack"); st != StateOutdated {
		t.Errorf("nested catalog upgrade: %s, want outdated", st)
	}
	must(t, s2.Materialize("stack"))
	must(t, s2.Save())

	if got, err := os.ReadFile(filepath.Join(svcDir, "conf", "api", "kong.yml")); err != nil || string(got) != "services: [a]\n" {
		t.Errorf("kong.yml = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(svcDir, "conf", "db", "init", "02.sql")); err != nil || string(got) != "SELECT 2;\n" {
		t.Errorf("02.sql = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(svcDir, "conf", "db", "init", "01.sql")); !os.IsNotExist(err) {
		t.Errorf("obsolete nested file 01.sql was not removed: %v", err)
	}
	if st := stateOf(t, openStore(t, dir, catV2), "stack"); st != StateCurrent {
		t.Errorf("after nested upgrade: %s, want current", st)
	}
}

func TestStatesWhenServicesDirMissingOrFile(t *testing.T) {
	// Missing services/ directory: catalog entries report StateNew without error.
	dir := t.TempDir()
	s := openStore(t, dir, catalogV1())
	assertStates(t, s, map[string]State{"db": StateNew, "cache": StateNew})

	// services/ is a regular file: States returns a non-ErrNotExist error.
	writeFiles(t, dir, map[string]string{ServicesDirName: "not a directory\n"})
	if _, err := s.States(); err == nil {
		t.Error("States() succeeded although services/ is a regular file")
	}
}
