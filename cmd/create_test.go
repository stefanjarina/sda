package cmd

import (
	"testing"

	"github.com/stefanjarina/sda/internal/config"
)

func TestParsePortMapping(t *testing.T) {
	valid := []struct {
		in   string
		want config.PortMapping
	}{
		{"5432:5432", config.PortMapping{Host: 5432, Container: 5432}},
		{"1:65535", config.PortMapping{Host: 1, Container: 65535}},
		{"127.0.0.1:15432:5432", config.PortMapping{HostIP: "127.0.0.1", Host: 15432, Container: 5432}},
		{"0.0.0.0:80:80", config.PortMapping{HostIP: "0.0.0.0", Host: 80, Container: 80}},
		{"[::1]:5432:5432", config.PortMapping{HostIP: "::1", Host: 5432, Container: 5432}},
	}
	for _, tt := range valid {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parsePortMapping(tt.in)
			if err != nil {
				t.Fatalf("parsePortMapping(%q) unexpected error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("parsePortMapping(%q) = %+v, want %+v", tt.in, got, tt.want)
			}
		})
	}

	invalid := []string{
		"",
		"5432",
		"0:5432",
		"5432:0",
		"65536:5432",
		"5432:70000",
		"-1:5432",
		"+80:80",
		"abc:80",
		"999.0.0.1:80:80",
		"localhost:80:80",
		"::1:80:80",
		"[127.0.0.1]:80:80",
		"[::1:80:80",
		"[::1]:80",
		"1.2.3.4:80:80:80",
	}
	for _, in := range invalid {
		t.Run("invalid/"+in, func(t *testing.T) {
			if got, err := parsePortMapping(in); err == nil {
				t.Errorf("parsePortMapping(%q) = %+v, want error", in, got)
			}
		})
	}
}
