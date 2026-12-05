package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/utils"
)

func newStartCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "start [service]",
		Short: "Start a created service, changing nothing",
		Long: `Start the containers of a service that already exists (docker compose start).
Nothing is created or recreated: use 'sda up' to create a service or apply
config changes.`,
		Args:              bulkOrExactArgs,
		RunE:              runStart,
		ValidArgsFunction: serviceCompletion{state: stateStartable}.complete,
	}
	addBulkFlags(cmd, "Start")
	return cmd
}

func runStart(cmd *cobra.Command, args []string) error {
	sel := readBulkFlags(cmd)
	if sel.count() > 0 {
		// --running is useful too: it includes partial stacks, whose
		// stopped members start.
		return runBulk(bulkSpec{sel: sel, verb: "start", done: "started", yes: yesFlag(cmd), action: func(t bulkTarget) error {
			e, p, err := prepareService(t.name, nil)
			if err != nil {
				return err
			}
			return startProject(e, p)
		}})
	}

	name := args[0]
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	st, err := e.StackOf(name)
	if err != nil {
		return fmt.Errorf("Failed to start service '%s': %v", name, err)
	}
	switch st.State {
	case compose.StateNotCreated:
		return notCreatedError(name)
	case compose.StateRunning:
		utils.Result(fmt.Sprintf("Service '%s' is already running", name))
		return nil
	}
	if err := startProject(e, p); err != nil {
		return fmt.Errorf("Failed to start service '%s': %v", name, err)
	}
	utils.Result(fmt.Sprintf("Service '%s' started", name))
	return nil
}

func startProject(e *compose.Engine, p *compose.Project) error {
	if _, err := e.EnsureNetwork(p.Network); err != nil {
		return err
	}
	return e.Start(p)
}
