package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"
)

// loadDefaultConfig parses the embedded defaultConfig.yaml the same way a
// first run does.
func loadDefaultConfig(t *testing.T) config.Config {
	t.Helper()
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(bytes.NewReader(defaultCfgFile)); err != nil {
		t.Fatalf("parse defaultConfig.yaml: %v", err)
	}
	var cfg config.Config
	if err := v.Unmarshal(&cfg); err != nil {
		t.Fatalf("unmarshal defaultConfig.yaml: %v", err)
	}
	return cfg
}

func TestDefaultConfigServices(t *testing.T) {
	cfg := loadDefaultConfig(t)
	if len(cfg.Services) == 0 {
		t.Fatal("defaultConfig.yaml has no services")
	}

	seen := map[string]bool{}
	for i := range cfg.Services {
		s := &cfg.Services[i]
		t.Run(s.Name, func(t *testing.T) {
			if s.Name == "" || s.OutputName == "" {
				t.Fatalf("name/outputName must be set: %+v", s)
			}
			if seen[s.Name] {
				t.Errorf("duplicate service name %q", s.Name)
			}
			seen[s.Name] = true

			if !s.IsComposeService() && (s.Docker.ImageName == "" || s.Version == "") {
				t.Errorf("docker service needs imageName and defaultVersion")
			}
			if err := docker.ValidateServiceTemplates(s); err != nil {
				t.Errorf("templates: %v", err)
			}
			if s.HasCliConnect != (s.CliConnectCommand != "") {
				t.Errorf("hasCliConnect=%v but cliConnectCommand=%q", s.HasCliConnect, s.CliConnectCommand)
			}
			if s.HasWebConnect != (s.WebConnectUrl != "") {
				t.Errorf("hasWebConnect=%v but webConnectUrl=%q", s.HasWebConnect, s.WebConnectUrl)
			}
			if s.Docker.IsPersistent != (len(s.Docker.Volumes) > 0) {
				t.Errorf("isPersistent=%v but %d volumes", s.Docker.IsPersistent, len(s.Docker.Volumes))
			}
			if !s.HasPassword && usesPassword(s) {
				t.Errorf("uses {{.PASSWORD}} but hasPassword is false")
			}
		})
	}
}

func usesPassword(s *config.V1Service) bool {
	fields := append([]string{s.CliConnectCommand}, s.Docker.EnvVars...)
	fields = append(fields, s.Docker.CustomAppCommands...)
	for _, f := range fields {
		if strings.Contains(f, "{{.PASSWORD}}") {
			return true
		}
	}
	return false
}
