package compose

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/stefanjarina/sda/internal/config"
)

// maxIncrement bounds the increment strategy: port+1 .. port+100.
const maxIncrement = 100

// PortConflict is a published port something else already holds.
type PortConflict struct {
	Port PublishedPort
	// Service is the sda service holding the port, when it is one.
	Service string
	// Container holds the port; "" when a non-docker process does.
	Container string
}

func (c PortConflict) String() string {
	port := hostAddr(c.Port.HostIP, c.Port.Host)
	switch {
	case c.Service != "":
		return fmt.Sprintf("port %s is used by sda service %s", port, c.Service)
	case c.Container != "":
		return fmt.Sprintf("port %s is used by container %s", port, c.Container)
	default:
		return fmt.Sprintf("port %s is used by a process on the host", port)
	}
}

// PortConflictError lists the clashes that stop a command.
type PortConflictError struct {
	Conflicts []PortConflict
	// Hint is the suggested fix.
	Hint string
}

func (e *PortConflictError) Error() string {
	parts := make([]string, len(e.Conflicts))
	for i, c := range e.Conflicts {
		parts[i] = c.String()
	}
	msg := strings.Join(parts, "; ")
	if e.Hint != "" {
		msg += ". " + e.Hint
	}
	return msg
}

// Remap is a port moved by a conflict strategy.
type Remap struct {
	Member    string
	Container int
	From, To  int
	Var       string
}

func (r Remap) String() string {
	return fmt.Sprintf("Port %d is in use, publishing %s on %d instead", r.From, r.Member, r.To)
}

// usedPort is a host binding of a running container.
type usedPort struct {
	ip        string
	port      int
	container string
	project   string
}

// portUsage is one snapshot of the host ports running containers hold.
type portUsage struct {
	engine *Engine
	// project is excluded: a stack never clashes with itself.
	project string
	others  []usedPort
	self    []usedPort
}

func (e *Engine) portUsage(project string) (*portUsage, error) {
	entries, err := e.ps("status=running")
	if err != nil {
		return nil, fmt.Errorf("failed to list running containers: %w", err)
	}
	u := &portUsage{engine: e, project: project}
	for _, entry := range entries {
		owner := entry.label(LabelProject)
		for _, p := range parsePublishedPorts(entry.Ports) {
			up := usedPort{ip: p.ip, port: p.port, container: entry.Names, project: owner}
			if project != "" && owner == project {
				u.self = append(u.self, up)
			} else {
				u.others = append(u.others, up)
			}
		}
	}
	return u, nil
}

// conflict reports what holds ip:port, if anything.
func (u *portUsage) conflict(pp PublishedPort) (PortConflict, bool) {
	for _, o := range u.others {
		if o.port == pp.Host && ipsOverlap(o.ip, pp.HostIP) {
			c := PortConflict{Port: pp, Container: o.container}
			if svc, ok := strings.CutPrefix(o.project, u.engine.global.Prefix+"-"); ok && o.project != "" {
				c.Service = svc
			}
			return c, true
		}
	}
	for _, s := range u.self {
		if s.port == pp.Host && ipsOverlap(s.ip, pp.HostIP) {
			return PortConflict{}, false // our own container holds it
		}
	}
	if probe := u.engine.HostPortInUse; probe != nil && probe(pp.HostIP, pp.Host) {
		return PortConflict{Port: pp}, true
	}
	return PortConflict{}, false
}

// CheckPortConflicts reports the published ports already held by a running
// container of another project or, when docker is local, by a host process.
func (e *Engine) CheckPortConflicts(project string, ports []PublishedPort) ([]PortConflict, error) {
	ports = tcpOnly(ports)
	if len(ports) == 0 {
		return nil, nil
	}
	u, err := e.portUsage(project)
	if err != nil {
		return nil, err
	}
	var conflicts []PortConflict
	for _, pp := range ports {
		if c, clash := u.conflict(pp); clash {
			conflicts = append(conflicts, c)
		}
	}
	return conflicts, nil
}

