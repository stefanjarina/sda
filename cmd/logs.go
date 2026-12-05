package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/docker"
)

func newLogsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logs [service]",
		Short: "Show service logs",
		Long:  `Show service logs`,
		Args:  cobra.ExactArgs(1),
		RunE:  runLogs,
	}
	cmd.Flags().BoolP("follow", "f", false, "Follow log output")
	cmd.Flags().Int("tail", 100, "Number of lines to show from the end")
	cmd.Flags().Bool("timestamps", false, "Show timestamps")
	return cmd
}

func runLogs(cmd *cobra.Command, args []string) error {
	name := args[0]

	follow, _ := cmd.Flags().GetBool("follow")
	tail, _ := cmd.Flags().GetInt("tail")
	timestamps, _ := cmd.Flags().GetBool("timestamps")
	logOptions := docker.LogsOptions{
		Follow:     follow,
		Tail:       tail,
		Timestamps: timestamps,
	}

	service, err := lookupConfiguredService(name)
	if err != nil {
		return err
	}
	client, err := newDockerClient()
	if err != nil {
		return err
	}

	if service.IsComposeService() {
		if err := client.ComposeLogs(*service, logOptions); err != nil {
			return fmt.Errorf("Failed to get logs: %v", err)
		}
		return nil
	}

	if err := requireContainer(client, name); err != nil {
		return err
	}
	if err := client.Logs(name, logOptions); err != nil {
		return fmt.Errorf("Failed to get logs: %v", err)
	}
	return nil
}
