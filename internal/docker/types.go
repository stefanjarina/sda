package docker

type ServiceInfo struct {
	Name          string
	ContainerName string
	ID            string
	Image         string
	Version       string
	Ports         []string
	Status        string
	StatusIcon    string
	// Compose is true for compose-stack services, which are managed with
	// `docker compose` instead of a single `{prefix}-{name}` container.
	Compose bool
}

// LogsOptions controls `docker logs` output.
type LogsOptions struct {
	Follow     bool
	Timestamps bool
	Tail       int
}
