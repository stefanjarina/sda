package docker

import (
	"fmt"
	"net"
	"strconv"

	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// Create creates the container for service. password is the resolved
// password (see config.Service.ResolvePassword) substituted for {{.PASSWORD}}.
func (d *Api) Create(service *config.V1Service, network, password string) error {
	if service == nil {
		return fmt.Errorf("service is required")
	}

	exists, err := d.Exists(service.Name)
	if err != nil {
		return fmt.Errorf("failed to check if service exists: %w", err)
	}
	if exists {
		return fmt.Errorf("service %s already exists", service.Name)
	}

	if err := d.fetchImageIfNotExists(ImageRef(service)); err != nil {
		return err
	}

	args, err := buildCreateArgs(service, d.containerName(service.Name), network, password, d.managedLabels(service.Name))
	if err != nil {
		return err
	}

	if _, err := d.capture(args...); err != nil {
		return err
	}

	return nil
}

// buildCreateArgs builds the argv for `docker create`, translating the
// service's config into the equivalent CLI flags. password is the resolved
// password substituted for {{.PASSWORD}} in env vars and custom app commands.
// labels are "key=value" pairs passed as --label (see managedLabels).
func buildCreateArgs(service *config.V1Service, containerName, network, password string, labels []string) ([]string, error) {
	args := []string{"create", "--name", containerName}

	for _, l := range labels {
		args = append(args, "--label", l)
	}

	if network != "" {
		args = append(args, "--network", network)
	}

	for _, envVar := range service.Docker.EnvVars {
		env, err := replacePassword(envVar, password)
		if err != nil {
			return nil, err
		}
		args = append(args, "--env", env)
	}

	for _, v := range service.Docker.Volumes {
		source, err := expandVolumeSource(v.Source, containerName)
		if err != nil {
			return nil, err
		}
		mount := fmt.Sprintf("%s:%s", source, v.Target)
		if v.Options != "" {
			mount += ":" + v.Options
		}
		args = append(args, "--volume", mount)
	}

	for _, p := range service.Docker.PortMappings {
		publish := fmt.Sprintf("%d:%d", p.Host, p.Container)
		if p.HostIP != "" {
			// JoinHostPort brackets IPv6 addresses, as docker requires.
			publish = fmt.Sprintf("%s:%d", net.JoinHostPort(p.HostIP, strconv.Itoa(p.Host)), p.Container)
		}
		args = append(args, "--publish", publish)
	}

	// e.g. "--ulimit nofile=262144:262144" - passed straight through so any
	// docker create flag works here, not just --ulimit.
	for _, extra := range service.Docker.AdditionalDockerArguments {
		args = append(args, splitArgs(extra)...)
	}

	args = append(args, ImageRef(service))

	// Split before rendering so a password containing spaces or quotes stays
	// a single argv token.
	for _, cmd := range service.Docker.CustomAppCommands {
		for _, tok := range splitArgs(cmd) {
			rendered, err := replacePassword(tok, password)
			if err != nil {
				return nil, err
			}
			args = append(args, rendered)
		}
	}

	return args, nil
}

// ImageRef returns the "image:tag" reference a docker service is created
// from, e.g. "postgres:16".
func ImageRef(service *config.V1Service) string {
	return fmt.Sprintf("%s:%s", service.Docker.ImageName, service.Version)
}

// fetchImageIfNotExists pulls imageRef (e.g. "postgres:16") unless it is
// already present locally.
func (d *Api) fetchImageIfNotExists(imageRef string) error {
	if _, err := d.capture("image", "inspect", imageRef); err == nil {
		return nil
	}

	return d.PullImage(imageRef)
}

// PullImage pulls imageRef unconditionally, refreshing a tag such as
// "latest" that already exists locally.
func (d *Api) PullImage(imageRef string) error {
	utils.Progress("Pulling image '%s'...\n", imageRef)
	return d.run("pull", imageRef)
}

// ImageID returns the ID of the local image imageRef points at.
func (d *Api) ImageID(imageRef string) (string, error) {
	return d.capture("image", "inspect", "--format", "{{.Id}}", imageRef)
}

// ContainerImageID returns the ID of the image the service's container was
// created from. It differs from ImageID(ref) once a newer image is pulled.
func (d *Api) ContainerImageID(name string) (string, error) {
	return d.capture("container", "inspect", "--format", "{{.Image}}", d.containerName(name))
}
