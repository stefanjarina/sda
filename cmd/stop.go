package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/utils"
)

func newStopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop [service]",
		Short: "Stop a running service",
		Long: `Stop the containers of a service (docker compose stop), keeping them and their
data. Port forwards of the service are removed.`,
		Args: bulkOrExactArgs,
		RunE: runStop,
	}
	addBulkFlags(cmd, "Stop")
	return cmd
}

func runStop(cmd *cobra.Command, args []string) error {
	sel := readBulkFlags(cmd)
	if sel.count() > 0 {
		if sel.stopped {
			return fmt.Errorf("cannot use --stopped with stop; services are already stopped (use --running or --all)")
		}
		return runBulk(bulkSpec{sel: sel, verb: "stop", done: "stopped", yes: yesFlag(cmd), action: func(t bulkTarget) error {
			e, p, err := prepareService(t.name, nil)
			if err != nil {
				return err
			}
			if err := e.Stop(p); err != nil {
				return err
			}
			removeForwards(e, t.name)
			return nil
		}})
	}

	name := args[0]
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	st, err := e.StackOf(name)
	if err != nil {
		return fmt.Errorf("Failed to stop service '%s': %v", name, err)
	}
	switch {
	case st.State == compose.StateNotCreated:
		return notCreatedError(name)
	case st.IsStopped():
		utils.Result(fmt.Sprintf("Service '%s' is already stopped", name))
		return nil
	}
	if err := e.Stop(p); err != nil {
		return fmt.Errorf("Failed to stop service '%s': %v", name, err)
	}
	removeForwards(e, name)
	utils.Result(fmt.Sprintf("Service '%s' stopped", name))
	return nil
}
