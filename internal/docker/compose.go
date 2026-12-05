package docker

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/stefanjarina/sda/internal/config"
)

// resolveComposePath resolves the compose file path
// - If path is absolute, use as-is
// - If path is relative, resolve it against configDir (falls back to ~/.config/sda)
// - If path is a directory, search for docker-compose.yaml or docker-compose.yml
// - If path is a file, use directly
func resolveComposePath(service config.V1Service, configDir string) (string, error) {
	composePath := service.Compose

	// Expand path relative to config directory if not absolute
	if !filepath.IsAbs(composePath) {
		if configDir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", fmt.Errorf("failed to get user home directory: %w", err)
			}
			configDir = filepath.Join(home, ".config", "sda")
		}
		composePath = filepath.Join(configDir, composePath)
	}

	// Check if path exists
	info, err := os.Stat(composePath)
	if os.IsNotExist(err) {
		return "", fmt.Errorf("compose path not found: %s", composePath)
	}
	if err != nil {
		return "", fmt.Errorf("failed to stat compose path: %w", err)
	}

	// If it's a directory, search for compose file
	if info.IsDir() {
		// Try docker-compose.yaml first
		yamlPath := filepath.Join(composePath, "docker-compose.yaml")
		if _, err := os.Stat(yamlPath); err == nil {
			composePath = yamlPath
		} else {
			// Try docker-compose.yml
			ymlPath := filepath.Join(composePath, "docker-compose.yml")
			if _, err := os.Stat(ymlPath); err == nil {
				composePath = ymlPath
			} else {
				return "", fmt.Errorf("no docker-compose.yaml or docker-compose.yml found in directory: %s", composePath)
			}
		}
	}

	// Validate folder name matches service name
	folderName := filepath.Base(filepath.Dir(composePath))
	if folderName != service.Name {
		return "", fmt.Errorf("folder name '%s' must match service name '%s'", folderName, service.Name)
	}

	return composePath, nil
}

// composeArgs returns the leading `docker compose` argv shared by every
// compose subcommand: the resolved compose file and the project name.
func (d *Api) composeArgs(service config.V1Service) ([]string, error) {
	if service.Compose == "" {
		return nil, fmt.Errorf("no compose file specified for service %s", service.Name)
	}

	composePath, err := resolveComposePath(service, d.cfg.Dir)
	if err != nil {
		return nil, err
	}

	return []string{"compose", "-f", composePath, "-p", service.Name}, nil
}

// ComposeUpOptions controls `docker compose up`.
type ComposeUpOptions struct {
	Build    bool
	Recreate bool
	// NoStart creates the stack's containers without starting them
	// (`docker compose create` instead of `up --detach`).
	NoStart bool
}

// ComposeUp creates and (unless opts.NoStart) starts a compose project
func (d *Api) ComposeUp(service config.V1Service, opts ComposeUpOptions) error {
	args, err := d.composeArgs(service)
	if err != nil {
		return err
	}

	return d.run(append(args, composeUpArgs(opts)...)...)
}

func composeUpArgs(opts ComposeUpOptions) []string {
	args := []string{"up", "--detach", "--remove-orphans"}
	if opts.NoStart {
		args = []string{"create", "--remove-orphans"}
	}
	if opts.Build {
		args = append(args, "--build")
	}
	if opts.Recreate {
		args = append(args, "--force-recreate")
	}
	return args
}

// ComposePull pulls the latest images of a compose project. Services that
// are built locally (have a build section) are skipped rather than failing.
func (d *Api) ComposePull(service config.V1Service) error {
	args, err := d.composeArgs(service)
	if err != nil {
		return err
	}

	return d.run(append(args, "pull", "--ignore-buildable")...)
}

// ComposeStart starts a compose project (similar to docker compose start)
func (d *Api) ComposeStart(service config.V1Service) error {
	args, err := d.composeArgs(service)
	if err != nil {
		return err
	}

	return d.run(append(args, "start")...)
}

// ComposeStop stops a compose project without removing it
func (d *Api) ComposeStop(service config.V1Service) error {
	args, err := d.composeArgs(service)
	if err != nil {
		return err
	}

	return d.run(append(args, "stop")...)
}

// ComposeDown stops and removes a compose project
func (d *Api) ComposeRestart(service config.V1Service) error {
	args, err := d.composeArgs(service)
	if err != nil {
		return err
	}

	return d.run(append(args, "restart")...)
}

func (d *Api) ComposeDown(service config.V1Service, removeVolumes bool) error {
	args, err := d.composeArgs(service)
	if err != nil {
		return err
	}

	args = append(args, "down", "--remove-orphans")
	if removeVolumes {
		args = append(args, "--volumes")
	}

	return d.run(args...)
}

// ComposeLogs shows logs from a compose project
func (d *Api) ComposeLogs(service config.V1Service, opts LogsOptions) error {
	args, err := d.composeArgs(service)
	if err != nil {
		return err
	}

	return d.run(append(args, composeLogsArgs(opts)...)...)
}

func composeLogsArgs(opts LogsOptions) []string {
	args := []string{"logs", "--tail", fmt.Sprintf("%d", opts.Tail)}
	if opts.Follow {
		args = append(args, "--follow")
	}
	if opts.Timestamps {
		args = append(args, "--timestamps")
	}
	return args
}

// ResolveComposePath resolves and validates a compose service's file the same
// way compose commands do (used by `sda config validate`).
func ResolveComposePath(service config.V1Service, configDir string) (string, error) {
	return resolveComposePath(service, configDir)
}