// ResolvePorts queries the raw and resolved model, checks the published ports
// and applies the strategy (config.PortConflict*) to clashes. Remapped ports
// are persisted to override.env and the model is resolved again; the
// returned ports are the ones the stack will publish.
func (e *Engine) ResolvePorts(p *Project, strategy string) ([]PublishedPort, []Remap, error) {
	resolved, err := e.ResolvedModel(p)
	if err != nil {
		return nil, nil, err
	}
	raw, err := e.RawModel(p)
	if err != nil {
		return nil, nil, err
	}
	ports := PublishedPorts(resolved, raw)

	remaps, err := e.resolveConflicts(p, ports, strategy)
	if err != nil || len(remaps) == 0 {
		return ports, nil, err
	}
	if resolved, err = e.ResolvedModel(p); err != nil {
		return nil, nil, err
	}
	return PublishedPorts(resolved, raw), remaps, nil
}

func (e *Engine) resolveConflicts(p *Project, ports []PublishedPort, strategy string) ([]Remap, error) {
	tcp := tcpOnly(ports)
	if len(tcp) == 0 {
		return nil, nil
	}
	u, err := e.portUsage(p.Name)
	if err != nil {
		return nil, err
	}
	var conflicts []PortConflict
	for _, pp := range tcp {
		if c, clash := u.conflict(pp); clash {
			conflicts = append(conflicts, c)
		}
	}
	if len(conflicts) == 0 {
		return nil, nil
	}

	var fixed []PortConflict
	for _, c := range conflicts {
		if !c.Port.Remappable() {
			fixed = append(fixed, c)
		}
	}
	if len(fixed) > 0 {
		// Nothing is remapped then, so every clash is reported; the hint
		// is about the fixed port, which no strategy can move.
		c := fixed[0]
		return nil, &PortConflictError{Conflicts: conflicts, Hint: fmt.Sprintf(
			"%s publishes it as a fixed port; publish it through a variable, e.g. \"${SDA_PORT_%d:-%d}:%d\"",
			c.Port.Member, c.Port.Container, c.Port.Host, c.Port.Container)}
	}

	if strategy == config.PortConflictRandom && !e.DockerIsLocal() {
		strategy = config.PortConflictIncrement
	}
	if strategy != config.PortConflictIncrement && strategy != config.PortConflictRandom {
		c := conflicts[0]
		file := filepath.Join(e.global.Dir, config.GlobalFileName)
		if p.Meta.PortConflict != "" {
			file = filepath.Join(p.Service.Dir, config.MetaFileName)
		}
		return nil, &PortConflictError{Conflicts: conflicts, Hint: fmt.Sprintf(
			"Use --port %d:%d, or set portConflict: increment in %s",
			c.Port.Host+1, c.Port.Container, file)}
	}

	claimed := map[int]bool{}
	for _, pp := range tcp {
		claimed[pp.Host] = true
	}
	var remaps []Remap
	vars := map[string]string{}
	for _, c := range conflicts {
		to, err := e.pickPort(u, c.Port, strategy, claimed)
		if err != nil {
			return nil, err
		}
		claimed[to] = true
		vars[c.Port.Var] = strconv.Itoa(to)
		remaps = append(remaps, Remap{Member: c.Port.Member, Container: c.Port.Container, From: c.Port.Host, To: to, Var: c.Port.Var})
	}
	if err := p.persist(vars); err != nil {
		return nil, err
	}
	return remaps, nil
}

