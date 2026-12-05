package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// psEntry is the subset of `docker ps --format {{json .}}` fields sda needs.
type psEntry struct {
	ID     string `json:"ID"`
	Names  string `json:"Names"`
	Image  string `json:"Image"`
	Ports  string `json:"Ports"`
	Status string `json:"Status"`
	State  string `json:"State"`
	// Labels is docker's comma-joined "key=value,key=value" rendering.
	Labels string `json:"Labels"`
}

// Labels sda stamps on every container it creates. sda.prefix records the
// prefix in effect at creation so that a prefix which is itself a prefix of
// another (e.g. "sda" vs "sda-dev") does not claim the other's containers.
const (
	labelManaged = "sda.managed"
	labelService = "sda.service"
	labelPrefix  = "sda.prefix"
)

// managedLabels returns the --label values for a newly created container.
func (d *Api) managedLabels(service string) []string {
	return []string{
		labelManaged + "=true",
		labelService + "=" + service,
		labelPrefix + "=" + d.cfg.Prefix,
	}
}

// sdaLabels extracts the sda.* labels from docker ps's Labels column. Values
// of other labels may themselves contain commas, so only fragments whose key
// is one of ours are kept.
func sdaLabels(raw string) map[string]string {
	labels := map[string]string{}
	for _, part := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		switch key {
		case labelManaged, labelService, labelPrefix:
			labels[key] = value
		}
	}
	return labels
}

func (d *Api) ListAvailable() []ServiceInfo {
	var services []ServiceInfo

	for _, s := range d.cfg.Services {
		if s.IsComposeService() {
			services = append(services, ServiceInfo{
				Name:    s.Name,
				Image:   "compose",
				Version: "n/a",
				Ports:   []string{},
				Compose: true,
			})
			continue
		}
		services = append(services, ServiceInfo{
			Name:          s.Name,
			ContainerName: d.containerName(s.Name),
			Image:         s.Docker.ImageName,
			Version:       s.Version,
			Ports:         []string{},
		})
	}

	return services
}

// psJSON runs `docker ps` narrowed by the given filter expressions (each
// passed as its own --filter) and decodes its newline-delimited JSON output.
func (d *Api) psJSON(filters ...string) ([]psEntry, error) {
	args := []string{"ps", "--all", "--no-trunc", "--format", "{{json .}}"}
	for _, f := range filters {
		args = append(args, "--filter", f)
	}

	out, err := d.capture(args...)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}

	var entries []psEntry
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e psEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("failed to parse docker ps output: %w", err)
		}
		entries = append(entries, e)
	}

	return entries, nil
}

func (d *Api) toServiceInfo(e psEntry) ServiceInfo {
	statusIcon := "○"
	switch e.State {
	case "running":
		statusIcon = "●"
	case "exited":
		statusIcon = "✗"
	}

	name := d.getNameFromContainerName(e.Names)
	if svc := sdaLabels(e.Labels)[labelService]; svc != "" {
		name = svc
	}

	return ServiceInfo{
		Name:          name,
		ContainerName: e.Names,
		ID:            e.ID,
		Image:         e.Image,
		Version:       getVersionFromImageName(e.Image),
		Ports:         parsePorts(e.Ports),
		Status:        e.Status,
		State:         e.State,
		StatusIcon:    statusIcon,
	}
}

// ownedNameFilter narrows `docker ps` to names starting with the prefix. It
// is a superset of what sda owns: labelled containers always carry the
// prefix in their name, and unlabelled ones (created before labels existed)
// can only be recognised by it. isOwned does the precise check. Docker ANDs
// filters with different keys, so a label filter could not be OR-ed with
// this name fallback in a single call.
func (d *Api) ownedNameFilter() string {
	return "name=^" + regexp.QuoteMeta(d.cfg.Prefix+"-")
}

func (d *Api) isOwnedContainer(name string) bool {
	name = strings.TrimPrefix(name, "/")
	return strings.HasPrefix(name, d.cfg.Prefix+"-")
}

// isOwned reports whether a container belongs to this sda config. Labelled
// containers are matched by their recorded prefix; unlabelled ones fall back
// to the name prefix for backwards compatibility.
func (d *Api) isOwned(e psEntry) bool {
	labels := sdaLabels(e.Labels)
	if labels[labelManaged] == "true" {
		if prefix, ok := labels[labelPrefix]; ok {
			return prefix == d.cfg.Prefix && d.isOwnedContainer(e.Names)
		}
	}
	return d.isOwnedContainer(e.Names)
}

// list returns sda-managed services - owned containers (see isOwned) plus configured
// compose projects that exist - optionally narrowed to a status ("running",
// "exited", or "" for all).
func (d *Api) list(status string) ([]ServiceInfo, error) {
	services, err := d.listContainers(status)
	if err != nil {
		return nil, err
	}

	states, err := d.composeStatesFromDocker()
	if err != nil {
		return nil, fmt.Errorf("failed to list compose projects: %w", err)
	}

	return append(services, filterComposeServices(d.cfg.Services, states, status)...), nil
}

