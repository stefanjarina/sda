package compose

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Model is the subset of `docker compose config --format json` sda reads.
// The resolved model (interpolated) and the raw model (--no-interpolate)
// share this shape; unknown fields are ignored.
type Model struct {
	Name     string                  `json:"name"`
	Services map[string]ModelService `json:"services"`
	Networks map[string]ModelNetwork `json:"networks"`
}

// ModelService is one member.
type ModelService struct {
	Image string `json:"image"`
	// Build is non-nil when the member has a build: section.
	Build    json.RawMessage `json:"build"`
	Ports    []ModelPort     `json:"ports"`
	Networks json.RawMessage `json:"networks"`
}

// ModelNetwork is a top-level network.
type ModelNetwork struct {
	Name     string `json:"name"`
	External bool   `json:"external"`
}

// ModelPort is one ports: entry. The resolved model always uses the long
// form; the raw model keeps short-syntax strings ("${SDA_PORT_5432:-5432}:5432"),
// which UnmarshalJSON parses into the same fields.
type ModelPort struct {
	// Target is the container port or range ("5432", "8000-8002").
	Target string
	// Published is the host port, range or expression; "" when not published.
	Published string
	HostIP    string
	Protocol  string
}

func (p *ModelPort) UnmarshalJSON(data []byte) error {
	var short string
	if err := json.Unmarshal(data, &short); err == nil {
		parsed, err := ParseShortPort(short)
		if err != nil {
			return err
		}
		*p = parsed
		return nil
	}
	var long struct {
		Target    json.RawMessage `json:"target"`
		Published json.RawMessage `json:"published"`
		HostIP    string          `json:"host_ip"`
		Protocol  string          `json:"protocol"`
	}
	if err := json.Unmarshal(data, &long); err != nil {
		return err
	}
	*p = ModelPort{Target: rawScalar(long.Target), Published: rawScalar(long.Published), HostIP: long.HostIP, Protocol: long.Protocol}
	return nil
}

