package compose

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/stefanjarina/sda/internal/config"
)

// SocatImage relays forwarded ports. Pinned by tag and digest; bump it with
// sda releases (docker buildx imagetools inspect alpine/socat:<tag>).
const SocatImage = "alpine/socat:1.8.1.3@sha256:0e7fa20211dba39c1759e602901c4b0121a17ab626cdce7f2c001ad73a5f6771"

// Labels of forward containers.
const (
	LabelForward        = "sda.forward"
	LabelForwardService = "sda.forward.service"
	LabelForwardMember  = "sda.forward.member"
	LabelForwardPort    = "sda.forward.port"
)

// forwardBindIP is where forwards listen: the host only.
const forwardBindIP = "127.0.0.1"

// ForwardOptions are the arguments of `sda forward`.
type ForwardOptions struct {
	Member string
	Port   int
	// HostPort is the host port to listen on; 0 = Port.
	HostPort int
	// Attach runs in the foreground (no -d); Ctrl+C stops and removes it.
	Attach bool
	// Strategy is the portConflict strategy for a clashing host port.
	Strategy string
	// OnReady, if set, is called with the forward (host port resolved) after
	// every check passed, right before docker run: an attached forward only
	// returns once it is stopped, so this is where callers announce it.
	OnReady func(*Forward)
}

// Forward is one running port forward.
type Forward struct {
	Service   string `json:"service"`
	Member    string `json:"member"`
	Port      int    `json:"port"`
	HostPort  int    `json:"hostPort"`
	Container string `json:"container"`
	Age       string `json:"age"`
}

func (f Forward) String() string {
	return fmt.Sprintf("%s:%d -> %s:%d", forwardBindIP, f.HostPort, f.Member, f.Port)
}

// ForwardName is <prefix>-forward-<service>-<member>-<port>.
func (e *Engine) ForwardName(service, member string, port int) string {
	return fmt.Sprintf("%s-forward-%s-%s-%d", e.global.Prefix, service, member, port)
}

// StartForward relays 127.0.0.1:<hostPort> to <member>:<port> on the member's
// private network with a socat container. Nothing is persisted.
func (e *Engine) StartForward(p *Project, stack *Stack, opts ForwardOptions) (*Forward, error) {
	if !slices.Contains(p.Members, opts.Member) {
		return nil, fmt.Errorf("%s has no member '%s' (members: %s)", p.Service.Name, opts.Member, strings.Join(p.Members, ", "))
	}
	if stack == nil || !stack.IsRunning() {
		return nil, fmt.Errorf("Service '%s' is not running (sda up %s)", p.Service.Name, p.Service.Name)
	}
	var container string
	for _, c := range stack.Member(opts.Member) {
		if c.State == "running" {
			container = c.Name
			break
		}
	}
	if container == "" {
		return nil, fmt.Errorf("%s/%s is not running", p.Service.Name, opts.Member)
	}

	network, err := e.forwardNetwork(container, p.Network)
	if err != nil {
		return nil, err
	}

	name := e.ForwardName(p.Service.Name, opts.Member, opts.Port)
	existing, err := e.ps("--all", "name=^/"+name+"$")
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		return nil, fmt.Errorf("forward %s already exists (sda forward rm %s %s %d)", name, p.Service.Name, opts.Member, opts.Port)
	}

	hostPort, err := e.forwardHostPort(opts)
	if err != nil {
		return nil, err
	}

	args := []string{"run"}
	if !opts.Attach {
		args = append(args, "-d")
	}
	args = append(args, "--rm",
		"--name", name,
		"--label", LabelForward+"=true",
		"--label", LabelForwardService+"="+p.Service.Name,
		"--label", LabelForwardMember+"="+opts.Member,
		"--label", LabelForwardPort+"="+strconv.Itoa(opts.Port),
		"--network", network,
		"-p", fmt.Sprintf("%s:%d:%d", forwardBindIP, hostPort, opts.Port),
		SocatImage,
		fmt.Sprintf("tcp-listen:%d,fork,reuseaddr", opts.Port),
		fmt.Sprintf("tcp-connect:%s:%d", opts.Member, opts.Port),
	)

	fwd := &Forward{Service: p.Service.Name, Member: opts.Member, Port: opts.Port, HostPort: hostPort, Container: name}
	if opts.OnReady != nil {
		opts.OnReady(fwd)
	}
	if opts.Attach {
		return fwd, e.runInteractive(nil, args...)
	}
	if _, err := e.capture(nil, args...); err != nil {
		return nil, err
	}
	return fwd, nil
}