func (d *Api) listContainers(status string) ([]ServiceInfo, error) {
	filters := []string{d.ownedNameFilter()}
	if status != "" {
		filters = append(filters, "status="+status)
	}

	entries, err := d.psJSON(filters...)
	if err != nil {
		return nil, err
	}

	var services []ServiceInfo
	for _, e := range entries {
		if !d.isOwned(e) {
			continue
		}
		services = append(services, d.toServiceInfo(e))
	}

	return services, nil
}

func (d *Api) ListCreated() ([]ServiceInfo, error) {
	return d.list("")
}

func (d *Api) ListRunning() ([]ServiceInfo, error) {
	return d.list("running")
}

func (d *Api) ListStopped() ([]ServiceInfo, error) {
	return d.list("exited")
}

// findContainer looks up a service's container by its exact container name.
// `docker ps --filter name=` matches substrings, so "sda-postgres" would also
// match "sda-postgres-replica" - the exact-name check guards against that.
func (d *Api) findContainer(name string) (ServiceInfo, bool, error) {
	name = d.containerName(name)

	entries, err := d.psJSON("name=" + name)
	if err != nil {
		return ServiceInfo{}, false, err
	}

	for _, e := range entries {
		if e.Names == name {
			return d.toServiceInfo(e), true, nil
		}
	}

	return ServiceInfo{}, false, nil
}

func (d *Api) GetInfo(name string) (ServiceInfo, error) {
	info, found, err := d.findContainer(name)
	if err != nil {
		return ServiceInfo{}, err
	}
	if !found {
		return ServiceInfo{}, fmt.Errorf("no container found for service %q", name)
	}

	return info, nil
}

// Find looks up the service's container; found is false when it does not
// exist.
func (d *Api) Find(name string) (info ServiceInfo, found bool, err error) {
	return d.findContainer(name)
}

func (d *Api) Exists(name string) (bool, error) {
	_, found, err := d.findContainer(name)
	return found, err
}

func (d *Api) Start(name string) error {
	_, err := d.capture("start", d.containerName(name))
	return err
}

func (d *Api) Stop(name string) error {
	_, err := d.capture("stop", d.containerName(name))
	return err
}

func (d *Api) Restart(name string) error {
	_, err := d.capture("restart", d.containerName(name))
	return err
}

// Exec runs command inside the service's container with stdin attached
// (`docker exec -i`), adding a pseudo-TTY (-t) when tty is true.
func (d *Api) Exec(name string, command []string, tty bool) error {
	flags := "-i"
	if tty {
		flags = "-it"
	}
	args := append([]string{"exec", flags, d.containerName(name)}, command...)
	return d.runInteractive(args...)
}

func (d *Api) Remove(name string, removeVolumes bool) error {
	args := []string{"rm", "--force"}
	if removeVolumes {
		args = append(args, "--volumes")
	}
	args = append(args, d.containerName(name))

	_, err := d.capture(args...)
	return err
}

func (d *Api) RemoveVolumes(names []string) error {
	var errs []error
	for _, name := range names {
		if _, err := d.capture("volume", "rm", "--force", name); err != nil {
			errs = append(errs, fmt.Errorf("volume %q: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

func (d *Api) Connect(name, cliPassword string, web bool) error {
	service := d.cfg.GetServiceByName(name)
	if service == nil {
		return fmt.Errorf("service %q is not in the list of available services", name)
	}
	if web {
		if !service.HasWebConnect || service.WebConnectUrl == "" {
			return fmt.Errorf("service %q does not support web connect", name)
		}
		return handleWebConnect(service)
	}
	if !service.HasCliConnect {
		return fmt.Errorf("service %q does not support CLI connect", name)
	}
	return d.handleCliConnect(service, cliPassword, name)
}

// Logs streams a container's logs directly to sda's own stdout/stderr.
func (d *Api) Logs(name string, opts LogsOptions) error {
	args := []string{"logs", "--tail", fmt.Sprintf("%d", opts.Tail)}
	if opts.Follow {
		args = append(args, "--follow")
	}
	if opts.Timestamps {
		args = append(args, "--timestamps")
	}
	args = append(args, d.containerName(name))

	return d.run(args...)
}

func (d *Api) containerName(name string) string {
	return fmt.Sprintf("%s-%s", d.cfg.Prefix, name)
}

func handleWebConnect(service *config.V1Service) error {
	return utils.OpenURL(service.WebConnectUrl)
}

func (d *Api) handleCliConnect(service *config.V1Service, cliPassword, name string) error {
	tokens := splitArgs(service.CliConnectCommand)

	if service.HasPassword {
		passwordToUse := service.ResolvePassword(cliPassword, d.cfg.Password)
		for i, tok := range tokens {
			replaced, err := replacePassword(tok, passwordToUse)
			if err != nil {
				return err
			}
			tokens[i] = replaced
		}
	}

	args := append([]string{"exec", "-it", d.containerName(name)}, tokens...)
	return d.runInteractive(args...)
}
