package compose

import (
	"bufio"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Compose labels read from containers.
const (
	LabelProject = "com.docker.compose.project"
	LabelService = "com.docker.compose.service"
	LabelOneOff  = "com.docker.compose.oneoff"
)

// Stack states (spec 02 › Status model).
const (
	StateRunning    = "running"
	StatePartial    = "partial"
	StateStopped    = "stopped"
	StateCreated    = "created"
	StateNotCreated = "not created"
)

// psEntry is the subset of `docker ps --format json` sda reads.
type psEntry struct {
	ID         string `json:"ID"`
	Names      string `json:"Names"`
	Image      string `json:"Image"`
	Ports      string `json:"Ports"`
	Status     string `json:"Status"`
	State      string `json:"State"`
	Labels     string `json:"Labels"`
	CreatedAt  string `json:"CreatedAt"`
	RunningFor string `json:"RunningFor"`
}

// label returns the value of key from docker's comma-joined Labels column.
// Values of other labels may contain commas (config_files does), so a
// fragment only counts when it starts with "<key>=".
func (p psEntry) label(key string) string {
	for _, part := range strings.Split(p.Labels, ",") {
		if v, ok := strings.CutPrefix(part, key+"="); ok {
			return v
		}
	}
	return ""
}

// parsePs parses `docker ps --format json`: one object per line.
func parsePs(out string) ([]psEntry, error) {
	var entries []psEntry
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e psEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("parsing docker ps output: %w", err)
		}
		entries = append(entries, e)
	}
	return entries, sc.Err()
}

func (e *Engine) ps(filters ...string) ([]psEntry, error) {
	args := []string{"ps", "--no-trunc", "--format", "json"}
	for _, f := range filters {
		if f == "--all" {
			args = append(args, "--all")
			continue
		}
		args = append(args, "--filter", f)
	}
	out, err := e.capture(nil, args...)
	if err != nil {
		return nil, err
	}
	return parsePs(out)
}

// Container is one container of a stack, from `docker ps`.
type Container struct {
	ID     string
	Name   string
	Member string
	Image  string
	// State is docker's state: running, exited, created, dead, paused, ...
	State  string
	Status string
	// Ports is docker's Ports column ("0.0.0.0:5432->5432/tcp, ...").
	Ports string
}

// Stack is the status of one sda compose project.
type Stack struct {
	// Service is the sda service name (project name without "<prefix>-").
	Service string
	Project string
	// State is one of the State* constants.
	State      string
	Containers []Container
}

// Running counts running containers.
func (s *Stack) Running() int {
	n := 0
	for _, c := range s.Containers {
		if c.State == "running" {
			n++
		}
	}
	return n
}

// IsRunning reports whether --running selects the stack (running, partial).
func (s *Stack) IsRunning() bool {
	return s.State == StateRunning || s.State == StatePartial
}

// IsStopped reports whether --stopped selects the stack (stopped, created).
func (s *Stack) IsStopped() bool {
	return s.State == StateStopped || s.State == StateCreated
}

// Member returns the containers of one member.
func (s *Stack) Member(member string) []Container {
	var out []Container
	for _, c := range s.Containers {
		if c.Member == member {
			out = append(out, c)
		}
	}
	return out
}

// MemberRunning reports whether any container of member is running.
func (s *Stack) MemberRunning(member string) bool {
	for _, c := range s.Member(member) {
		if c.State == "running" {
			return true
		}
	}
	return false
}

// ContainerIDs maps container name to ID (to tell recreated members apart).
func (s *Stack) ContainerIDs() map[string]string {
	ids := map[string]string{}
	if s == nil {
		return ids
	}
	for _, c := range s.Containers {
		ids[c.Name] = c.ID
	}
	return ids
}

// aggregateState derives the stack state from its containers.
func aggregateState(containers []Container) string {
	if len(containers) == 0 {
		return StateNotCreated
	}
	running, created := 0, 0
	for _, c := range containers {
		switch c.State {
		case "running":
			running++
		case "created":
			created++
		}
	}
	switch {
	case running == len(containers):
		return StateRunning
	case running > 0:
		return StatePartial
	case created == len(containers):
		return StateCreated
	default:
		return StateStopped
	}
}

// Status returns every sda stack (project named "<prefix>-<service>") that has
// containers, keyed by service name, from one `docker ps` call. One-off
// containers (compose run) are ignored. Whether a stack's service is
// installed (or orphaned) is for the caller to decide.
func (e *Engine) Status() (map[string]*Stack, error) {
	entries, err := e.ps("--all", "label="+LabelProject)
	if err != nil {
		return nil, err
	}
	return e.groupStacks(entries), nil
}

