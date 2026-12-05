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