// pickPort finds a free host port for pp.
func (e *Engine) pickPort(u *portUsage, pp PublishedPort, strategy string, claimed map[int]bool) (int, error) {
	free := func(port int) bool {
		if port < 1 || port > 65535 || claimed[port] {
			return false
		}
		candidate := pp
		candidate.Host = port
		_, clash := u.conflict(candidate)
		return !clash
	}
	if strategy == config.PortConflictRandom && e.FreePort != nil {
		for range 20 {
			port, err := e.FreePort()
			if err != nil {
				return 0, err
			}
			if free(port) {
				return port, nil
			}
		}
	}
	for port := pp.Host + 1; port <= pp.Host+maxIncrement; port++ {
		if free(port) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free host port for %s:%d in %d-%d", pp.Member, pp.Container, pp.Host+1, pp.Host+maxIncrement)
}

// persist writes vars to override.env and applies them to the project, so
// the next compose call (and the next command) sees them.
func (p *Project) persist(vars map[string]string) error {
	if len(vars) == 0 {
		return nil
	}
	if err := config.UpdateEnvFile(p.Service.OverrideEnvFile, vars); err != nil {
		return err
	}
	p.SetVars(vars)
	return nil
}

// SetVars sets variables for this project's later compose calls (in memory).
func (p *Project) SetVars(vars map[string]string) {
	for k, v := range vars {
		p.Vars[k] = v
	}
	p.env = mergeEnv(p.env, vars)
}

// Persist writes vars to override.env and applies them (up's flags).
func (p *Project) Persist(vars map[string]string) error {
	return p.persist(vars)
}

func tcpOnly(ports []PublishedPort) []PublishedPort {
	var out []PublishedPort
	for _, pp := range ports {
		if pp.Protocol == "tcp" {
			out = append(out, pp)
		}
	}
	return out
}

// PortRequest is one `up --port [IP:]HOST:CONTAINER[@member]`.
type PortRequest struct {
	HostIP    string
	Host      int
	Container int
	Member    string
}

// ParsePortFlag parses [IP:]HOST:CONTAINER[@member]; an IPv6 IP is bracketed.
func ParsePortFlag(s string) (PortRequest, error) {
	invalid := fmt.Errorf("invalid --port %q: use [IP:]HOST:CONTAINER[@member], e.g. 5433:5432 or 127.0.0.1:5433:5432@db", s)
	var r PortRequest
	spec := s
	if at := strings.LastIndex(s, "@"); at >= 0 {
		spec, r.Member = s[:at], s[at+1:]
		if r.Member == "" {
			return PortRequest{}, invalid
		}
	}
	if strings.HasPrefix(spec, "[") {
		end := strings.Index(spec, "]:")
		if end < 0 {
			return PortRequest{}, invalid
		}
		r.HostIP, spec = spec[1:end], spec[end+2:]
		if net.ParseIP(r.HostIP) == nil {
			return PortRequest{}, invalid
		}
	}
	parts := strings.Split(spec, ":")
	switch {
	case len(parts) == 3 && r.HostIP == "":
		r.HostIP = parts[0]
		if net.ParseIP(r.HostIP) == nil {
			return PortRequest{}, invalid
		}
		parts = parts[1:]
	case len(parts) != 2:
		return PortRequest{}, invalid
	}
	var err error
	if r.Host, err = parsePortNumber(parts[0]); err != nil {
		return PortRequest{}, invalid
	}
	if r.Container, err = parsePortNumber(parts[1]); err != nil {
		return PortRequest{}, invalid
	}
	return r, nil
}

func parsePortNumber(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("port %q out of range 1-65535", s)
	}
	return n, nil
}

// PortRequestVars maps --port requests to the variables to persist, using
// the ports PublishedPorts found. The member defaults to the primary; when
// no member is given and the primary does not publish the container port,
// the unique member that does is used.
func PortRequestVars(p *Project, ports []PublishedPort, reqs []PortRequest) (map[string]string, error) {
	vars := map[string]string{}
	for _, r := range reqs {
		pp, err := findPublished(p, ports, r)
		if err != nil {
			return nil, err
		}
		if !pp.Remappable() {
			return nil, fmt.Errorf("--port %d:%d: %s publishes %d as a fixed port; publish it through a variable (e.g. \"${SDA_PORT_%d:-%d}:%d\") or change it in compose.override.yaml",
				r.Host, r.Container, pp.Member, r.Container, r.Container, pp.Host, r.Container)
		}
		vars[pp.Var] = strconv.Itoa(r.Host)
		if r.HostIP != "" {
			if pp.HostIPVar == "" {
				return nil, fmt.Errorf("--port %s:%d:%d: %s does not take its host IP from a variable; bind it to %s in compose.override.yaml",
					r.HostIP, r.Host, r.Container, pp.Member, r.HostIP)
			}
			vars[pp.HostIPVar] = r.HostIP
		}
	}
	return vars, nil
}

