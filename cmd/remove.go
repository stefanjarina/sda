package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

func newRemoveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove [service]",
		Short: "Remove a service",
		Long:  `Remove a service`,
		Args:  bulkOrExactArgs,
		RunE:  runRemove,
	}
	cmd.Flags().Bool("volumes", false, "Remove also volumes")
	addBulkFlags(cmd, "Remove")
	return cmd
}

func removeConfirmMessage(name string, removeVolumes bool) string {
	if removeVolumes {
		return fmt.Sprintf("Remove service '%s' and all volumes? (Y/n): ", name)
	}
	return fmt.Sprintf("Remove service '%s'? (Y/n): ", name)
}

func runRemove(cmd *cobra.Command, args []string) error {
	removeVolumes, _ := cmd.Flags().GetBool("volumes")
	sel, yes := readBulkFlags(cmd)
	client, err := newDockerClient()
	if err != nil {
		return err
	}

	if sel.count() > 0 {
		return runBulkRemove(client, sel, yes, removeVolumes)
	}

	name := args[0]

	service := config.CONFIG.GetServiceByName(name)
	if service != nil && service.IsComposeService() {
		if !yes {
			if err := confirmOrCancel(removeConfirmMessage(name, removeVolumes)); err != nil {
				return err
			}
		}

		utils.Progress("Removing service '%s'...\n", name)
		if err := client.ComposeDown(*service, removeVolumes); err != nil {
			return fmt.Errorf("Failed to remove compose service '%s': %v", name, err)
		}
		utils.Result(fmt.Sprintf("Removed service '%s'", name))
		return nil
	}

	if err := requireContainer(client, name); err != nil {
		return err
	}

	if !yes {
		if err := confirmOrCancel(removeConfirmMessage(name, removeVolumes)); err != nil {
			return err
		}
	}

	utils.Progress("Removing service '%s'...\n", name)
	if err := client.Remove(name, removeVolumes); err != nil {
		return fmt.Errorf("Failed to remove service '%s': %v", name, err)
	}

	var volumeErr error
	if removeVolumes {
		volumes, err := client.GetNamedVolumesForService(service)
		if err != nil {
			return fmt.Errorf("Failed to resolve volumes: %v", err)
		}

		if len(volumes) == 0 {
			utils.Result(fmt.Sprintf("Removed service '%s'", name))
			return nil
		}

		confirmedVolumeRemove := yes
		if !yes {
			ok, err := confirm(fmt.Sprintf("Volumes to remove: %s. Proceed? (Y/n): ", strings.Join(volumes, ", ")))
			if err != nil {
				return err
			}
			confirmedVolumeRemove = ok
		}
		if confirmedVolumeRemove {
			volumeErr = client.RemoveVolumes(volumes)
		}
	}

	if volumeErr != nil {
		if utils.JSONMode() {
			utils.JSON(map[string]any{
				"ok":       true,
				"message":  fmt.Sprintf("Removed service '%s'", name),
				"warnings": []string{fmt.Sprintf("Failed to remove volumes: %v", volumeErr)},
			})
			return nil
		}
		utils.Result(fmt.Sprintf("Removed service '%s'", name))
		utils.Error(fmt.Sprintf("Failed to remove volumes: %v", volumeErr))
		return nil
	}
	utils.Result(fmt.Sprintf("Removed service '%s'", name))
	return nil
}

func runBulkRemove(client *docker.Api, sel bulkSelector, yes, removeVolumes bool) error {
	var allVolumes []string
	return runBulk(client, sel, bulkSpec{
		verb:    "remove",
		started: "Removed",
		empty:   "No services to remove",
		prompt:  "Remove",
		yes:     yes,
		volumes: removeVolumes,
		action: func(s docker.ServiceInfo) error {
			if s.Compose {
				svc, err := lookupConfiguredService(s.Name)
				if err != nil {
					return err
				}
				return client.ComposeDown(*svc, removeVolumes)
			}
			return client.Remove(s.Name, removeVolumes)
		},
		afterOK: func(s docker.ServiceInfo, o *bulkOutcome) {
			// compose down --volumes already removed the stack's volumes.
			if !removeVolumes || s.Compose {
				return
			}
			service := config.CONFIG.GetServiceByName(s.Name)
			if service == nil {
				return
			}
			volumes, err := client.GetNamedVolumesForService(service)
			if err != nil {
				o.warn(fmt.Sprintf("Failed to resolve volumes for '%s': %v", s.Name, err))
				return
			}
			allVolumes = append(allVolumes, volumes...)
		},
		afterAll: func(o *bulkOutcome) {
			if !removeVolumes || len(allVolumes) == 0 {
				return
			}
			confirmed := yes
			if !yes {
				ok, err := confirm(fmt.Sprintf("Volumes to remove: %s. Proceed? (Y/n): ", strings.Join(allVolumes, ", ")))
				if err != nil {
					o.warn(err.Error())
					return
				}
				confirmed = ok
			}
			if confirmed {
				if err := client.RemoveVolumes(allVolumes); err != nil {
					o.warn(fmt.Sprintf("Failed to remove volumes: %v", err))
				}
			}
		},
	})
}