// forwardNetwork returns the first network of the container that is not the
// shared one (normally <project>_default).
func (e *Engine) forwardNetwork(container, shared string) (string, error) {
	out, err := e.capture(nil, "inspect", "--type", "container", "--format", "{{json .NetworkSettings.Networks}}", container)
	if err != nil {
		return "", err
	}
	var networks map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &networks); err != nil {
		return "", fmt.Errorf("parsing networks of %s: %w", container, err)
	}
	for _, n := range slices.Sorted(maps.Keys(networks)) {
		if n != shared {
			return n, nil
		}
	}
	return "", fmt.Errorf("%s is only on the shared network %s; nothing to forward from", container, shared)
}

func (e *Engine) forwardHostPort(opts ForwardOptions) (int, error) {
	hostPort := opts.HostPort
	if hostPort == 0 {
		hostPort = opts.Port
	}
	u, err := e.portUsage("")
	if err != nil {
		return 0, err
	}
	pp := PublishedPort{Member: opts.Member, Container: opts.Port, Host: hostPort, HostIP: forwardBindIP, Protocol: "tcp"}
	c, clash := u.conflict(pp)
	if !clash {
		return hostPort, nil
	}
	strategy := opts.Strategy
	if strategy == config.PortConflictRandom && !e.DockerIsLocal() {
		strategy = config.PortConflictIncrement
	}
	if strategy == config.PortConflictIncrement || strategy == config.PortConflictRandom {
		return e.pickPort(u, pp, strategy, map[int]bool{})
	}
	hint := fmt.Sprintf("Use %d:<other host port>", opts.Port)
	if other, err := e.pickPort(u, pp, config.PortConflictIncrement, map[int]bool{}); err == nil {
		hint = fmt.Sprintf("Use %d:%d", opts.Port, other)
	}
	return 0, &PortConflictError{Conflicts: []PortConflict{c}, Hint: hint}
}

// ListForwards returns the running forwards of this prefix.
func (e *Engine) ListForwards() ([]Forward, error) {
	entries, err := e.ps("label=" + LabelForward + "=true")
	if err != nil {
		return nil, err
	}
	prefix := e.global.Prefix + "-forward-"
	var out []Forward
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Names, prefix) {
			continue
		}
		port, _ := strconv.Atoi(entry.label(LabelForwardPort))
		f := Forward{
			Service: entry.label(LabelForwardService), Member: entry.label(LabelForwardMember),
			Port: port, Container: entry.Names, Age: entry.RunningFor,
		}
		if ports := parsePublishedPorts(entry.Ports); len(ports) > 0 {
			f.HostPort = ports[0].port
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b Forward) int { return strings.Compare(a.Container, b.Container) })
	return out, nil
}

// ForwardFilter narrows RemoveForwards; zero fields match everything.
type ForwardFilter struct {
	Service string
	Member  string
	Port    int
}

func (f ForwardFilter) matches(fwd Forward) bool {
	return (f.Service == "" || f.Service == fwd.Service) &&
		(f.Member == "" || f.Member == fwd.Member) &&
		(f.Port == 0 || f.Port == fwd.Port)
}

// RemoveForwards removes (docker rm -f) the forwards matching filter and
// returns them. No match is not an error: the result is empty.
func (e *Engine) RemoveForwards(filter ForwardFilter) ([]Forward, error) {
	all, err := e.ListForwards()
	if err != nil {
		return nil, err
	}
	var matched []Forward
	args := []string{"rm", "-f"}
	for _, f := range all {
		if filter.matches(f) {
			matched = append(matched, f)
			args = append(args, f.Container)
		}
	}
	if len(matched) == 0 {
		return nil, nil
	}
	if _, err := e.capture(nil, args...); err != nil {
		return nil, err
	}
	return matched, nil
}
