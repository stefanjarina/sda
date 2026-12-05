package compose

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"text/template"

	"github.com/stefanjarina/sda/internal/config"
)

// PortBinding is a host port a member's container port is published on.
type PortBinding struct {
	Member    string
	Container int
	Host      int
	HostIP    string
}

// BindingsFromPorts uses the ports a stack is about to publish (up, and the
// fallback for stacks that are not created yet).
func BindingsFromPorts(ports []PublishedPort) []PortBinding {
	var out []PortBinding
	for _, pp := range ports {
		if pp.Protocol == "tcp" {
			out = append(out, PortBinding{Member: pp.Member, Container: pp.Container, Host: pp.Host, HostIP: pp.HostIP})
		}
	}
	return out
}

// BindingsFromPs uses the actual bindings of the stack's containers (show,
// url, connect --web).
func BindingsFromPs(containers []ComposeContainer) []PortBinding {
	var out []PortBinding
	for _, c := range containers {
		for _, pub := range c.Publishers {
			if pub.PublishedPort == 0 || (pub.Protocol != "" && pub.Protocol != "tcp") {
				continue
			}
			out = append(out, PortBinding{Member: c.Service, Container: pub.TargetPort, Host: pub.PublishedPort, HostIP: pub.URL})
		}
	}
	return out
}

// RenderContext is what a connect / endpoint template is rendered with.
type RenderContext struct {
	Project *Project
	// Member is the template's member ({{.NAME}}, {{port N}}); "" = primary.
	Member string
	// Password overrides the resolved SDA_PASSWORD (show -p, url -p).
	Password string
	// Host overrides {{.HOST}}; "" = localhost or the DOCKER_HOST host.
	Host     string
	Bindings []PortBinding
}

// templateData is the dot of a template.
type templateData struct {
	PASSWORD string
	HOST     string
	NAME     string
}

// Render renders a connect[].cli / connect[].web / endpoints[].url template:
// {{.PASSWORD}}, {{.HOST}}, {{.NAME}} (the member's shared-network alias),
// {{port N}}, {{port "member" N}} (entry members only) and {{env "VAR"}}.
func Render(text string, ctx RenderContext) (string, error) {
	p := ctx.Project
	member := ctx.Member
	if member == "" {
		member = p.Meta.Primary
	}
	data := templateData{PASSWORD: ctx.Password, HOST: ctx.Host, NAME: p.Alias(member)}
	if data.PASSWORD == "" {
		data.PASSWORD = p.Password()
	}
	if data.HOST == "" {
		data.HOST = DockerHostName()
	}
	funcs := template.FuncMap{
		"port": func(args ...any) (int, error) { return lookupPort(p, ctx.Bindings, member, args) },
		"env": func(key string) (string, error) {
			if v, ok := p.Lookup(key); ok {
				return v, nil
			}
			return "", fmt.Errorf("variable %s is not set", key)
		},
	}
	t, err := template.New("sda").Option("missingkey=error").Funcs(funcs).Parse(text)
	if err != nil {
		return "", fmt.Errorf("invalid template %q: %w", text, err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to render %q: %w", text, err)
	}
	return buf.String(), nil
}

// ParseTemplate checks a template's syntax without rendering it.
func ParseTemplate(text string) error {
	stub := template.FuncMap{"port": func(...any) (int, error) { return 0, nil }, "env": func(string) (string, error) { return "", nil }}
	if _, err := template.New("sda").Funcs(stub).Parse(text); err != nil {
		return fmt.Errorf("invalid template %q: %w", text, err)
	}
	return nil
}

func lookupPort(p *Project, bindings []PortBinding, member string, args []any) (int, error) {
	var container int
	switch len(args) {
	case 1:
		n, ok := args[0].(int)
		if !ok {
			return 0, fmt.Errorf("port: want a container port number, got %v", args[0])
		}
		container = n
	case 2:
		m, ok1 := args[0].(string)
		n, ok2 := args[1].(int)
		if !ok1 || !ok2 {
			return 0, fmt.Errorf(`port: want "member" N, got %v %v`, args[0], args[1])
		}
		member, container = m, n
	default:
		return 0, fmt.Errorf(`port: want N or "member" N`)
	}
	if !p.Meta.IsEntry(member) {
		return 0, fmt.Errorf("port: %s is an internal member and publishes no ports (add it to entry in %s)", member, config.MetaFileName)
	}
	best := -1
	for i, b := range bindings {
		if b.Member != member || b.Container != container {
			continue
		}
		if best < 0 || (isIPv6(bindings[best].HostIP) && !isIPv6(b.HostIP)) {
			best = i
		}
	}
	if best < 0 {
		return 0, fmt.Errorf("port: container port %d of %s is not published", container, member)
	}
	return bindings[best].Host, nil
}

func isIPv6(ip string) bool {
	parsed := net.ParseIP(strings.Trim(ip, "[]"))
	return parsed != nil && parsed.To4() == nil
}

// DockerHostName is where published ports are reachable: the host of a
// tcp:// or ssh:// DOCKER_HOST, otherwise localhost.
func DockerHostName() string {
	if dockerIsLocal() {
		return "localhost"
	}
	u, err := url.Parse(os.Getenv("DOCKER_HOST"))
	if err != nil || u.Hostname() == "" {
		return "localhost"
	}
	return u.Hostname()
}

// RenderedEndpoint is an endpoint with its URL rendered.
type RenderedEndpoint struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// RenderEndpoints renders every endpoint; the first failure is returned
// together with the endpoints rendered so far.
func RenderEndpoints(p *Project, bindings []PortBinding, password string) ([]RenderedEndpoint, error) {
	var out []RenderedEndpoint
	for _, ep := range p.Meta.Endpoints {
		u, err := Render(ep.URL, RenderContext{Project: p, Member: ep.Member, Password: password, Bindings: bindings})
		if err != nil {
			return out, fmt.Errorf("endpoint %s: %w", ep.Name, err)
		}
		out = append(out, RenderedEndpoint{Name: ep.Name, URL: u})
	}
	return out, nil
}

// UsesPassword reports whether the service uses SDA_PASSWORD: its compose
// files or any of its templates reference it (replaces v1 hasPassword).
func UsesPassword(svc config.Service, meta config.Meta) bool {
	for _, f := range []string{svc.ComposeFile, svc.OverrideFile} {
		if f == "" {
			continue
		}
		if data, err := os.ReadFile(f); err == nil && bytes.Contains(data, []byte(VarPassword)) {
			return true
		}
	}
	uses := func(t string) bool { return strings.Contains(t, ".PASSWORD") || strings.Contains(t, VarPassword) }
	for _, c := range meta.Connect {
		if uses(c.CLI) || uses(c.Web) {
			return true
		}
	}
	for _, ep := range meta.Endpoints {
		if uses(ep.URL) {
			return true
		}
	}
	return false
}
