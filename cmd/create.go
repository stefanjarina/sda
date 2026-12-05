package cmd

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

func newCreateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create [service]",
		Short: "Create new service",
		Long: `Create new service.

Without a service name, lists the services available to create.`,
		Args: cobra.MaximumNArgs(1),
		RunE: runCreate,
	}

	cmd.Flags().StringP("network", "n", "", "Network name")
	cmd.Flags().StringP("password", "p", "", "Password")
	cmd.Flags().String("version", "", "Version")
	cmd.Flags().Bool("no-start", false, "Do not start container after creation")
	cmd.Flags().Bool("recreate", false, "Remove existing container before creating")
	cmd.Flags().Bool("volumes", false, "Also remove volumes when recreating (requires --recreate)")
	cmd.Flags().Bool("build", false, "Build images before starting (compose services only)")
	cmd.Flags().Bool("pull", false, "Pull the latest image even if it exists locally (docker pull / docker compose pull)")
	cmd.Flags().StringSlice("port", nil, "Port mapping (HOST:CONTAINER or IP:HOST:CONTAINER, can be specified multiple times)")
	cmd.Flags().StringSlice("volume", nil, "Volume mapping (SOURCE:TARGET[:OPTIONS], e.g. data:/data:ro or C:\\data:/data, can be specified multiple times)")
	cmd.Flags().StringSliceP("env", "e", nil, "Environment variable (KEY=VALUE, can be specified multiple times)")
	return cmd
}

var envVarPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=.*$`)

func runCreate(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return listCreatable()
	}
	serviceName := args[0]

	service, err := lookupConfiguredService(serviceName)
	if err != nil {
		return err
	}

	recreate, _ := cmd.Flags().GetBool("recreate")
	removeVolumes, _ := cmd.Flags().GetBool("volumes")
	if err := requireRecreateForVolumes(recreate, removeVolumes); err != nil {
		return err
	}

	yes, _ := cmd.Flags().GetBool("yes")
	build, _ := cmd.Flags().GetBool("build")
	noStart, _ := cmd.Flags().GetBool("no-start")
	pull, _ := cmd.Flags().GetBool("pull")

	if service.IsComposeService() {
		return createCompose(*service, docker.ComposeUpOptions{Build: build, Recreate: recreate, NoStart: noStart}, removeVolumes, pull, yes)
	}

	if build {
		utils.Progress("Warning: --build flag is only applicable for compose services, ignoring\n")
	}

	customPorts, _ := cmd.Flags().GetStringSlice("port")
	customVolumes, _ := cmd.Flags().GetStringSlice("volume")
	customEnvVars, _ := cmd.Flags().GetStringSlice("env")

	var customPortMappings []config.PortMapping
	for _, port := range customPorts {
		mapping, err := parsePortMapping(port)
		if err != nil {
			return err
		}
		customPortMappings = append(customPortMappings, mapping)
	}

	var volumes []config.Volume
	for _, volume := range customVolumes {
		v, err := parseVolumeFlag(volume)
		if err != nil {
			return err
		}
		volumes = append(volumes, v)
	}

	for _, env := range customEnvVars {
		if !envVarPattern.MatchString(env) {
			return fmt.Errorf("Invalid environment variable format: %s (expected KEY=VALUE)", env)
		}
	}

	cli, err := newDockerClient()
	if err != nil {
		return err
	}

	serviceExists, err := cli.Exists(serviceName)
	if err != nil {
		return fmt.Errorf("Failed to check if service '%s' exists: %v", serviceName, err)
	}

	recreating := serviceExists && recreate
	if serviceExists && !recreate {
		return fmt.Errorf("Service '%s' already exists. Use --recreate to remove and recreate.", serviceName)
	}

	networkName, _ := cmd.Flags().GetString("network")
	password, _ := cmd.Flags().GetString("password")
	version, _ := cmd.Flags().GetString("version")

	// Apply custom overrides to a copy so CONFIG stays as loaded.
	override := *service
	if version != "" {
		override.Version = version
	}
	if len(customPortMappings) > 0 {
		override.Docker.PortMappings = customPortMappings
	}
	if len(volumes) > 0 {
		override.Docker.Volumes = volumes
	}
	if len(customEnvVars) > 0 {
		override.Docker.EnvVars = customEnvVars
	}

	// Fail before any prompt or destructive step when a host port is taken,
	// instead of leaving a created-but-unstartable container behind. With
	// --no-start nothing is bound yet; docker reports any conflict on start.
	if !noStart {
		if err := cli.CheckPortConflicts(override.Docker.PortMappings, serviceName); err != nil {
			return fmt.Errorf("Cannot create service '%s': %v", serviceName, err)
		}
	}

	network := config.CONFIG.Network
	if networkName != "" {
		network = networkName
	}
	passwordToUse := service.ResolvePassword(password, config.CONFIG.Password)

	if service.HasPassword {
		if password != "" || service.CustomPassword != "" {
			utils.Progress("Creating '%s' with custom password\n", service.OutputName)
		} else {
			utils.Progress("Creating '%s' with default password\n", service.OutputName)
			utils.Progress("For custom password run: 'sda create %s -p <PASSWORD>'\n", serviceName)
			utils.Progress("Password must be strong, otherwise Docker fails to create container\n")
		}
	} else {
		utils.Progress("Creating '%s'\n", service.OutputName)
	}

	if recreating {
		if removeVolumes {
			utils.Progress("Recreating service '%s' and removing volumes...\n", serviceName)
		} else {
			utils.Progress("Recreating service '%s' (volumes will be preserved)...\n", serviceName)
		}
	}

	// Single confirmation, asked before anything destructive happens.
	if !yes {
		if err := confirmOrCancel(createConfirmMessage(serviceName, recreating, removeVolumes)); err != nil {
			return err
		}
	}

	if err := ensureNetwork(cli, network, yes); err != nil {
		return err
	}

	// Pull before removing anything, so a failed pull (offline, bad tag)
	// leaves an existing service as it was.
	if pull {
		if err := cli.PullImage(docker.ImageRef(&override)); err != nil {
			return fmt.Errorf("Failed to pull image: %v", err)
		}
	}

	// Remove the existing container only once every prompt has been answered,
	// so declining any of them leaves the original service untouched.
	if recreating {
		utils.Progress("Removing existing service '%s'...\n", serviceName)
		if err := cli.Remove(serviceName, removeVolumes); err != nil {
			return fmt.Errorf("Failed to remove existing service: %v", err)
		}

		if removeVolumes {
			volumes, err := cli.GetNamedVolumesForService(service)
			if err != nil {
				return fmt.Errorf("Failed to resolve volumes: %v", err)
			}
			if len(volumes) > 0 {
				utils.Progress("Removing volumes: %s...\n", strings.Join(volumes, ", "))
				if err := cli.RemoveVolumes(volumes); err != nil {
					if !utils.JSONMode() {
						utils.Error(fmt.Sprintf("Failed to remove volumes: %v", err))
					}
				}
			}
		}
	}

	if err := cli.Create(&override, network, passwordToUse); err != nil {
		return fmt.Errorf("Failed to create container: %v", err)
	}

	connection := connectionString(cli.ConnectionString(&override, passwordToUse, override.Docker.PortMappings))
	if noStart {
		utils.ResultWithConnection(fmt.Sprintf("Created service '%s'", service.OutputName), connection)
		return nil
	}
	utils.Progress("Created service '%s'\n", service.OutputName)

	if err := cli.Start(serviceName); err != nil {
		return fmt.Errorf("Failed to start container: %v", err)
	}

	utils.ResultWithConnection(fmt.Sprintf("Started service '%s'", service.OutputName), connection)
	return nil
}

// connectionString passes a rendered connection string through, turning a
// render error into a warning on stderr: the service itself is fine, and
// 'sda config validate' points at the template.
func connectionString(s string, err error) string {
	if err != nil {
		if !utils.JSONMode() {
			utils.Error(fmt.Sprintf("Warning: %v", err))
		}
		return ""
	}
	return s
}

// listCreatable answers a bare 'sda create' with the services it can create,
// instead of a usage error. JSON mode prints the same array as 'list -a'.
func listCreatable() error {
	client, err := newDockerClient()
	if err != nil {
		return err
	}
	services := client.ListAvailable()
	if services == nil {
		services = []docker.ServiceInfo{}
	}
	if utils.JSONMode() {
		utils.JSON(services)
		return nil
	}
	if len(services) == 0 {
		fmt.Println("No services configured. Add some with 'sda config edit'.")
		return nil
	}
	fmt.Println("Available services:")
	fmt.Println()
	if err := renderAvailable(services); err != nil {
		return err
	}
	fmt.Println()
	fmt.Println("Run 'sda create <service>' to create one.")
	return nil
}

// ensureNetwork creates network when it does not exist yet, asking first
// unless yes is set.
func ensureNetwork(cli *docker.Api, network string, yes bool) error {
	if cli.CheckNetwork(network) {
		return nil
	}
	if !yes {
		ok, err := confirm(fmt.Sprintf("Network '%s' does not exist. Create it? (Y/n): ", network))
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("Aborting: network must exist to create service")
		}
	}
	if err := cli.CreateNetwork(network); err != nil {
		return fmt.Errorf("Failed to create network '%s': %v", network, err)
	}
	return nil
}

// createCompose brings up a compose service, first taking the existing stack
// down when recreating. With pull, images are refreshed before anything is
// taken down.
func createCompose(service config.V1Service, opts docker.ComposeUpOptions, removeVolumes, pull, yes bool) error {
	client, err := newDockerClient()
	if err != nil {
		return err
	}

	if opts.Recreate && !yes {
		if err := confirmOrCancel(createConfirmMessage(service.Name, true, removeVolumes)); err != nil {
			return err
		}
	}

	if pull {
		if err := client.ComposePull(service); err != nil {
			return fmt.Errorf("Failed to pull images for compose service '%s': %v", service.Name, err)
		}
	}

	if opts.Recreate {
		if err := client.ComposeDown(service, removeVolumes); err != nil {
			return fmt.Errorf("Failed to bring down existing compose service '%s': %v", service.Name, err)
		}
	}

	if err := client.ComposeUp(service, opts); err != nil {
		return fmt.Errorf("Failed to create compose service '%s': %v", service.Name, err)
	}
	connection := connectionString(client.ConnectionString(&service, service.ResolvePassword("", config.CONFIG.Password), nil))
	if opts.NoStart {
		utils.ResultWithConnection(fmt.Sprintf("Created service '%s'", service.Name), connection)
	} else {
		utils.ResultWithConnection(fmt.Sprintf("Created and started service '%s'", service.Name), connection)
	}
	return nil
}

// createConfirmMessage builds the single confirmation prompt shown by create.
// When recreating, it names the destructive action so one answer covers both
// removing the existing service and creating the new one.
func createConfirmMessage(serviceName string, recreating, removeVolumes bool) string {
	if !recreating {
		return "Proceed? (Y/n): "
	}
	msg := fmt.Sprintf("Recreate service '%s'? ", serviceName)
	if removeVolumes {
		msg += "This will remove all data. "
	}
	return msg + "(Y/n): "
}

// parsePortMapping parses a --port value in HOST:CONTAINER or IP:HOST:CONTAINER
// form. IPv6 addresses must be bracketed ([::1]:5432:5432), as with docker.
// Ports must be in 1-65535 and the IP must be a valid address.
func parsePortMapping(value string) (config.PortMapping, error) {
	invalid := func(reason string) (config.PortMapping, error) {
		return config.PortMapping{}, fmt.Errorf("Invalid port mapping '%s': %s (expected HOST:CONTAINER or IP:HOST:CONTAINER)", value, reason)
	}

	var hostIP, rest string
	if strings.HasPrefix(value, "[") {
		end := strings.Index(value, "]:")
		if end < 0 {
			return invalid("unterminated IPv6 address")
		}
		hostIP, rest = value[1:end], value[end+2:]
		if ip := net.ParseIP(hostIP); ip == nil || ip.To4() != nil {
			return invalid(fmt.Sprintf("'%s' is not a valid IPv6 address", hostIP))
		}
	} else {
		parts := strings.Split(value, ":")
		switch len(parts) {
		case 2:
			rest = value
		case 3:
			hostIP, rest = parts[0], parts[1]+":"+parts[2]
			if ip := net.ParseIP(hostIP); ip == nil || ip.To4() == nil {
				return invalid(fmt.Sprintf("'%s' is not a valid IPv4 address (bracket IPv6 addresses, e.g. [::1])", hostIP))
			}
		default:
			return invalid("wrong number of ':'-separated parts")
		}
	}

	ports := strings.Split(rest, ":")
	if len(ports) != 2 {
		return invalid("wrong number of ':'-separated parts")
	}
	host, err := parsePort(ports[0])
	if err != nil {
		return invalid(fmt.Sprintf("host %v", err))
	}
	container, err := parsePort(ports[1])
	if err != nil {
		return invalid(fmt.Sprintf("container %v", err))
	}
	return config.PortMapping{HostIP: hostIP, Host: host, Container: container}, nil
}

func parsePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("port '%s' is not a number", s)
	}
	if n < 1 || n > 65535 {
		return 0, fmt.Errorf("port %d is out of range 1-65535", n)
	}
	return n, nil
}
