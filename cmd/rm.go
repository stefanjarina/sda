package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/utils"
)

func newRmCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rm [service]",
		Short: "Remove a service's containers (and volumes with --volumes)",
		Long: `Remove the containers and the private network of a service (docker compose
down). The service folder and its override.env stay, so 'sda up' recreates it
with the same settings. --volumes also deletes its data. Port forwards of the
service are removed.

A project whose service folder was deleted ("(folder removed)" in sda ls) is
removed by name.`,
		Args:              bulkOrExactArgs,
		RunE:              runRm,
		ValidArgsFunction: serviceCompletion{state: stateCreated, withOrphans: true}.complete,
	}
	cmd.Flags().Bool("volumes", false, "Also remove the service's volumes (its data)")
	addBulkFlags(cmd, "Remove")
	return cmd
}

func runRm(cmd *cobra.Command, args []string) error {
	volumes, _ := cmd.Flags().GetBool("volumes")
	yes := yesFlag(cmd)
	sel := readBulkFlags(cmd)
	if sel.count() > 0 {
		return runBulk(bulkSpec{
			sel: sel, verb: "remove", done: "removed", orphans: true, yes: yes,
			prompt: func(names []string) string {
				q := fmt.Sprintf("Remove %s (%s)", sel.describe(), strings.Join(names, ", "))
				if volumes {
					q += " and their volumes"
				}
				return q + "? (Y/n): "
			},
			action: func(t bulkTarget) error {
				e, err := app.engine()
				if err != nil {
					return err
				}
				if t.orphan {
					err = e.DownProject(e.ProjectName(t.name), volumes)
				} else {
					var p *compose.Project
					if _, p, err = prepareService(t.name, nil); err == nil {
						err = e.Down(p, volumes)
					}
				}
				if err != nil {
					return err
				}
				removeForwards(e, t.name)
				return nil
			},
		})
	}

	name := args[0]
	e, err := app.engine()
	if err != nil {
		return err
	}
	orphan := false
	var p *compose.Project
	if _, err := installedService(name); err == nil {
		if _, p, err = prepareService(name, nil); err != nil {
			return err
		}
		st, err := e.StackOf(name)
		if err != nil {
			return fmt.Errorf("Failed to remove service '%s': %v", name, err)
		}
		if st.State == compose.StateNotCreated {
			utils.Result(fmt.Sprintf("Service '%s' is not created; nothing to remove", name))
			return nil
		}
	} else {
		// Not installed: an orphaned project of a deleted folder?
		st, stErr := e.StackOf(name)
		if stErr != nil || st.State == compose.StateNotCreated {
			return err
		}
		orphan = true
	}

	project := e.ProjectName(name)
	if !yes {
		question := fmt.Sprintf("Remove service '%s'? (Y/n): ", name)
		if volumes {
			vols, err := e.Volumes(project)
			if err != nil {
				return fmt.Errorf("Failed to list the volumes of '%s': %v", name, err)
			}
			if len(vols) > 0 {
				question = fmt.Sprintf("Remove service '%s' and its volumes (%s)? (Y/n): ", name, strings.Join(vols, ", "))
			} else {
				question = fmt.Sprintf("Remove service '%s' (it has no volumes)? (Y/n): ", name)
			}
		}
		if err := confirmOrCancel(question); err != nil {
			return err
		}
	}

	if orphan {
		err = e.DownProject(project, volumes)
	} else {
		err = e.Down(p, volumes)
	}
	if err != nil {
		return fmt.Errorf("Failed to remove service '%s': %v", name, err)
	}
	removeForwards(e, name)
	utils.Result(fmt.Sprintf("Service '%s' removed", name))
	return nil
}
