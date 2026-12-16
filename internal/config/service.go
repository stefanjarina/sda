package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Layout of the config directory.
const (
	ServicesDirName  = "services"
	BackupsDirName   = "backups"
	OverrideEnvName  = "override.env"
	ManifestFileName = "catalog.lock.json"
)

// ComposeFileNames are searched in this order in a service folder.
var ComposeFileNames = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

// OverrideFileNames are the local compose overrides, searched in this order.
var OverrideFileNames = []string{"compose.override.yaml", "compose.override.yml"}

// LocalFileNames are files sda or the user create that the catalog never
// ships: config diff ignores them, config reset keeps them.
var LocalFileNames = append([]string{OverrideEnvName}, OverrideFileNames...)

// IsLocalFile reports whether rel (slash-separated, relative to a service
// folder) is a local file.
func IsLocalFile(rel string) bool {
	return slices.Contains(LocalFileNames, rel)
}

// ServicesDir returns <configDir>/services.
func ServicesDir(configDir string) string {
	return filepath.Join(configDir, ServicesDirName)
}

// ServiceDir returns <configDir>/services/<name>.
func ServiceDir(configDir, name string) string {
	return filepath.Join(configDir, ServicesDirName, name)
}

// Service is one installed service: a folder in services/.
type Service struct {
	// Name is the folder name.
	Name string
	// Dir is the absolute service folder.
	Dir string
	// ComposeFile is the shipped compose file (compose.yaml, ...).
	ComposeFile string
	// OverrideFile is compose.override.yaml (or .yml), "" when absent.
	OverrideFile string
	// OverrideEnvFile is the path of override.env; the file may not exist.
	OverrideEnvFile string

	// Meta is sda.yaml with static defaults applied, or DefaultMeta when the
	// file is absent or broken. Member defaults need Meta.Resolve.
	Meta Meta
	// HasMeta reports whether sda.yaml exists.
	HasMeta bool
	// MetaUnknownKeys lists keys of sda.yaml Meta does not know.
	MetaUnknownKeys []string
	// MetaErr is set when sda.yaml cannot be read or parsed.
	MetaErr error
}

// WarningKind classifies a discovery warning.
type WarningKind int

const (
	// WarnInvalidName: the folder name breaks the naming rules.
	WarnInvalidName WarningKind = iota
	// WarnReservedName: the folder is called ls or rm. An error in config validate.
	WarnReservedName
	// WarnNoComposeFile: the folder has no compose file.
	WarnNoComposeFile
)

// Warning is a subdirectory of services/ that discovery skipped.
type Warning struct {
	Kind WarningKind
	// Name is the folder name.
	Name string
	// Path is the folder path.
	Path    string
	Message string
}

func (w Warning) String() string {
	return w.Message
}

// FindComposeFile returns the compose file of dir, "" when there is none.
func FindComposeFile(dir string) string {
	return findFile(dir, ComposeFileNames)
}

func findFile(dir string, names []string) string {
	for _, n := range names {
		p := filepath.Join(dir, n)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// Discover returns every installed service of configDir, sorted by name.
// Subdirectories of services/ with an invalid or reserved name or without a
// compose file are skipped and reported as warnings; hidden directories and
// plain files are skipped silently. Symlinks and junctions to directories
// are followed. A missing services/ directory means no services.
func Discover(configDir string) ([]Service, []Warning, error) {
	root := ServicesDir(configDir)
	entries, err := readServicesDir(root)
	if err != nil {
		return nil, nil, err
	}
	if len(entries) == 0 {
		return nil, nil, nil
	}

	var services []Service
	var warnings []Warning
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !isDir(filepath.Join(root, name)) {
			continue
		}
		dir := filepath.Join(root, name)
		if err := ValidateServiceName(name); err != nil {
			kind := WarnInvalidName
			if errors.Is(err, ErrReservedName) {
				kind = WarnReservedName
			}
			warnings = append(warnings, Warning{Kind: kind, Name: name, Path: dir, Message: fmt.Sprintf("%s: skipped, %v", dir, err)})
			continue
		}
		svc, ok := loadService(name, dir)
		if !ok {
			warnings = append(warnings, Warning{Kind: WarnNoComposeFile, Name: name, Path: dir,
				Message: fmt.Sprintf("%s: skipped, no compose file (%s)", dir, strings.Join(ComposeFileNames, ", "))})
			continue
		}
		services = append(services, svc)
	}
	return services, warnings, nil
}

// LoadService loads the installed service name of configDir. ok is false
// when the folder does not exist or has no compose file; the name is not
// validated.
func LoadService(configDir, name string) (svc Service, ok bool) {
	dir := ServiceDir(configDir, name)
	if !isDir(dir) {
		return Service{}, false
	}
	return loadService(name, dir)
}

func loadService(name, dir string) (Service, bool) {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	composeFile := FindComposeFile(dir)
	if composeFile == "" {
		return Service{}, false
	}
	svc := Service{
		Name:            name,
		Dir:             dir,
		ComposeFile:     composeFile,
		OverrideFile:    findFile(dir, OverrideFileNames),
		OverrideEnvFile: filepath.Join(dir, OverrideEnvName),
		Meta:            DefaultMeta(name),
	}

	data, err := os.ReadFile(filepath.Join(dir, MetaFileName))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		svc.HasMeta = true
		svc.MetaErr = err
	default:
		svc.HasMeta = true
		meta, unknown, err := ParseMeta(data, name)
		if err != nil {
			svc.MetaErr = fmt.Errorf("%s: %v", filepath.Join(dir, MetaFileName), err)
		} else {
			svc.Meta = meta
			svc.MetaUnknownKeys = unknown
		}
	}
	return svc, true
}

// isDir follows symlinks and junctions.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// readServicesDir reads root, returning nil, nil only when root does not exist.
// On Windows os.ReadDir on a regular file wraps os.ErrNotExist, so we verify
// with os.Stat before treating the error as a missing directory.
func readServicesDir(root string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(root)
	if err == nil {
		return entries, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Stat(root); errors.Is(statErr, os.ErrNotExist) {
			return nil, nil
		}
	}
	return nil, err
}
