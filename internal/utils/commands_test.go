package utils

import (
	"reflect"
	"testing"
)

func TestOpenURLCommand(t *testing.T) {
	const url = "http://localhost:8080/path?a=1&b=2"

	tests := []struct {
		name     string
		goos     string
		wsl      bool
		wantCmd  string
		wantArgs []string
	}{
		{"windows", "windows", false, "cmd", []string{"/c", "start", "", url}},
		{"windows ignores wsl", "windows", true, "cmd", []string{"/c", "start", "", url}},
		{"darwin", "darwin", false, "open", []string{url}},
		{"darwin ignores wsl", "darwin", true, "open", []string{url}},
		{"linux", "linux", false, "xdg-open", []string{url}},
		{"wsl", "linux", true, "cmd.exe", []string{"/c", "start", "", url}},
		{"freebsd", "freebsd", false, "xdg-open", []string{url}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, args := openURLCommand(tt.goos, tt.wsl, url)
			if cmd != tt.wantCmd {
				t.Errorf("cmd = %q, want %q", cmd, tt.wantCmd)
			}
			if !reflect.DeepEqual(args, tt.wantArgs) {
				t.Errorf("args = %q, want %q", args, tt.wantArgs)
			}
		})
	}
}
