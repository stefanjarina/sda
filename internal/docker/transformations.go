package docker

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"

	"github.com/stefanjarina/sda/internal/config"
)

func expandVolumeSource(source, containerName string) (string, error) {
	return replacePlaceholder(source, map[string]string{"NAME": containerName})
}

func (d *Api) GetNamedVolumesForService(service *config.V1Service) ([]string, error) {
	if service == nil {
		return nil, nil
	}
	var volumes []string
	for _, v := range service.Docker.Volumes {
		if !v.IsNamed {
			continue
		}
		name, err := expandVolumeSource(v.Source, d.containerName(service.Name))
		if err != nil {
			return nil, fmt.Errorf("service %q volume %q: %w", service.Name, v.Source, err)
		}
		volumes = append(volumes, name)
	}
	return volumes, nil
}

func (d *Api) getNameFromContainerName(containerName string) string {
	return strings.TrimPrefix(containerName, d.cfg.Prefix+"-")
}

func getVersionFromImageName(imageName string) string {
	lastColon := strings.LastIndex(imageName, ":")
	lastSlash := strings.LastIndex(imageName, "/")
	if lastColon > lastSlash {
		tag := imageName[lastColon+1:]
		if tag != "" {
			return tag
		}
	}
	return "latest"
}

// parsePorts converts docker CLI's Ports column (e.g.
// "0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp") into ["5432:5432"],
// deduplicating the IPv4/IPv6 rows Docker reports for the same published
// port and skipping ports that are exposed but not published (no "->").
func parsePorts(portsStr string) []string {
	// Non-nil so a container with no published ports marshals as [] not null.
	ports := []string{}
	seen := make(map[string]bool)

	for _, entry := range strings.Split(portsStr, ", ") {
		entry = strings.TrimSpace(entry)
		arrowIdx := strings.Index(entry, "->")
		if entry == "" || arrowIdx == -1 {
			continue
		}

		hostPart := entry[:arrowIdx]
		hostPort := hostPart[strings.LastIndex(hostPart, ":")+1:]

		containerPart := entry[arrowIdx+2:]
		if slashIdx := strings.Index(containerPart, "/"); slashIdx != -1 {
			containerPart = containerPart[:slashIdx]
		}

		mapping := fmt.Sprintf("%s:%s", hostPort, containerPart)
		if !seen[mapping] {
			seen[mapping] = true
			ports = append(ports, mapping)
		}
	}

	return ports
}

func replacePlaceholder(text string, obj any) (string, error) {
	templ, err := template.New("template").Option("missingkey=error").Parse(text)
	if err != nil {
		return "", fmt.Errorf("invalid template %q: %w", text, err)
	}
	var buf bytes.Buffer
	if err := templ.Execute(&buf, obj); err != nil {
		return "", fmt.Errorf("failed to render %q: %w", text, err)
	}
	return buf.String(), nil
}

// replacePassword renders {{.PASSWORD}} in text with an already-resolved
// password (see config.Service.ResolvePassword).
func replacePassword(text, password string) (string, error) {
	return replacePlaceholder(text, map[string]string{"PASSWORD": password})
}

// ValidateServiceTemplates checks env vars, volume sources, custom app
// commands, the CLI connect command and the connection string for parse
// errors and missing template keys. A docker service's connection string is
// rendered against its configured port mappings, so {{port N}} must name a
// published container port.
func ValidateServiceTemplates(service *config.V1Service) error {
	if service == nil {
		return nil
	}
	passwordKeys := map[string]string{"PASSWORD": "x"}
	nameKeys := map[string]string{"NAME": "x"}

	for i, env := range service.Docker.EnvVars {
		if env == "" {
			continue
		}
		if _, err := replacePlaceholder(env, passwordKeys); err != nil {
			return fmt.Errorf("service %q: envVars[%d]: %w", service.Name, i, err)
		}
	}
	for i, v := range service.Docker.Volumes {
		if v.Source == "" {
			continue
		}
		if _, err := replacePlaceholder(v.Source, nameKeys); err != nil {
			return fmt.Errorf("service %q: volumes[%d].source: %w", service.Name, i, err)
		}
	}
	for i, c := range service.Docker.CustomAppCommands {
		if c == "" {
			continue
		}
		if _, err := replacePlaceholder(c, passwordKeys); err != nil {
			return fmt.Errorf("service %q: customAppCommands[%d]: %w", service.Name, i, err)
		}
	}
	if service.CliConnectCommand != "" {
		if _, err := replacePlaceholder(service.CliConnectCommand, passwordKeys); err != nil {
			return fmt.Errorf("service %q: cliConnectCommand: %w", service.Name, err)
		}
	}
	if service.ConnectionString != "" {
		data := connectionData{PASSWORD: "x", HOST: "localhost", NAME: "x", ports: service.Docker.PortMappings}
		if len(data.ports) > 0 {
			data.primary = data.ports[0].Container
		}
		if _, err := renderConnectionString(service.ConnectionString, data); err != nil {
			return fmt.Errorf("service %q: connectionString: %w", service.Name, err)
		}
	}
	return nil
}
