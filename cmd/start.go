package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

func newStartCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "start [service]",
		Short: "Start a service",
		Long:  `Start a service`,
		Args:  bulkOrExactArgs,
		RunE:  runStart,
	}
	addBulkFlags(cmd, "Start")
	return cmd
}

func runStart(cmd *cobra.Command, args []string) error {
	sel, yes := readBulkFlags(cmd)
	client, err := newDockerClient()
	if err != nil {
		return err
	}

	if sel.count() > 0 {
		return runBulk(client, sel, bulkSpec{
			verb:    "start",
			started: "Started",
			empty:   "No services to start",
			prompt:  "Start",
			yes:     yes,
			action: func(s docker.ServiceInfo) error {
				if s.Compose {
					svc, err := lookupConfiguredService(s.Name)
					if err != nil {
						return err
					}
					return client.ComposeStart(*svc)
				}
				return client.Start(s.Name)
			},
		})
	}

	name := args[0]
	service, err := lookupConfiguredService(name)
	if err != nil {
		return err
	}
	if service.IsComposeService() {
		if err := client.ComposeStart(*service); err != nil {
			return fmt.Errorf("Failed to start compose service '%s': %v", name, err)
		}
		utils.Result(fmt.Sprintf("Started service '%s'", name))
		return nil
	}

	if err := requireContainer(client, name); err != nil {
		return err
	}
	if err := client.Start(name); err != nil {
		return fmt.Errorf("Failed to start service '%s': %v", name, err)
	}
	utils.Result(fmt.Sprintf("Started service '%s'", name))
	return nil
}
