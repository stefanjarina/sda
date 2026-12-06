package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// GlobalFileName is the global settings file in the config directory.
const GlobalFileName = "sda.yaml"

// Port conflict strategies for host ports that are already taken.
const (
	PortConflictFail      = "fail"
	PortConflictIncrement = "increment"
	PortConflictRandom    = "random"
)

// PortConflictStrategies lists the valid portConflict values.
var PortConflictStrategies = []string{PortConflictFail, PortConflictIncrement, PortConflictRandom}

// Global is the global sda.yaml.
type Global struct {
	Prefix       string `mapstructure:"prefix"`
	Network      string `mapstructure:"defaultNetwork"`
	Password     string `mapstructure:"defaultPassword"`
	PortConflict string `mapstructure:"portConflict"`

	// Dir is the config directory: the directory of the global file. Every
	// other path (services/, catalog.lock.json, backups/) resolves against it.
	Dir string `mapstructure:"-"`
}

// DefaultGlobal returns the values a missing key takes.
func DefaultGlobal() Global {
	return Global{
		Prefix:       "sda",
		Network:      "simple-docker-apps",
		Password:     "Start123++",
		PortConflict: PortConflictIncrement,
	}
}

// ParseGlobal decodes a global sda.yaml. Missing keys take their defaults.
// The second result lists unknown keys (typos, or v1 keys such as services).
func ParseGlobal(data []byte) (Global, []string, error) {
	g := DefaultGlobal()
	unknown, err := decodeYAML(data, &g)
	if err != nil {
		return Global{}, nil, err
	}
	return g, unknown, nil
}

// LoadGlobal reads and parses the global file at path and sets Dir to its
// absolute directory.
func LoadGlobal(path string) (Global, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Global{}, nil, err
	}
	g, unknown, err := ParseGlobal(data)
	if err != nil {
		return Global{}, nil, fmt.Errorf("%s: %v", path, err)
	}
	g.Dir = absDir(path)
	return g, unknown, nil
}

// Validate returns every rule the values break.
func (g Global) Validate() error {
	var errs []error
	if err := ValidatePrefix(g.Prefix); err != nil {
		errs = append(errs, err)
	}
	if err := ValidateNetworkName(g.Network); err != nil {
		errs = append(errs, fmt.Errorf("defaultNetwork: %w", err))
	}
	if !slices.Contains(PortConflictStrategies, g.PortConflict) {
		errs = append(errs, fmt.Errorf("portConflict '%s' is invalid: use one of %v", g.PortConflict, PortConflictStrategies))
	}
	return errors.Join(errs...)
}

func absDir(file string) string {
	dir := filepath.Dir(file)
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}
