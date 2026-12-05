package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

func newStopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop [service]",
		Short: "Stop a service",
		Long:  `Stop a service`,
		Args:  bulkOrExactArgs,
		RunE:  runStop,
	}
	addBulkFlags(cmd, "Stop")
	return cmd
}

func runStop(cmd *cobra.Command, args []string) error {
	sel, yes := readBulkFlags(cmd)
	client, err := newDockerClient()
	if err != nil {
		return err
	}

	if sel.count() > 0 {
		return runBulk(client, sel, bulkSpec{
			verb:    "stop",
			started: "Stopped",
			empty:   "No services to stop",
			prompt:  "Stop",
			yes:     yes,
			action: func(s docker.ServiceInfo) error {
				if s.Compose {
					svc, err := lookupConfiguredService(s.Name)
					if err != nil {
						return err
					}
					return client.ComposeStop(*svc)
				}
				return client.Stop(s.Name)
			},
		})
	}

	name := args[0]
	service, err := lookupConfiguredService(name)
	if err != nil {
		return err
	}
	if service.IsComposeService() {
		if err := client.ComposeStop(*service); err != nil {
			return fmt.Errorf("Failed to stop compose service '%s': %v", name, err)
		}
		utils.Result(fmt.Sprintf("Stopped service '%s'", name))
		return nil
	}

	if err := requireContainer(client, name); err != nil {
		return err
	}
	if err := client.Stop(name); err != nil {
		return fmt.Errorf("Failed to stop service '%s': %v", name, err)
	}
	utils.Result(fmt.Sprintf("Stopped service '%s'", name))
	return nil
}
