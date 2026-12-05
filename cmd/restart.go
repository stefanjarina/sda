package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

func newRestartCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "restart [service]",
		Short: "Restart a service",
		Long:  `Restart a service (docker restart for docker services, docker compose restart for compose services)`,
		Args:  bulkOrExactArgs,
		RunE:  runRestart,
	}
	addBulkFlags(cmd, "Restart")
	return cmd
}

func runRestart(cmd *cobra.Command, args []string) error {
	sel, yes := readBulkFlags(cmd)
	client, err := newDockerClient()
	if err != nil {
		return err
	}

	if sel.count() > 0 {
		return runBulk(client, sel, bulkSpec{
			verb:    "restart",
			started: "Restarted",
			empty:   "No services to restart",
			prompt:  "Restart",
			yes:     yes,
			action: func(s docker.ServiceInfo) error {
				if s.Compose {
					svc, err := lookupConfiguredService(s.Name)
					if err != nil {
						return err
					}
					return client.ComposeRestart(*svc)
				}
				return client.Restart(s.Name)
			},
		})
	}

	name := args[0]
	service, err := lookupConfiguredService(name)
	if err != nil {
		return err
	}
	if service.IsComposeService() {
		if err := client.ComposeRestart(*service); err != nil {
			return fmt.Errorf("Failed to restart compose service '%s': %v", name, err)
		}
		utils.Result(fmt.Sprintf("Restarted service '%s'", name))
		return nil
	}

	if err := requireContainer(client, name); err != nil {
		return err
	}
	if err := client.Restart(name); err != nil {
		return fmt.Errorf("Failed to restart service '%s': %v", name, err)
	}
	utils.Result(fmt.Sprintf("Restarted service '%s'", name))
	return nil
}
