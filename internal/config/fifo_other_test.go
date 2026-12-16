//go:build !unix

package config

import "testing"

// mkfifo is a no-op where named pipes cannot be created in the filesystem.
func mkfifo(t *testing.T, path string) {}
