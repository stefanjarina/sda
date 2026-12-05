package cmd

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// createCmd represents the new command
var createCmd = &cobra.Command{
	Use:   "create [service]",
	Short: "Create new service",
	Long:  `Create new service`,
	Args:  cobra.ExactArgs(1),

	Run: func(cmd *cobra.Command, args []string) {
		serviceName := args[0]

		if !config.CONFIG.ServiceExists(serviceName) {
			utils.ErrorAndExit(fmt.Sprintf("Service '%s' is not in the list of available services", serviceName))
		}

		service := config.CONFIG.GetServiceByName(serviceName)

		recreate, _ := cmd.Flags().GetBool("recreate")
		removeVolumes, _ := cmd.Flags().GetBool("volumes")
		if err := requireRecreateForVolumes(recreate, removeVolumes); err != nil {
			utils.ErrorAndExit(err.Error())
		}

		// Handle compose services
		if service != nil && service.IsComposeService() {
			build, _ := cmd.Flags().GetBool("build")
			yes, _ := cmd.Flags().GetBool("yes")

			client := mustDockerClient()

			// If recreate is requested, we need to bring down the existing stack first
			if recreate {
				if !yes && !utils.Confirm(createConfirmMessage(serviceName, true, removeVolumes)) {
					utils.Cancelled()
				}

				// Bring down the existing compose stack
				if err := client.ComposeDown(*service, removeVolumes); err != nil {
					utils.ErrorAndExit(fmt.Sprintf("Failed to bring down existing compose service '%s': %v", serviceName, err))
				}
			}

			if err := client.ComposeUp(*service, build, recreate); err != nil {
				utils.ErrorAndExit(fmt.Sprintf("Failed to create compose service '%s': %v", serviceName, err))
			}
			utils.Result(fmt.Sprintf("Created and started service '%s'", serviceName))
			return
		}

		// Handle Docker services
		build, _ := cmd.Flags().GetBool("build")
		if build {
			utils.Progress("Warning: --build flag is only applicable for compose services, ignoring\n")
		}

		yes, _ := cmd.Flags().GetBool("yes")

		// Get custom flags
		customPorts, _ := cmd.Flags().GetStringSlice("port")
		customVolumes, _ := cmd.Flags().GetStringSlice("volume")
		customEnvVars, _ := cmd.Flags().GetStringSlice("env")

		// Validate custom flags
		var customPortMappings []config.PortMapping
		for _, port := range customPorts {
			mapping, err := parsePortMapping(port)
			if err != nil {
				utils.ErrorAndExit(err.Error())
			}
			customPortMappings = append(customPortMappings, mapping)
		}

		if len(customVolumes) > 0 {
			volumePattern := regexp.MustCompile(`^([^:]+):([^:]+)$`)
			for _, volume := range customVolumes {
				if !volumePattern.MatchString(volume) {
					utils.ErrorAndExit(fmt.Sprintf("Invalid volume format: %s (expected SOURCE:TARGET)", volume))
				}
			}
		}

		if len(customEnvVars) > 0 {
			envPattern := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=.*$`)
			for _, env := range customEnvVars {
				if !envPattern.MatchString(env) {
					utils.ErrorAndExit(fmt.Sprintf("Invalid environment variable format: %s (expected KEY=VALUE)", env))
				}
			}
		}

		cli := mustDockerClient()

		serviceExists, err := cli.Exists(serviceName)
		if err != nil {
			utils.ErrorAndExit(fmt.Sprintf("Failed to check if service '%s' exists: %v", serviceName, err))
		}

		recreating := serviceExists && recreate
		if serviceExists && !recreate {
			utils.ErrorAndExit(fmt.Sprintf("Service '%s' already exists. Use --recreate to remove and recreate.", serviceName))
		}

		// service is already declared earlier in this function
		service = config.CONFIG.GetServiceByName(serviceName)

		var networkName, password, version string
		var noStart bool
		networkName, _ = cmd.Flags().GetString("network")
		password, _ = cmd.Flags().GetString("password")
		version, _ = cmd.Flags().GetString("version")
		noStart, _ = cmd.Flags().GetBool("no-start")

		override := *service
		if version != "" {
			override.Version = version
		}

		// Apply custom overrides to a copy so CONFIG stays as loaded.
		if len(customPortMappings) > 0 {
			override.Docker.PortMappings = customPortMappings
		}

		if len(customVolumes) > 0 {
			var volumes []config.Volume
			for _, volume := range customVolumes {
				parts := strings.Split(volume, ":")
				source := parts[0]
				target := parts[1]
				isNamed := !strings.HasPrefix(source, "/") && !strings.HasPrefix(source, "\\") && !strings.Contains(source, ":\\")
				volumes = append(volumes, config.Volume{
					Source:  source,
					Target:  target,
					IsNamed: isNamed,
				})
			}
			override.Docker.Volumes = volumes
		}

		if len(customEnvVars) > 0 {
			override.Docker.EnvVars = customEnvVars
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
		if !yes && !utils.Confirm(createConfirmMessage(serviceName, recreating, removeVolumes)) {
			utils.Cancelled()
		}

		if !cli.CheckNetwork(network) {
			if !yes {
				confirmedNetworkCreation := utils.Confirm(fmt.Sprintf("Network '%s' does not exist. Create it? (Y/n): ", network))
				if !confirmedNetworkCreation {
					utils.ErrorAndExit("Aborting: network must exist to create service")
				}
			}
			if err := cli.CreateNetwork(network); err != nil {
				utils.ErrorAndExit(fmt.Sprintf("Failed to create network '%s': %v", network, err))
			}
		}

		// Remove the existing container only once every prompt has been answered,
		// so declining any of them leaves the original service untouched.
		if recreating {
			utils.Progress("Removing existing service '%s'...\n", serviceName)
			if err := cli.Remove(serviceName, removeVolumes); err != nil {
				utils.ErrorAndExit(fmt.Sprintf("Failed to remove existing service: %v", err))
			}

			if removeVolumes {
				volumes, err := cli.GetNamedVolumesForService(service)
				if err != nil {
					utils.ErrorAndExit(fmt.Sprintf("Failed to resolve volumes: %v", err))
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
			utils.ErrorAndExit(fmt.Sprintf("Failed to create container: %v", err))
		}

		if noStart {
			utils.Result(fmt.Sprintf("Created service '%s'", service.OutputName))
			os.Exit(0)
		}
		utils.Progress("Created service '%s'\n", service.OutputName)

		if err := cli.Start(serviceName); err != nil {
			utils.ErrorAndExit(fmt.Sprintf("Failed to start container: %v", err))
		}

		utils.Result(fmt.Sprintf("Started service '%s'", service.OutputName))
	},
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

func init() {
	rootCmd.AddCommand(createCmd)

	createCmd.Flags().StringP("network", "n", "", "Network name")
	createCmd.Flags().StringP("password", "p", "", "Password")
	createCmd.Flags().String("version", "", "Version")
	createCmd.Flags().Bool("no-start", false, "Do not start container after creation")
	createCmd.Flags().Bool("recreate", false, "Remove existing container before creating")
	createCmd.Flags().Bool("volumes", false, "Also remove volumes when recreating (requires --recreate)")
	createCmd.Flags().Bool("build", false, "Build images before starting (compose services only)")
	createCmd.Flags().StringSlice("port", nil, "Port mapping (HOST:CONTAINER or IP:HOST:CONTAINER, can be specified multiple times)")
	createCmd.Flags().StringSlice("volume", nil, "Volume mapping (SOURCE:TARGET, can be specified multiple times)")
	createCmd.Flags().StringSliceP("env", "e", nil, "Environment variable (KEY=VALUE, can be specified multiple times)")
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
