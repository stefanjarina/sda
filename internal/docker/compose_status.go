package docker

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/stefanjarina/sda/internal/config"
)

// Normalized lifecycle states for a compose project, matching the `docker ps`
// status filters sda uses for containers ("running", "exited").
const (
	composeStateRunning    = "running"
	composeStateExited     = "exited"
	composeStateCreated    = "created"
	composeStateNotCreated = ""
)

// composeProject is the subset of `docker compose ls --format json` fields
// sda needs. Status looks like "running(2)" or "exited(1), running(1)".
type composeProject struct {
	Name        string `json:"Name"`
	Status      string `json:"Status"`
	ConfigFiles string `json:"ConfigFiles"`
}

// parseComposeLs decodes `docker compose ls --format json` output. Compose v2
// prints a single JSON array; newline-delimited objects are accepted as well.
func parseComposeLs(out string) ([]composeProject, error) {
	out = strings.TrimSpace(out)
	if out == "" || out == "null" {
		return nil, nil
	}

	if strings.HasPrefix(out, "[") {
		var projects []composeProject
		if err := json.Unmarshal([]byte(out), &projects); err != nil {
			return nil, fmt.Errorf("failed to parse docker compose ls output: %w", err)
		}
		return projects, nil
	}

	var projects []composeProject
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var p composeProject
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			return nil, fmt.Errorf("failed to parse docker compose ls output: %w", err)
		}
		projects = append(projects, p)
	}
	return projects, nil
}

// composeState collapses a compose project status such as
// "exited(1), running(2)" into a single state. A project with any container
// up counts as running; otherwise any exited/dead container makes it exited.
func composeState(status string) string {
	hasExited := false
	for _, part := range strings.Split(status, ",") {
		state := strings.TrimSpace(part)
		if i := strings.Index(state, "("); i >= 0 {
			state = state[:i]
		}
		switch strings.ToLower(state) {
		case "running", "restarting", "paused":
			return composeStateRunning
		case "exited", "dead":
			hasExited = true
		}
	}
	if hasExited {
		return composeStateExited
	}
	return composeStateCreated
}

// composeServiceInfo renders a configured compose service as a ServiceInfo.
// state is one of the composeState* constants.
func composeServiceInfo(service config.V1Service, state string) ServiceInfo {
	info := ServiceInfo{
		Name:    service.Name,
		Image:   "compose",
		Version: "n/a",
		Ports:   []string{},
		Compose: true,
	}

	switch state {
	case composeStateRunning:
		info.Status = "running"
		info.StatusIcon = "●"
	case composeStateExited:
		info.Status = "stopped"
		info.StatusIcon = "✗"
	case composeStateCreated:
		info.Status = "created"
		info.StatusIcon = "○"
	default:
		info.Status = "not created"
		info.StatusIcon = "○"
	}

	return info
}

// composeStates maps each configured compose service name to its current
// state, given the projects reported by `docker compose ls --all`. Services
// whose project does not exist are absent from the map.
func composeStates(services []config.V1Service, projects []composeProject) map[string]string {
	states := make(map[string]string)
	for _, svc := range services {
		if !svc.IsComposeService() {
			continue
		}
		for _, p := range projects {
			// Compose lowercases project names.
			if strings.EqualFold(p.Name, svc.Name) {
				states[svc.Name] = composeState(p.Status)
				break
			}
		}
	}
	return states
}

func (d *Api) hasComposeServices() bool {
	for _, svc := range d.cfg.Services {
		if svc.IsComposeService() {
			return true
		}
	}
	return false
}

// composeStatesFromDocker queries `docker compose ls` for the state of every
// configured compose service. It skips the call entirely when no compose
// services are configured, so users without the compose plugin are unaffected.
func (d *Api) composeStatesFromDocker() (map[string]string, error) {
	if !d.hasComposeServices() {
		return map[string]string{}, nil
	}

	out, err := d.capture("compose", "ls", "--all", "--format", "json")
	if err != nil {
		return nil, err
	}

	projects, err := parseComposeLs(out)
	if err != nil {
		return nil, err
	}

	return composeStates(d.cfg.Services, projects), nil
}

// filterComposeServices returns ServiceInfo entries for configured compose
// services whose project exists and, when status is non-empty, is in that
// state ("running" or "exited", mirroring `docker ps --filter status=`).
func filterComposeServices(services []config.V1Service, states map[string]string, status string) []ServiceInfo {
	var infos []ServiceInfo
	for _, svc := range services {
		if !svc.IsComposeService() {
			continue
		}
		state, ok := states[svc.Name]
		if !ok {
			continue
		}
		if status != "" && state != status {
			continue
		}
		infos = append(infos, composeServiceInfo(svc, state))
	}
	return infos
}

// ListCompose returns every configured compose service with its real state,
// including services whose project has not been created yet.
func (d *Api) ListCompose() ([]ServiceInfo, error) {
	states, err := d.composeStatesFromDocker()
	if err != nil {
		return nil, err
	}

	var infos []ServiceInfo
	for _, svc := range d.cfg.Services {
		if !svc.IsComposeService() {
			continue
		}
		infos = append(infos, composeServiceInfo(svc, states[svc.Name]))
	}
	return infos, nil
}

// ComposeStatus reports whether a compose service's project exists and, if
// so, whether any of its containers is running.
func (d *Api) ComposeStatus(service config.V1Service) (exists, running bool, err error) {
	states, err := d.composeStatesFromDocker()
	if err != nil {
		return false, false, err
	}
	state, ok := states[service.Name]
	return ok, state == composeStateRunning, nil
}
