package docker

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/stefanjarina/sda/internal/config"
)

// PortConflict is a requested host port that something else already holds.
type PortConflict struct {
	Mapping config.PortMapping
	// Service is the sda service holding the port, when it is one.
	Service string
	// Container is the docker container holding the port; empty when the
	// port is held by a non-docker process on the host.
	Container string
}

func (c PortConflict) String() string {
	port := hostAddr(c.Mapping.HostIP, c.Mapping.Host)
	switch {
	case c.Service != "":
		return fmt.Sprintf("port %s is already used by service '%s' (container %s)", port, c.Service, c.Container)
	case c.Container != "":
		return fmt.Sprintf("port %s is already used by container %s", port, c.Container)
	default:
		return fmt.Sprintf("port %s is already in use on the host by another process", port)
	}
}

// PortConflictError lists every conflicting port of one create request.
type PortConflictError struct {
	Conflicts []PortConflict
}

func (e *PortConflictError) Error() string {
	var b strings.Builder
	for i, c := range e.Conflicts {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(c.String())
	}
	b.WriteString(". Publish on a different host port with")
	for _, c := range e.Conflicts {
		fmt.Fprintf(&b, " --port <HOST>:%d", c.Mapping.Container)
	}
	return b.String()
}

// publishedPort is one host binding parsed from docker ps's Ports column.
type publishedPort struct {
	ip   string
	port int
}

// CheckPortConflicts reports the mappings whose host port is already held by
// a running container or, when docker runs on this machine, by any other
// process listening on the host. The container of service self (the one
// being recreated) is ignored, since it is removed before the new one starts.
// It returns a *PortConflictError when there is at least one conflict.
func (d *Api) CheckPortConflicts(mappings []config.PortMapping, self string) error {
	if len(mappings) == 0 {
		return nil
	}

	entries, err := d.psJSON("status=running")
	if err != nil {
		return fmt.Errorf("failed to list running containers: %w", err)
	}

	selfName := d.containerName(self)
	var selfPorts []publishedPort
	var conflicts []PortConflict

	for _, m := range mappings {
		conflict, found := PortConflict{}, false
		for _, e := range entries {
			for _, p := range parsePublishedPorts(e.Ports) {
				if p.port != m.Host || !ipsOverlap(p.ip, m.HostIP) {
					continue
				}
				if e.Names == selfName {
					selfPorts = append(selfPorts, p)
					continue
				}
				if !found {
					conflict, found = PortConflict{Mapping: m, Container: e.Names}, true
					if d.isOwned(e) {
						conflict.Service = d.toServiceInfo(e).Name
					}
				}
			}
		}
		if found {
			conflicts = append(conflicts, conflict)
			continue
		}
		if d.hostPortInUse == nil || heldBy(selfPorts, m) {
			continue
		}
		if d.hostPortInUse(m.HostIP, m.Host) {
			conflicts = append(conflicts, PortConflict{Mapping: m})
		}
	}

	if len(conflicts) > 0 {
		return &PortConflictError{Conflicts: conflicts}
	}
	return nil
}

func heldBy(ports []publishedPort, m config.PortMapping) bool {
	for _, p := range ports {
		if p.port == m.Host && ipsOverlap(p.ip, m.HostIP) {
			return true
		}
	}
	return false
}

// parsePublishedPorts parses the TCP host bindings out of docker ps's Ports
// column, e.g. "0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp" or ranges such
// as "127.0.0.1:8000-8002->8000-8002/tcp". Exposed-only ports (no "->") and
// UDP bindings are skipped: sda only publishes TCP.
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
		first, last, isRange := strings.Cut(host[colon+1:], "-")
		lo, err := strconv.Atoi(first)
		if err != nil {
			continue
		}
		hi := lo
		if isRange {
			if hi, err = strconv.Atoi(last); err != nil || hi < lo {
				continue
			}
		}
		for p := lo; p <= hi; p++ {
			out = append(out, publishedPort{ip: ip, port: p})
		}
	}
	return out
}

// ipsOverlap reports whether two host bind addresses can collide: either is
// a wildcard (all interfaces) or they name the same address.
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

// dockerIsLocal reports whether the docker daemon publishes ports on this
// machine, so that probing local listeners is meaningful. A tcp:// or ssh://
// DOCKER_HOST publishes on a remote machine.
func dockerIsLocal() bool {
	host := os.Getenv("DOCKER_HOST")
	return host == "" || strings.HasPrefix(host, "unix://") || strings.HasPrefix(host, "npipe://")
}

// probeHostPort reports whether a TCP listener already holds ip:port on this
// machine, by trying to bind it. Errors other than "address in use" (e.g. an
// address not assigned to this host) are not reported as a conflict, leaving
// the final say to docker.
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
	// 10048 is WSAEADDRINUSE; 10013 is WSAEACCES, which Windows returns for
	// ports in a reserved (excluded) range that docker cannot bind either.
	return errno == syscall.EADDRINUSE || errno == 10048 || errno == 10013
}

// PortsOverlap reports whether two port mappings would claim the same host
// port: equal port numbers on overlapping bind addresses.
func PortsOverlap(a, b config.PortMapping) bool {
	return a.Host == b.Host && ipsOverlap(a.HostIP, b.HostIP)
}
