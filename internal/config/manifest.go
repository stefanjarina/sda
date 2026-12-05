package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stefanjarina/sda/internal/catalog"
)

// ManifestVersion is the catalog.lock.json format version.
const ManifestVersion = 1

// Manifest is catalog.lock.json: per service, the hash of every shipped file
// as sda last wrote it.
type Manifest struct {
	Version int `json:"version"`
	// SdaVersion is informational: the sda that last wrote the manifest.
	SdaVersion string                   `json:"sdaVersion"`
	Services   map[string]ManifestEntry `json:"services"`
}

// ManifestEntry lists a service's shipped files: path (slash-separated,
// relative to the service folder) to catalog.HashBytes.
type ManifestEntry struct {
	Files map[string]string `json:"files"`
}

// ManifestPath returns <configDir>/catalog.lock.json.
func ManifestPath(configDir string) string {
	return filepath.Join(configDir, ManifestFileName)
}

// LoadManifest reads catalog.lock.json. A missing file is an empty manifest.
func LoadManifest(configDir string) (*Manifest, error) {
	m := &Manifest{Version: ManifestVersion, Services: map[string]ManifestEntry{}}
	data, err := os.ReadFile(ManifestPath(configDir))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("%s: %v (delete it to rebuild: services are then compared with the catalog)", ManifestPath(configDir), err)
	}
	if m.Version > ManifestVersion {
		return nil, fmt.Errorf("%s was written by a newer sda (format %d, this sda reads %d)", ManifestPath(configDir), m.Version, ManifestVersion)
	}
	if m.Services == nil {
		m.Services = map[string]ManifestEntry{}
	}
	return m, nil
}

// State is a service's relation between the catalog (C), the manifest (M)
// and the disk (D). See spec 01 › Per-service state.
type State string

const (
	// StateCurrent: D = M = C. Up to date, untouched.
	StateCurrent State = "current"
	// StateOutdated: D = M ≠ C. Untouched; the catalog ships a newer version.
	StateOutdated State = "outdated"
	// StateModified: D ≠ M, M = C. The user edited shipped files.
	StateModified State = "modified"
	// StateConflict: D ≠ M, M ≠ C. Edited by the user and changed in the catalog.
	StateConflict State = "conflict"
	// StateNew: in C only. Never installed.
	StateNew State = "new"
	// StateRemoved: in C and M, not on disk. Installed once, then deleted.
	StateRemoved State = "removed"
	// StateRetired: in M and on disk, not in C. Dropped from the catalog.
	StateRetired State = "retired"
	// StateCustom: on disk only. The user's own service.
	StateCustom State = "custom"
	// StateDropped: in M only. Nothing to show; pruned on the next Save.
	StateDropped State = "dropped"
)

// Installed reports whether the service has a folder on disk.
func (s State) Installed() bool {
	switch s {
	case StateCurrent, StateOutdated, StateModified, StateConflict, StateRetired, StateCustom:
		return true
	}
	return false
}

// NotInstalledError is returned for a catalog service without a folder.
type NotInstalledError struct {
	Name string
}

func (e *NotInstalledError) Error() string {
	return fmt.Sprintf("Service '%s' is not installed (sda ls --catalog; install with sda up %s)", e.Name, e.Name)
}

// ErrUnknownService: the name is neither installed nor in the catalog.
var ErrUnknownService = errors.New("unknown service")

// Store ties a config directory to a catalog and its manifest. Methods that
// change the manifest only change it in memory; call Save to write it.
type Store struct {
	Dir        string
	Catalog    *catalog.Catalog
	Manifest   *Manifest
	SdaVersion string
}

// OpenStore loads the manifest of configDir.
func OpenStore(configDir string, cat *catalog.Catalog, sdaVersion string) (*Store, error) {
	m, err := LoadManifest(configDir)
	if err != nil {
		return nil, err
	}
	return &Store{Dir: configDir, Catalog: cat, Manifest: m, SdaVersion: sdaVersion}, nil
}

// State computes the state of one service.
//
// A catalog service on disk but missing from the manifest (the manifest was
// deleted, or the folder was created by hand) is current when its files equal
// the catalog's and modified otherwise, so it is never overwritten silently.
func (s *Store) State(name string) (State, error) {
	if !isFolderName(name) {
		return "", fmt.Errorf("%w '%s'", ErrUnknownService, name)
	}
	inC := s.Catalog.Has(name)
	entry, inM := s.Manifest.Services[name]
	onD := isDir(ServiceDir(s.Dir, name))

	switch {
	case !inC && !inM && !onD:
		return "", fmt.Errorf("%w '%s'", ErrUnknownService, name)
	case !inC && !inM:
		return StateCustom, nil
	case !inC && onD:
		return StateRetired, nil
	case !inC:
		return StateDropped, nil
	case !onD && inM:
		return StateRemoved, nil
	case !onD:
		return StateNew, nil
	}

	catHashes, err := s.Catalog.Hash(name)
	if err != nil {
		return "", err
	}
	if !inM {
		same, err := s.diskMatches(name, catHashes, catHashes)
		if err != nil {
			return "", err
		}
		if same {
			return StateCurrent, nil
		}
		return StateModified, nil
	}

	dEqM, err := s.diskMatches(name, entry.Files, catHashes)
	if err != nil {
		return "", err
	}
	mEqC := maps.Equal(entry.Files, catHashes)
	switch {
	case dEqM && mEqC:
		return StateCurrent, nil
	case dEqM:
		return StateOutdated, nil
	case mEqC:
		return StateModified, nil
	default:
		return StateConflict, nil
	}
}

