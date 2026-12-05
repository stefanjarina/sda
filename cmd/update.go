package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

func newUpdateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update [service]",
		Short: "Pull the latest image and recreate a service",
		Long: `Pull the latest image of an existing service and recreate it, preserving its volumes.

Docker services keep the image tag they were created with (e.g. postgres:16)
and are recreated only when the pull brought a newer image. The container is
recreated from the config, so --port, --volume and --env overrides given to
'sda create' are not carried over; pass --network and --password again if they
differ from the config. A stopped service stays stopped.

Compose services run 'docker compose pull' followed by 'docker compose up',
which recreates only the containers whose image changed.`,
		Args: cobra.ExactArgs(1),
		RunE: runUpdate,
	}

	cmd.Flags().StringP("network", "n", "", "Network name (default from config)")
	cmd.Flags().StringP("password", "p", "", "Password (default from config)")
	return cmd
}

func runUpdate(cmd *cobra.Command, args []string) error {
	name := args[0]
	yes, _ := cmd.Flags().GetBool("yes")

	service, err := lookupConfiguredService(name)
	if err != nil {
		return err
	}

	client, err := newDockerClient()
	if err != nil {
		return err
	}

	if service.IsComposeService() {
		return updateCompose(client, *service, yes)
	}

	if err := requireContainer(client, name); err != nil {
		return err
	}
	info, err := client.GetInfo(name)
	if err != nil {
		return fmt.Errorf("Failed to get info for service '%s': %v", name, err)
	}

	// Keep the tag the container runs, which may differ from the config's
	// default version when it was created with --version.
	override := *service
	override.Version = info.Version
	imageRef := docker.ImageRef(&override)

	if err := client.PullImage(imageRef); err != nil {
		return fmt.Errorf("Failed to pull image '%s': %v", imageRef, err)
	}

	latest, err := client.ImageID(imageRef)
	if err != nil {
		return fmt.Errorf("Failed to inspect image '%s': %v", imageRef, err)
	}
	current, err := client.ContainerImageID(name)
	if err != nil {
		return fmt.Errorf("Failed to inspect service '%s': %v", name, err)
	}
	if latest == current {
		utils.Result(fmt.Sprintf("Service '%s' is already up to date (%s)", service.OutputName, imageRef))
		return nil
	}

	if !yes {
		msg := fmt.Sprintf("A newer '%s' image was pulled. Recreate service '%s'? Volumes are preserved. (Y/n): ", imageRef, name)
		if err := confirmOrCancel(msg); err != nil {
			return err
		}
	}

	networkName, _ := cmd.Flags().GetString("network")
	network := config.CONFIG.Network
	if networkName != "" {
		network = networkName
	}
	if err := ensureNetwork(client, network, yes); err != nil {
		return err
	}

	password, _ := cmd.Flags().GetString("password")
	passwordToUse := service.ResolvePassword(password, config.CONFIG.Password)

	utils.Progress("Recreating service '%s' (volumes will be preserved)...\n", name)
	if err := client.Remove(name, false); err != nil {
		return fmt.Errorf("Failed to remove existing service: %v", err)
	}
	if err := client.Create(&override, network, passwordToUse); err != nil {
		return fmt.Errorf("Failed to create container: %v", err)
	}

	if info.State != "running" {
		utils.Result(fmt.Sprintf("Updated service '%s' (not started, it was %s)", service.OutputName, info.State))
		return nil
	}
	if err := client.Start(name); err != nil {
		return fmt.Errorf("Failed to start container: %v", err)
	}
	utils.Result(fmt.Sprintf("Updated and started service '%s'", service.OutputName))
	return nil
}

// updateCompose pulls a compose project's images and re-applies it; compose
// recreates only the containers whose image changed. A stopped project is
// recreated without being started.
func updateCompose(client *docker.Api, service config.V1Service, yes bool) error {
	exists, running, err := client.ComposeStatus(service)
	if err != nil {
		return fmt.Errorf("Failed to get status of compose service '%s': %v", service.Name, err)
	}
	if !exists {
		return fmt.Errorf("Service '%s' not found. Use 'sda create %s' to create it.", service.Name, service.Name)
	}

	if !yes {
		msg := fmt.Sprintf("Update service '%s'? Containers with a newer image are recreated; volumes are preserved. (Y/n): ", service.Name)
		if err := confirmOrCancel(msg); err != nil {
			return err
		}
	}

	if err := client.ComposePull(service); err != nil {
		return fmt.Errorf("Failed to pull images for compose service '%s': %v", service.Name, err)
	}
	if err := client.ComposeUp(service, docker.ComposeUpOptions{NoStart: !running}); err != nil {
		return fmt.Errorf("Failed to update compose service '%s': %v", service.Name, err)
	}

	utils.Result(fmt.Sprintf("Updated service '%s'", service.Name))
	return nil
}
