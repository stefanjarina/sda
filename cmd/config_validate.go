package cmd

import (
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

// Docker container names and compose project names, see `docker create` and
// `docker compose -p`.
var (
	containerNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	projectNameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

type configIssue struct {
	Service string `json:"service,omitempty"`
	Message string `json:"message"`
}

func (i configIssue) String() string {
	if i.Service == "" {
		return i.Message
	}
	return fmt.Sprintf("service '%s': %s", i.Service, i.Message)
}

type validationReport struct {
	Path     string        `json:"path"`
	Valid    bool          `json:"valid"`
	Errors   []configIssue `json:"errors"`
	Warnings []configIssue `json:"warnings"`
}

func (r *validationReport) errorf(service, format string, args ...any) {
	r.Errors = append(r.Errors, configIssue{Service: service, Message: fmt.Sprintf(format, args...)})
}

func (r *validationReport) warnf(service, format string, args ...any) {
	r.Warnings = append(r.Warnings, configIssue{Service: service, Message: fmt.Sprintf(format, args...)})
}

func newConfigValidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate",
		Short: "Check the config file for errors",
		Long: `Check the config file for errors: YAML syntax, unknown keys, templates,
compose paths, duplicate service names, invalid ports, and host ports shared
by several services (a warning: those services cannot run at the same time).

Exits 1 when there are errors; warnings alone exit 0.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := os.Stat(cfgFile); errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("Config file not found: %s", cfgFile)
			}
			return reportValidation(validateConfigFile(cfgFile))
		},
	}
}

// reportValidation prints r and returns an error when it has errors.
func reportValidation(r validationReport) error {
	if utils.JSONMode() {
		utils.JSON(r)
		if !r.Valid {
			return errReported
		}
		return nil
	}

	for _, e := range r.Errors {
		fmt.Printf("error:   %s\n", e)
	}
	for _, w := range r.Warnings {
		fmt.Printf("warning: %s\n", w)
	}
	if !r.Valid {
		return fmt.Errorf("Config %s has %d error(s)", r.Path, len(r.Errors))
	}
	if len(r.Warnings) > 0 {
		fmt.Printf("Config %s is valid (%d warning(s))\n", r.Path, len(r.Warnings))
	} else {
		fmt.Printf("Config %s is valid\n", r.Path)
	}
	return nil
}

// validateConfigFile reads path and checks everything sda would trip over
// later, collecting all problems instead of stopping at the first.
func validateConfigFile(path string) (r validationReport) {
	r = validationReport{Path: path, Errors: []configIssue{}, Warnings: []configIssue{}}
	defer func() { r.Valid = len(r.Errors) == 0 }()

	data, err := os.ReadFile(path)
	if err != nil {
		r.errorf("", "cannot read file: %v", err)
		return r
	}
	cfg, unknown, err := parseConfig(data)
	if err != nil {
		r.errorf("", "%v", err)
		return r
	}
	for _, u := range unknown {
		r.warnf("", "unknown keys (typo?): %s", u)
	}
	validateConfig(&cfg, configDir(path), &r)
	return r
}

func validateConfig(cfg *config.Config, dir string, r *validationReport) {
	switch {
	case cfg.Prefix == "":
		r.errorf("", "prefix is empty")
	case !containerNameRe.MatchString(cfg.Prefix):
		r.errorf("", "prefix %q may only contain letters, digits, '_', '.' and '-' and must start with a letter or digit", cfg.Prefix)
	}
	if cfg.Network == "" {
		r.warnf("", "defaultNetwork is empty; create will need --network")
	}
	if len(cfg.Services) == 0 {
		r.warnf("", "no services defined")
	}

	type portOwner struct {
		service string
		mapping config.PortMapping
	}
	var ports []portOwner
	seen := map[string]bool{}

	for i := range cfg.Services {
		s := &cfg.Services[i]
		name := s.Name
		if name == "" {
			r.errorf("", "services[%d] has no name", i)
			continue
		}
		if seen[name] {
			r.errorf(name, "duplicate service name")
			continue
		}
		seen[name] = true

		if s.IsComposeService() {
			if !projectNameRe.MatchString(name) {
				r.errorf(name, "compose project names may only contain lowercase letters, digits, '_' and '-'")
			}
			if _, err := docker.ResolveComposePath(*s, dir); err != nil {
				r.errorf(name, "%v", err)
			}
			if s.Docker.ImageName != "" {
				r.warnf(name, "has both compose and docker.imageName; the docker section is ignored")
			}
			continue
		}

		if !containerNameRe.MatchString(name) {
			r.errorf(name, "name may only contain letters, digits, '_', '.' and '-' and must start with a letter or digit")
		}
		if s.Docker.ImageName == "" {
			r.errorf(name, "docker.imageName is empty (and no compose file is set)")
		}
		if err := docker.ValidateServiceTemplates(s); err != nil {
			r.errorf(name, "%s", strings.TrimPrefix(err.Error(), fmt.Sprintf("service %q: ", name)))
		}
		if s.HasCliConnect && s.CliConnectCommand == "" {
			r.warnf(name, "hasCliConnect is true but cliConnectCommand is empty")
		}
		if s.HasWebConnect && s.WebConnectUrl == "" {
			r.warnf(name, "hasWebConnect is true but webConnectUrl is empty")
		}
		for j, v := range s.Docker.Volumes {
			if v.Source == "" || v.Target == "" {
				r.errorf(name, "volumes[%d] needs both source and target", j)
			}
		}

		var own []config.PortMapping
		for j, m := range s.Docker.PortMappings {
			valid := true
			if m.Host < 1 || m.Host > 65535 {
				r.errorf(name, "portMappings[%d].host %d is not a port (1-65535)", j, m.Host)
				valid = false
			}
			if m.Container < 1 || m.Container > 65535 {
				r.errorf(name, "portMappings[%d].container %d is not a port (1-65535)", j, m.Container)
			}
			if m.HostIP != "" && net.ParseIP(m.HostIP) == nil {
				r.errorf(name, "portMappings[%d].hostIp %q is not an IP address", j, m.HostIP)
				valid = false
			}
			if !valid {
				continue
			}
			for _, o := range own {
				if docker.PortsOverlap(o, m) {
					r.errorf(name, "host port %d is mapped twice", m.Host)
				}
			}
			own = append(own, m)
		}

		for _, m := range own {
			ports = append(ports, portOwner{service: name, mapping: m})
		}
	}

	// Services that publish the same host port cannot run together. That is
	// common (mariadb and mysql both default to 3306), so it is a warning,
	// reported once per port.
	var order []int
	sharing := map[int][]string{}
	for i, a := range ports {
		for j, b := range ports {
			if i == j || a.service == b.service || !docker.PortsOverlap(a.mapping, b.mapping) {
				continue
			}
			port := a.mapping.Host
			if _, ok := sharing[port]; !ok {
				order = append(order, port)
			}
			if !slices.Contains(sharing[port], a.service) {
				sharing[port] = append(sharing[port], a.service)
			}
			break
		}
	}
	for _, port := range order {
		r.warnf("", "host port %d is used by %s; only one of them can run at a time", port, strings.Join(sharing[port], ", "))
	}
}
