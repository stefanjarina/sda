package docker

// ServiceInfo is the per-service record printed by list/show. JSON keys are
// camelCase to match the rest of sda's JSON output.
type ServiceInfo struct {
	Name          string   `json:"name"`
	ContainerName string   `json:"containerName"`
	ID            string   `json:"id"`
	Image         string   `json:"image"`
	Version       string   `json:"version"`
	Ports         []string `json:"ports"`
	Status        string   `json:"status"`
	// State is docker's container state ("running", "exited", "created",
	// ...); empty for compose services.
	State      string `json:"state"`
	StatusIcon string `json:"statusIcon"`
	// Compose is true for compose-stack services, which are managed with
	// `docker compose` instead of a single `{prefix}-{name}` container.
	Compose bool `json:"compose"`
	// ConnectionString is the rendered connectionString template; only set
	// by show, and omitted when the service defines none.
	ConnectionString string `json:"connectionString,omitempty"`
}

// LogsOptions controls `docker logs` output.
type LogsOptions struct {
	Follow     bool
	Timestamps bool
	Tail       int
}
