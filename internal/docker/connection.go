package docker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/stefanjarina/sda/internal/config"
)

// connectionData is what a service's connectionString template is rendered
// with: {{.PASSWORD}}, {{.HOST}}, {{.NAME}}, {{.PORT}} and {{port N}}.
type connectionData struct {
	PASSWORD string
	// HOST is where published ports are reachable: localhost, or the host of
	// a tcp:// / ssh:// DOCKER_HOST.
	HOST string
	// NAME is the container name ({prefix}-{service}), reachable from other
	// containers on the same network.
	NAME  string
	ports []config.PortMapping
	// primary is the container port of the service's first configured
	// mapping; {{.PORT}} is the host port it is published on.
	primary int
}

// PORT is the host port of the service's first configured port mapping.
func (c connectionData) PORT() (int, error) {
	if len(c.ports) == 0 {
		return 0, fmt.Errorf("no published ports")
	}
	if c.primary != 0 {
		if p, err := c.port(c.primary); err == nil {
			return p, nil
		}
	}
	return c.ports[0].Host, nil
}

// port returns the host port that container port is published on.
func (c connectionData) port(container int) (int, error) {
	for _, m := range c.ports {
		if m.Container == container {
			return m.Host, nil
		}
	}
	return 0, fmt.Errorf("container port %d is not published", container)
}

func renderConnectionString(text string, data connectionData) (string, error) {
	templ, err := template.New("connectionString").
		Option("missingkey=error").
		Funcs(template.FuncMap{"port": data.port}).
		Parse(text)
	if err != nil {
		return "", fmt.Errorf("invalid template %q: %w", text, err)
	}
	var buf bytes.Buffer
	if err := templ.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to render %q: %w", text, err)
	}
	return buf.String(), nil
}

// ConnectionString renders service's connectionString template with an
// already-resolved password and the host port mappings the container is (or
// will be) published with. It returns "" when the service defines none.
func (d *Api) ConnectionString(service *config.V1Service, password string, ports []config.PortMapping) (string, error) {
	if service == nil || service.ConnectionString == "" {
		return "", nil
	}
	data := connectionData{
		PASSWORD: password,
		HOST:     dockerHostName(),
		NAME:     d.containerName(service.Name),
		ports:    ports,
	}
	if len(service.Docker.PortMappings) > 0 {
		data.primary = service.Docker.PortMappings[0].Container
	}
	s, err := renderConnectionString(service.ConnectionString, data)
	if err != nil {
		return "", fmt.Errorf("connectionString: %w", err)
	}
	return s, nil
}

// ServiceConnectionString renders the connection string of an existing
// service, using the ports its container was actually created with (so a
// `create --port` override is honoured, running or not). Compose services
// have no known ports: {{.PORT}} and {{port N}} fail for them.
func (d *Api) ServiceConnectionString(service *config.V1Service, cliPassword string) (string, error) {
	if service == nil || service.ConnectionString == "" {
		return "", nil
	}
	var ports []config.PortMapping
	if !service.IsComposeService() {
		var err error
		if ports, err = d.containerPortBindings(service.Name); err != nil {
			return "", err
		}
	}
	return d.ConnectionString(service, service.ResolvePassword(cliPassword, d.cfg.Password), ports)
}

// containerPortBindings reads the container's configured host port bindings
// (HostConfig.PortBindings), which unlike `docker ps` are known while the
// container is stopped.
func (d *Api) containerPortBindings(name string) ([]config.PortMapping, error) {
	out, err := d.capture("inspect", "--type", "container", "--format", "{{json .HostConfig.PortBindings}}", d.containerName(name))
	if err != nil {
		return nil, fmt.Errorf("failed to inspect container: %w", err)
	}
	return parsePortBindings(out)
}

// parsePortBindings parses HostConfig.PortBindings JSON, e.g.
// {"5432/tcp":[{"HostIp":"","HostPort":"5432"}]}, into mappings ordered by
// container port. Bindings without a fixed host port are skipped.
func parsePortBindings(raw string) ([]config.PortMapping, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, nil
	}
	var bindings map[string][]struct {
		HostIp   string
		HostPort string
	}
	if err := json.Unmarshal([]byte(raw), &bindings); err != nil {
		return nil, fmt.Errorf("failed to parse port bindings: %w", err)
	}
	var out []config.PortMapping
	for key, list := range bindings {
		portStr, proto, _ := strings.Cut(key, "/")
		if proto != "" && proto != "tcp" {
			continue
		}
		container, err := strconv.Atoi(portStr)
		if err != nil {
			continue
		}
		for _, b := range list {
			host, err := strconv.Atoi(b.HostPort)
			if err != nil || host == 0 {
				continue
			}
			out = append(out, config.PortMapping{HostIP: b.HostIp, Host: host, Container: container})
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Container < out[j].Container })
	return out, nil
}

// dockerHostName is the host published ports are reachable on: the host of
// a tcp:// or ssh:// DOCKER_HOST, otherwise localhost.
func dockerHostName() string {
	if dockerIsLocal() {
		return "localhost"
	}
	u, err := url.Parse(os.Getenv("DOCKER_HOST"))
	if err != nil || u.Hostname() == "" {
		return "localhost"
	}
	return u.Hostname()
}
