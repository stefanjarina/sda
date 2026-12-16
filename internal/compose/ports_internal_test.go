package compose

import (
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"testing"
)

func TestIPsOverlap(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"", "10.0.0.1", true},
		{"0.0.0.0", "10.0.0.1", true},
		{"::", "10.0.0.1", true},
		{"10.0.0.1", "::", true},
		{"::1", "::1", true},
		{"::1", "0:0:0:0:0:0:0:1", true},
		{"::ffff:127.0.0.1", "127.0.0.1", true},
		{"::1", "127.0.0.1", false},
		{"fe80::1", "fe80::2", false},
		{"10.0.0.1", "10.0.0.2", false},
		// Unparsable addresses only overlap when spelled the same.
		{"localhost", "localhost", true},
		{"localhost", "127.0.0.1", false},
	}
	for _, tt := range tests {
		if got := ipsOverlap(tt.a, tt.b); got != tt.want {
			t.Errorf("ipsOverlap(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestIsAddrInUse(t *testing.T) {
	listenErr := func(errno syscall.Errno) error {
		return &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", errno)}
	}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"EADDRINUSE", listenErr(syscall.EADDRINUSE), true},
		{"WSAEADDRINUSE", listenErr(syscall.Errno(10048)), true},
		{"WSAEACCES", listenErr(syscall.Errno(10013)), true},
		{"wrapped", fmt.Errorf("probe: %w", listenErr(syscall.EADDRINUSE)), true},
		{"other errno", listenErr(syscall.EADDRNOTAVAIL), false},
		{"no errno", errors.New("address already in use"), false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		if got := isAddrInUse(tt.err); got != tt.want {
			t.Errorf("%s: isAddrInUse = %v, want %v", tt.name, got, tt.want)
		}
	}
}
