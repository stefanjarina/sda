package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/utils"
)

func newUpdateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update [service]",
		Short: "Pull the latest images and recreate what changed, keeping data",
		Long: `Pull the images of a service (docker compose pull), then recreate only the
members whose image or config changed. A running service keeps running
(compose up --wait); a stopped one stays stopped (compose create). Volumes are
kept.

Changing the password or network needs 'sda up --recreate --password/--network'.`,
		Args:              bulkOrExactArgs,
		RunE:              runUpdate,
		ValidArgsFunction: serviceCompletion{state: stateCreated}.complete,
	}
	addBulkFlags(cmd, "Update", "all", "running")
	return cmd
}

type updateResult struct {
	Name      string   `json:"name"`
	Recreated []string `json:"recreated"`
}

func runUpdate(cmd *cobra.Command, args []string) error {
	sel := readBulkFlags(cmd)
	if sel.count() > 0 {
		return runBulk(bulkSpec{sel: sel, verb: "update", done: "updated", yes: yesFlag(cmd), action: func(t bulkTarget) error {
			_, err := updateService(t.name)
			return err
		}})
	}

	name := args[0]
	recreated, err := updateService(name)
	if err != nil {
		return err
	}
	if utils.JSONMode() {
		utils.JSON(updateResult{Name: name, Recreated: recreated})
		return nil
	}
	if len(recreated) == 0 {
		fmt.Printf("Service '%s' is up to date\n", name)
		return nil
	}
	fmt.Printf("Service '%s' updated (recreated: %s)\n", name, strings.Join(recreated, ", "))
	return nil
}

// updateService pulls and recreates changed members, returning them.
func updateService(name string) ([]string, error) {
	e, p, err := prepareService(name, nil)
	if err != nil {
		return nil, err
	}
	fail := func(err error) ([]string, error) {
		return nil, fmt.Errorf("Failed to update service '%s': %v", name, err)
	}
	before, err := e.StackOf(name)
	if err != nil {
		return fail(err)
	}
	if before.State == compose.StateNotCreated {
		return nil, notCreatedError(name)
	}
	if _, err := e.EnsureNetwork(p.Network); err != nil {
		return fail(err)
	}
	if err := e.Pull(p); err != nil {
		return fail(err)
	}
	opts := compose.UpOptions{NoStart: !before.IsRunning(), Wait: true}
	if err := e.Up(p, opts); err != nil {
		return fail(err)
	}
	after, err := e.StackOf(name)
	if err != nil {
		return fail(err)
	}
	return recreatedMembers(before, after), nil
}
