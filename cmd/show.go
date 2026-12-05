package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/utils"
)

func newShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show [service]",
		Short: "Show service information",
		Long:  `Show service information`,
		Args:  cobra.ExactArgs(1),
		RunE:  runShow,
	}
	addFormatFlag(cmd)
	cmd.Flags().StringP("password", "p", "", "Password for the connection string (default: customPassword, then defaultPassword)")
	return cmd
}

func runShow(cmd *cobra.Command, args []string) error {
	applyFormatFlag(cmd)
	name := args[0]

	service, err := lookupConfiguredService(name)
	if err != nil {
		return err
	}
	if service.IsComposeService() {
		return fmt.Errorf("Service '%s' is a compose service. Show is not supported for compose services", name)
	}

	client, err := newDockerClient()
	if err != nil {
		return err
	}
	if err := requireContainer(client, name); err != nil {
		return err
	}

	serviceInfo, err := client.GetInfo(name)
	if err != nil {
		return fmt.Errorf("Failed to get info for service '%s': %v", name, err)
	}
	password, _ := cmd.Flags().GetString("password")
	serviceInfo.ConnectionString = connectionString(client.ServiceConnectionString(service, password))

	if wantsJSON(cmd) {
		utils.JSON(serviceInfo)
		return nil
	}
	fmt.Printf("Name: %s\n", serviceInfo.Name)
	fmt.Printf("Status: %s\n", serviceInfo.Status)
	fmt.Printf("Image: %s\n", serviceInfo.Image)
	fmt.Printf("Ports: %v\n", serviceInfo.Ports)
	fmt.Printf("ID: %s\n", serviceInfo.ID)
	fmt.Printf("Container Name: %s\n", serviceInfo.ContainerName)
	if serviceInfo.ConnectionString != "" {
		fmt.Printf("Connection String: %s\n", serviceInfo.ConnectionString)
	}
	return nil
}
