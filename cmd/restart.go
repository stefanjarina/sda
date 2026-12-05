package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/utils"
)

func newRestartCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "restart [service]",
		Short:             "Restart a service",
		Long:              `Restart the containers of a service (docker compose restart).`,
		Args:              bulkOrExactArgs,
		RunE:              runRestart,
		ValidArgsFunction: serviceCompletion{state: stateCreated}.complete,
	}
	addBulkFlags(cmd, "Restart")
	// --stopped stays registered so it fails with a hint to use start, but
	// is not offered in the help.
	_ = cmd.Flags().MarkHidden("stopped")
	return cmd
}

func runRestart(cmd *cobra.Command, args []string) error {
	sel := readBulkFlags(cmd)
	if sel.count() > 0 {
		if sel.stopped {
			return fmt.Errorf("cannot use --stopped with restart; use 'sda start --stopped' instead (or --running / --all)")
		}
		return runBulk(bulkSpec{sel: sel, verb: "restart", done: "restarted", yes: yesFlag(cmd), action: func(t bulkTarget) error {
			e, p, err := prepareService(t.name, nil)
			if err != nil {
				return err
			}
			return restartProject(e, p)
		}})
	}

	name := args[0]
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	st, err := e.StackOf(name)
	if err != nil {
		return fmt.Errorf("Failed to restart service '%s': %v", name, err)
	}
	if st.State == compose.StateNotCreated {
		return notCreatedError(name)
	}
	if err := restartProject(e, p); err != nil {
		return fmt.Errorf("Failed to restart service '%s': %v", name, err)
	}
	utils.Result(fmt.Sprintf("Service '%s' restarted", name))
	return nil
}

func restartProject(e *compose.Engine, p *compose.Project) error {
	if _, err := e.EnsureNetwork(p.Network); err != nil {
		return err
	}
	return e.Restart(p)
}