func findPublished(p *Project, ports []PublishedPort, r PortRequest) (PublishedPort, error) {
	on := func(member string) (PublishedPort, bool) {
		for _, pp := range ports {
			if pp.Member == member && pp.Container == r.Container {
				return pp, true
			}
		}
		return PublishedPort{}, false
	}
	if r.Member != "" {
		if pp, ok := on(r.Member); ok {
			return pp, nil
		}
		return PublishedPort{}, fmt.Errorf("--port: %s does not publish container port %d", r.Member, r.Container)
	}
	if pp, ok := on(p.Meta.Primary); ok {
		return pp, nil
	}
	var matches []PublishedPort
	for _, m := range p.Meta.Entry {
		if pp, ok := on(m); ok {
			matches = append(matches, pp)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return PublishedPort{}, fmt.Errorf("--port: no member of %s publishes container port %d", p.Service.Name, r.Container)
	default:
		names := make([]string, len(matches))
		for i, m := range matches {
			names[i] = m.Member
		}
		return PublishedPort{}, fmt.Errorf("--port: container port %d is published by %s; add @member, e.g. %d:%d@%s",
			r.Container, strings.Join(names, ", "), r.Host, r.Container, names[0])
	}
}

// publishedPort is one host binding parsed from docker ps's Ports column.
type publishedPort struct {
	ip   string
	port int
}

// parsePublishedPorts parses the TCP host bindings of docker ps's Ports
// column, e.g. "0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp" or ranges.
func parsePublishedPorts(portsStr string) []publishedPort {
	var out []publishedPort
	for _, entry := range strings.Split(portsStr, ",") {
		entry = strings.TrimSpace(entry)
		host, container, ok := strings.Cut(entry, "->")
		if !ok || strings.HasSuffix(container, "/udp") || strings.HasSuffix(container, "/sctp") {
			continue
		}
		colon := strings.LastIndex(host, ":")
		if colon < 0 {
			continue
		}
		ip := strings.Trim(host[:colon], "[]")
		lo, hi, ok := portRange(host[colon+1:])
		if !ok {
			continue
		}
		for p := lo; p <= hi; p++ {
			out = append(out, publishedPort{ip: ip, port: p})
		}
	}
	return out
}

// ipsOverlap reports whether two host bind addresses can collide.
func ipsOverlap(a, b string) bool {
	if isWildcard(a) || isWildcard(b) {
		return true
	}
	ipA, ipB := net.ParseIP(a), net.ParseIP(b)
	if ipA == nil || ipB == nil {
		return a == b
	}
	return ipA.Equal(ipB)
}

func isWildcard(ip string) bool {
	if ip == "" {
		return true
	}
	parsed := net.ParseIP(ip)
	return parsed != nil && parsed.IsUnspecified()
}

func hostAddr(ip string, port int) string {
	if ip == "" {
		return strconv.Itoa(port)
	}
	return net.JoinHostPort(ip, strconv.Itoa(port))
}

// dockerIsLocal reports whether the daemon publishes ports on this machine
// (no tcp:// or ssh:// DOCKER_HOST).
func dockerIsLocal() bool {
	host := os.Getenv("DOCKER_HOST")
	return host == "" || strings.HasPrefix(host, "unix://") || strings.HasPrefix(host, "npipe://")
}

// probeHostPort reports whether a listener holds ip:port, by binding it.
func probeHostPort(ip string, port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err == nil {
		_ = l.Close()
		return false
	}
	return isAddrInUse(err)
}

func isAddrInUse(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	// 10048 is WSAEADDRINUSE; 10013 is WSAEACCES (Windows excluded port ranges).
	return errno == syscall.EADDRINUSE || errno == 10048 || errno == 10013
}

// freePort asks the OS for a free TCP port. It binds loopback, not every
// interface: a wildcard listener makes Windows Firewall prompt for the binary
// (sda.exe, and every freshly built *.test.exe).
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