// isDiscoverable applies Discover's rules to one folder: a valid, unreserved
// name and a compose file.
func isDiscoverable(configDir, name string) bool {
	return ValidateServiceName(name) == nil && FindComposeFile(ServiceDir(configDir, name)) != ""
}

// isFolderName reports whether name can be a service: a direct, non-hidden
// subdirectory of services/, as States lists them. It rejects "", ".", ".."
// and anything with a path separator, so a name never resolves outside its
// own folder (sda config path .. is not the config directory).
func isFolderName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, `/\`)
}

// diskMatches reports whether every file in want has that hash on disk.
// Local and extra files are ignored; a deleted shipped file is a
// modification. A catalog file missing from want (added by a newer catalog)
// counts only when the disk has a different file at its path: absent, the
// upgrade simply adds it; different, the upgrade would overwrite the user's
// file.
func (s *Store) diskMatches(name string, want, catHashes map[string]string) (bool, error) {
	dir := ServiceDir(s.Dir, name)
	for rel, hash := range want {
		got, err := hashDiskFile(dir, rel)
		if err != nil {
			return false, err
		}
		if got != hash {
			return false, nil
		}
	}
	for rel, hash := range catHashes {
		if _, listed := want[rel]; listed {
			continue
		}
		got, err := hashDiskFile(dir, rel)
		if err != nil {
			return false, err
		}
		if got != "" && got != hash {
			return false, nil
		}
	}
	return true, nil
}

// hashDiskFile returns "" for a missing file.
func hashDiskFile(dir, rel string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return catalog.HashBytes(data), nil
}

// States returns the state of every service in the catalog, the manifest or
// on disk. Dropped services are left out, and so are folders that are only
// on disk but that discovery ignores (invalid or reserved name, no compose
// file): they are not custom services. State still answers for them.
func (s *Store) States() (map[string]State, error) {
	names := map[string]bool{}
	catNames, err := s.Catalog.List()
	if err != nil {
		return nil, err
	}
	for _, n := range catNames {
		names[n] = true
	}
	for n := range s.Manifest.Services {
		names[n] = true
	}
	entries, err := os.ReadDir(ServicesDir(s.Dir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") && isDir(filepath.Join(ServicesDir(s.Dir), e.Name())) {
			names[e.Name()] = true
		}
	}

	states := map[string]State{}
	for n := range names {
		st, err := s.State(n)
		if err != nil {
			return nil, err
		}
		if st == StateCustom && !isDiscoverable(s.Dir, n) {
			continue
		}
		if st != StateDropped {
			states[n] = st
		}
	}
	return states, nil
}

// Materialize writes every shipped file of a catalog service into its folder,
// overwriting what is there, and records the hashes in the manifest. Files a
// previous catalog shipped but this one does not are deleted when the user
// has not changed them. Local and extra files are not touched. Callers decide
// whether overwriting is allowed (state, backups).
func (s *Store) Materialize(name string) error {
	files, err := s.Catalog.Files(name)
	if err != nil {
		return err
	}
	dir := ServiceDir(s.Dir, name)
	hashes := make(map[string]string, len(files))
	for _, rel := range files {
		data, err := s.Catalog.ReadFile(name, rel)
		if err != nil {
			return err
		}
		if err := writeFileAtomic(filepath.Join(dir, filepath.FromSlash(rel)), data, 0644); err != nil {
			return err
		}
		hashes[rel] = catalog.HashBytes(data)
	}

	if old, ok := s.Manifest.Services[name]; ok {
		for rel, hash := range old.Files {
			if _, still := hashes[rel]; still {
				continue
			}
			if got, err := hashDiskFile(dir, rel); err == nil && got == hash {
				_ = os.Remove(filepath.Join(dir, filepath.FromSlash(rel)))
			}
		}
	}

	s.Manifest.Services[name] = ManifestEntry{Files: hashes}
	return nil
}

// Save writes the manifest atomically, after deleting the entries of
// dropped services (not in the catalog, no folder).
func (s *Store) Save() error {
	for name := range s.Manifest.Services {
		if !s.Catalog.Has(name) && !isDir(ServiceDir(s.Dir, name)) {
			delete(s.Manifest.Services, name)
		}
	}
	s.Manifest.Version = ManifestVersion
	s.Manifest.SdaVersion = s.SdaVersion
	data, err := json.MarshalIndent(s.Manifest, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(ManifestPath(s.Dir), append(data, '\n'), 0644)
}

// Install materializes a catalog service that has no folder (new or
// removed) and saves the manifest: the lazy install of `up`, `config edit`
// and `config reset <service>`. It returns false without writing anything
// when the service is already installed, and ErrUnknownService when the
// catalog does not have it.
func (s *Store) Install(name string) (bool, error) {
	st, err := s.State(name)
	if err != nil {
		return false, err
	}
	if st.Installed() {
		return false, nil
	}
	if st == StateDropped {
		return false, fmt.Errorf("%w '%s'", ErrUnknownService, name)
	}
	if err := s.Materialize(name); err != nil {
		return false, err
	}
	return true, s.Save()
}

// RequireInstalled returns nil for an installed service, a
// *NotInstalledError for a catalog-only one, ErrUnknownService otherwise.
func (s *Store) RequireInstalled(name string) error {
	st, err := s.State(name)
	if err != nil {
		return err
	}
	switch {
	case st.Installed():
		return nil
	case st == StateNew || st == StateRemoved:
		return &NotInstalledError{Name: name}
	default:
		return fmt.Errorf("%w '%s'", ErrUnknownService, name)
	}
}

// Initialize prepares the config directory of globalFile. On first run (no
// global file and no manifest) it materializes every catalog service, saves
// the manifest and writes the default global file last, silently: a first
// run that fails part-way leaves no global file, so the next run is a first
// run again. A missing global file next to an existing manifest is
// recreated from the default, nothing else. It reports whether this was the
// first run.
func Initialize(globalFile string, cat *catalog.Catalog, sdaVersion string) (bool, error) {
	dir := absDir(globalFile)
	_, err := os.Stat(globalFile)
	globalMissing := errors.Is(err, os.ErrNotExist)
	if err != nil && !globalMissing {
		return false, err
	}
	_, err = os.Stat(ManifestPath(dir))
	manifestMissing := errors.Is(err, os.ErrNotExist)
	if err != nil && !manifestMissing {
		return false, err
	}

	writeGlobal := func() error {
		if err := writeFileAtomic(globalFile, catalog.DefaultGlobal(), 0600); err != nil {
			return fmt.Errorf("Error writing config file: %v", err)
		}
		return nil
	}
	if !globalMissing || !manifestMissing {
		if globalMissing {
			return false, writeGlobal()
		}
		return false, nil
	}

	store, err := OpenStore(dir, cat, sdaVersion)
	if err != nil {
		return false, err
	}
	names, err := cat.List()
	if err != nil {
		return false, err
	}
	for _, name := range names {
		if isDir(ServiceDir(dir, name)) {
			// Never overwrite a folder that is already there. One equal to
			// the catalog (left by a first run that failed later) is
			// recorded, so upgrades see it as untouched.
			if err := store.adoptIfCurrent(name); err != nil {
				return false, err
			}
			continue
		}
		if err := store.Materialize(name); err != nil {
			return false, err
		}
	}
	if err := store.Save(); err != nil {
		return false, err
	}
	return true, writeGlobal()
}

// adoptIfCurrent records the catalog hashes of a service folder that has no
// manifest entry and equals the catalog file for file.
func (s *Store) adoptIfCurrent(name string) error {
	if _, ok := s.Manifest.Services[name]; ok {
		return nil
	}
	st, err := s.State(name)
	if err != nil || st != StateCurrent {
		return err
	}
	hashes, err := s.Catalog.Hash(name)
	if err != nil {
		return err
	}
	s.Manifest.Services[name] = ManifestEntry{Files: hashes}
	return nil
}

// BackupTimeFormat names backup folders: backups/20261205-142233/.
const BackupTimeFormat = "20060102-150405"

// Backup copies the folders of the given installed services (local and
// extra files included) to backups/<timestamp>/services/<name>/ and returns
// the backup directory. Services without a folder are skipped. A second
// backup within the same second gets a -2, -3, ... suffix.
func (s *Store) Backup(names []string, now time.Time) (string, error) {
	base := filepath.Join(s.Dir, BackupsDirName, now.Format(BackupTimeFormat))
	root := base
	for i := 2; ; i++ {
		_, err := os.Stat(root)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			// Not "exists" either (permissions, backups/ is a file, ...):
			// trying the next suffix would fail the same way forever.
			return "", fmt.Errorf("backup folder %s: %w", root, err)
		}
		root = fmt.Sprintf("%s-%d", base, i)
	}

	for _, name := range slices.Sorted(slices.Values(names)) {
		src := ServiceDir(s.Dir, name)
		if !isDir(src) {
			continue
		}
		if err := copyTree(src, filepath.Join(root, ServicesDirName, name)); err != nil {
			return "", fmt.Errorf("backing up %s: %v", name, err)
		}
	}
	if err := os.MkdirAll(root, 0755); err != nil {
		return "", err
	}
	return root, nil
}

// copyTree copies the regular files below src (a symlinked src is followed)
// to dst.
func copyTree(src, dst string) error {
	if resolved, err := filepath.EvalSymlinks(src); err == nil {
		src = resolved
	}
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
