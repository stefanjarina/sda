package utils

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestConfirmJSONModeRequiresYes(t *testing.T) {
	viper.Reset()
	defer viper.Reset()
	viper.Set("json", true)

	ok, err := Confirm("Stop all services (postgres)? (Y/n): ")
	if ok {
		t.Fatal("Confirm() must not answer yes in JSON mode")
	}
	if err == nil || !strings.Contains(err.Error(), "--json requires -y") {
		t.Fatalf("expected --json requires -y error, got %v", err)
	}
}

func TestAskYesNo(t *testing.T) {
	const question = "Remove service 'postgres'? (Y/n): "
	tests := []struct {
		name, input string
		want        bool
		wantOut     string
	}{
		{"enter accepts the default", "\n", true, question},
		{"enter with CRLF", "\r\n", true, question},
		{"y", "y\n", true, question},
		{"yes in any case, padded", " YES \r\n", true, question},
		{"n", "n\n", false, question},
		{"no", "No\n", false, question},
		{"unrecognized answer", "yep\n", false, question},
		{"end of input is not the default", "", false, question + "\n"},
		{"answer without a newline", "y", true, question + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			if got := askYesNo(strings.NewReader(tt.input), &out, question); got != tt.want {
				t.Errorf("askYesNo(%q) = %v, want %v", tt.input, got, tt.want)
			}
			if out.String() != tt.wantOut {
				t.Errorf("output = %q, want %q", out.String(), tt.wantOut)
			}
		})
	}
}