// rawScalar returns a JSON string or number as text ("" for null/absent).
func rawScalar(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// ParseShortPort parses the Compose short syntax [[IP:]HOST:]CONTAINER[/PROTO].
// Colons inside ${...} and an IPv6 address in brackets do not split.
func ParseShortPort(s string) (ModelPort, error) {
	spec, proto, _ := strings.Cut(s, "/")
	parts := splitOutside(spec, ':')
	p := ModelPort{Protocol: proto}
	switch len(parts) {
	case 1:
		p.Target = parts[0]
	case 2:
		p.Published, p.Target = parts[0], parts[1]
	case 3:
		p.HostIP, p.Published, p.Target = strings.Trim(parts[0], "[]"), parts[1], parts[2]
	default:
		return ModelPort{}, fmt.Errorf("invalid port %q", s)
	}
	if p.Protocol == "" {
		p.Protocol = "tcp"
	}
	return p, nil
}

// splitOutside splits s at sep, except inside ${...} and [...].
func splitOutside(s string, sep byte) []string {
	var parts []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '{', s[i] == '[':
			depth++
		case (s[i] == '}' || s[i] == ']') && depth > 0:
			depth--
		case s[i] == sep && depth == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// ParseModel decodes `docker compose config --format json` output.
func ParseModel(data []byte) (*Model, error) {
	var m Model
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parsing compose config: %w", err)
	}
	if m.Services == nil {
		m.Services = map[string]ModelService{}
	}
	return &m, nil
}

// MemberNames returns the members, sorted.
func (m *Model) MemberNames() []string {
	return slices.Sorted(maps.Keys(m.Services))
}

// ResolvedModel runs `config --format json`.
func (e *Engine) ResolvedModel(p *Project) (*Model, error) {
	out, err := e.capture(p.Env(), p.Args("config", "--format", "json")...)
	if err != nil {
		return nil, err
	}
	return ParseModel([]byte(out))
}

// RawModel runs `config --format json --no-interpolate`.
func (e *Engine) RawModel(p *Project) (*Model, error) {
	out, err := e.capture(p.Env(), p.Args("config", "--format", "json", "--no-interpolate")...)
	if err != nil {
		return nil, err
	}
	return ParseModel([]byte(out))
}

// ConfigYAML returns the merged, interpolated compose file (sda eject).
func (e *Engine) ConfigYAML(p *Project) (string, error) {
	return e.capture(p.Env(), p.Args("config")...)
}

// ValidateConfig runs `config --quiet` (config validate).
func (e *Engine) ValidateConfig(p *Project) error {
	_, err := e.capture(p.Env(), p.Args("config", "--quiet")...)
	return err
}

// PublishedPort is one host port a member publishes.
type PublishedPort struct {
	Member    string
	Container int
	Host      int
	HostIP    string
	Protocol  string
	// Var is the variable behind the host port ("" = not remappable).
	Var string
	// HostIPVar is the variable behind the host IP, if any.
	HostIPVar string
}

// Remappable reports whether the host port can be changed through a variable.
func (p PublishedPort) Remappable() bool {
	return p.Var != ""
}

var portVarRe = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(?::?-)[^${}]*)?\}$`)

// PortVariable returns the variable of a raw published-port expression:
// exactly one ${VAR}, ${VAR:-default} or ${VAR-default}. Literals, ranges,
// several variables and nested expressions are not remappable.
func PortVariable(expr string) (string, bool) {
	m := portVarRe.FindStringSubmatch(strings.TrimSpace(expr))
	if m == nil {
		return "", false
	}
	return m[1], true
}

// PublishedPorts lists the host ports of the resolved model, members sorted,
// each with the variable found in the raw model. Raw and resolved ports are
// matched per member by container port and protocol, in order (matching by
// list index breaks on ranges, which the resolved model expands). raw may be
// nil: nothing is remappable then.
func PublishedPorts(resolved, raw *Model) []PublishedPort {
	var out []PublishedPort
	for _, member := range resolved.MemberNames() {
		rawQueue := map[string][]ModelPort{}
		if raw != nil {
			for _, rp := range raw.Services[member].Ports {
				lo, hi, ok := portRange(rp.Target)
				if !ok {
					continue
				}
				for t := lo; t <= hi; t++ {
					key := portKey(t, rp.Protocol)
					rawQueue[key] = append(rawQueue[key], rp)
				}
			}
		}
		for _, rp := range resolved.Services[member].Ports {
			target, err := strconv.Atoi(rp.Target)
			if err != nil {
				continue
			}
			key := portKey(target, rp.Protocol)
			var rawPort *ModelPort
			if q := rawQueue[key]; len(q) > 0 {
				rawPort, rawQueue[key] = &q[0], q[1:]
			}
			lo, hi, ok := portRange(rp.Published)
			if !ok || rp.Published == "" {
				continue
			}
			// A raw entry with a target range was expanded by Compose: its
			// variable stands for the whole range, so no single port is
			// remappable through it.
			single := false
			if rawPort != nil {
				tLo, tHi, _ := portRange(rawPort.Target)
				single = lo == hi && tLo == tHi
			}
			for host := lo; host <= hi; host++ {
				pp := PublishedPort{Member: member, Container: target + host - lo, Host: host, HostIP: rp.HostIP, Protocol: protocol(rp.Protocol)}
				if single {
					pp.Var, _ = PortVariable(rawPort.Published)
					pp.HostIPVar, _ = PortVariable(rawPort.HostIP)
				}
				out = append(out, pp)
			}
		}
	}
	return out
}

func protocol(p string) string {
	if p == "" {
		return "tcp"
	}
	return p
}

func portKey(target int, proto string) string {
	return strconv.Itoa(target) + "/" + protocol(proto)
}

// portRange parses "5432" or "8000-8002".
func portRange(s string) (lo, hi int, ok bool) {
	first, last, isRange := strings.Cut(strings.TrimSpace(s), "-")
	lo, err := strconv.Atoi(first)
	if err != nil {
		return 0, 0, false
	}
	hi = lo
	if isRange {
		if hi, err = strconv.Atoi(last); err != nil || hi < lo {
			return 0, 0, false
		}
	}
	return lo, hi, true
}
