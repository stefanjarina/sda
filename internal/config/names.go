package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// MaxServiceNameLength keeps <prefix>-<name>-<member>-<n> readable. Docker has
// no hard limit here; this is a sanity bound.
const MaxServiceNameLength = 48

// ReservedServiceNames collide with `sda forward ls|rm`.
var ReservedServiceNames = []string{"ls", "rm"}

// ErrReservedName is wrapped by ValidateServiceName for reserved names, so
// callers can treat them differently (warning in discovery, error in validate).
var ErrReservedName = errors.New("reserved name")

// Compose project-name rules, so <prefix>-<name> is a valid project name.
var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Docker's own network name rule.
var networkRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]+$`)

// ValidateServiceName checks a service (folder) name.
func ValidateServiceName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("service name '%s' is invalid: use lower-case letters, digits, '_' and '-', starting with a letter or digit", name)
	}
	if len(name) > MaxServiceNameLength {
		return fmt.Errorf("service name '%s' is longer than %d characters", name, MaxServiceNameLength)
	}
	if slices.Contains(ReservedServiceNames, name) {
		return fmt.Errorf("service name '%s' is reserved (it collides with 'sda forward %s'): %w", name, name, ErrReservedName)
	}
	return nil
}

// ValidatePrefix checks the global project-name prefix.
func ValidatePrefix(prefix string) error {
	if !nameRe.MatchString(prefix) || strings.HasSuffix(prefix, "-") {
		return fmt.Errorf("prefix '%s' is invalid: use lower-case letters, digits, '_' and '-', starting with a letter or digit and not ending with '-'", prefix)
	}
	return nil
}

// ValidateNetworkName checks a Docker network name.
func ValidateNetworkName(name string) error {
	if !networkRe.MatchString(name) {
		return fmt.Errorf("network name '%s' is invalid: use letters, digits, '_', '.' and '-', at least 2 characters, starting with a letter or digit", name)
	}
	return nil
}
