//go:build unix

package config

import (
	"syscall"
	"testing"
)

// mkfifo creates a named pipe: a non-regular file a backup must skip.
func mkfifo(t *testing.T, path string) {
	t.Helper()
	must(t, syscall.Mkfifo(path, 0644))
}
