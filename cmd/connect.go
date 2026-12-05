package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newConnectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "connect [service]",
		Short: "Connects to a service",
		Long:  `Connects to a service via cli or opens a web browser if available`,
		Args:  cobra.ExactArgs(1),
		RunE:  runConnect,
	}
	cmd.Flags().BoolP("web", "w", false, "Open web browser instead of CLI")
	cmd.Flags().StringP("password", "p", "", "Password to use")
	return cmd
}

func runConnect(cmd *cobra.Command, args []string) error {
	name := args[0]

	service, err := lookupConfiguredService(name)
	if err != nil {
		return err
	}
	if service.IsComposeService() {
		return fmt.Errorf("Service '%s' is a compose service. Connect is not yet supported for compose services", name)
	}

	client, err := newDockerClient()
	if err != nil {
		return err
	}
	if err := requireContainer(client, name); err != nil {
		return err
	}

	password, _ := cmd.Flags().GetString("password")
	web, _ := cmd.Flags().GetBool("web")
	if err := client.Connect(name, password, web); err != nil {
		return fmt.Errorf("Failed to connect to service '%s': %v", name, err)
	}
	return nil
}