func (e *Engine) groupStacks(entries []psEntry) map[string]*Stack {
	prefix := e.global.Prefix + "-"
	stacks := map[string]*Stack{}
	for _, entry := range entries {
		project := entry.label(LabelProject)
		service, ok := strings.CutPrefix(project, prefix)
		if !ok || service == "" || strings.EqualFold(entry.label(LabelOneOff), "true") {
			continue
		}
		st := stacks[service]
		if st == nil {
			st = &Stack{Service: service, Project: project}
			stacks[service] = st
		}
		st.Containers = append(st.Containers, Container{
			ID: entry.ID, Name: entry.Names, Member: entry.label(LabelService),
			Image: entry.Image, State: entry.State, Status: entry.Status, Ports: entry.Ports,
		})
	}
	for _, st := range stacks {
		slices.SortFunc(st.Containers, func(a, b Container) int { return strings.Compare(a.Name, b.Name) })
		st.State = aggregateState(st.Containers)
	}
	return stacks
}

// StackOf returns the status of one service: a Stack in state "not created"
// when it has no containers.
func (e *Engine) StackOf(service string) (*Stack, error) {
	project := e.ProjectName(service)
	entries, err := e.ps("--all", "label="+LabelProject+"="+project)
	if err != nil {
		return nil, err
	}
	if st, ok := e.groupStacks(entries)[service]; ok {
		return st, nil
	}
	return &Stack{Service: service, Project: project, State: StateNotCreated}, nil
}

// SortedServices returns the keys of a Status result, sorted.
func SortedServices(stacks map[string]*Stack) []string {
	return slices.Sorted(maps.Keys(stacks))
}

// Publisher is one published port of a compose ps container.
type Publisher struct {
	URL           string `json:"URL"`
	TargetPort    int    `json:"TargetPort"`
	PublishedPort int    `json:"PublishedPort"`
	Protocol      string `json:"Protocol"`
}

// ComposeContainer is one container from `docker compose ps --format json`.
type ComposeContainer struct {
	ID         string      `json:"ID"`
	Name       string      `json:"Name"`
	Service    string      `json:"Service"`
	State      string      `json:"State"`
	Health     string      `json:"Health"`
	Image      string      `json:"Image"`
	ExitCode   int         `json:"ExitCode"`
	Publishers []Publisher `json:"Publishers"`
}

// ParseComposePs parses `docker compose ps --format json` in both shapes:
// one object per line (Compose 2.21+) and a single JSON array (older).
func ParseComposePs(out string) ([]ComposeContainer, error) {
	out = strings.TrimSpace(out)
	if out == "" {
		return nil, nil
	}
	var containers []ComposeContainer
	if strings.HasPrefix(out, "[") {
		if err := json.Unmarshal([]byte(out), &containers); err != nil {
			return nil, fmt.Errorf("parsing docker compose ps output: %w", err)
		}
		return containers, nil
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var c ComposeContainer
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return nil, fmt.Errorf("parsing docker compose ps output: %w", err)
		}
		containers = append(containers, c)
	}
	return containers, nil
}

// Ps runs `compose ps --all --format json` (per-container detail for show,
// and the actual port bindings for templates).
func (e *Engine) Ps(p *Project) ([]ComposeContainer, error) {
	out, err := e.capture(p.Env(), p.Args("ps", "--all", "--format", "json")...)
	if err != nil {
		return nil, err
	}
	return ParseComposePs(out)
}

// PortMapping is one host binding of a container: HostIP:Host -> Container.
type PortMapping struct {
	HostIP    string `json:"hostIp"`
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Protocol  string `json:"protocol"`
}

// ParsePorts parses docker ps's Ports column ("0.0.0.0:5432->5432/tcp,
// [::]:5432->5432/tcp", ranges included). The IPv6 twin of an IPv4 wildcard
// binding is dropped, so each port is listed once. Unpublished ports
// ("5432/tcp") are skipped.
func ParsePorts(portsStr string) []PortMapping {
	var out []PortMapping
	seen := map[string]bool{}
	for _, entry := range strings.Split(portsStr, ",") {
		entry = strings.TrimSpace(entry)
		host, container, ok := strings.Cut(entry, "->")
		if !ok {
			continue
		}
		container, proto, _ := strings.Cut(container, "/")
		if proto == "" {
			proto = "tcp"
		}
		colon := strings.LastIndex(host, ":")
		if colon < 0 {
			continue
		}
		ip := strings.Trim(host[:colon], "[]")
		hlo, hhi, ok1 := portRange(host[colon+1:])
		clo, _, ok2 := portRange(container)
		if !ok1 || !ok2 {
			continue
		}
		for h := hlo; h <= hhi; h++ {
			c := clo + h - hlo
			key := fmt.Sprintf("%d/%d/%s", h, c, proto)
			if isWildcard(ip) {
				if seen[key] {
					continue
				}
				seen[key] = true
				ip = ""
			}
			out = append(out, PortMapping{HostIP: ip, Host: h, Container: c, Protocol: proto})
		}
	}
	return out
}

// Volumes lists the volumes of a compose project (label
// com.docker.compose.project), sorted: what `down --volumes` removes.
func (e *Engine) Volumes(project string) ([]string, error) {
	out, err := e.capture(nil, "volume", "ls", "--quiet", "--filter", "label="+LabelProject+"="+project)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	slices.Sort(names)
	return names, nil
}
