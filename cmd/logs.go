package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
)

func newLogsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logs <service> [member]",
		Short: "Show the logs of a service",
		Long: `Show the logs of a service (docker compose logs): every member, prefixed with
its name, or only the given member. The output is a raw stream, also with --json.`,
		Args:              cobra.RangeArgs(1, 2),
		RunE:              runLogs,
		ValidArgsFunction: serviceCompletion{state: stateCreated, next: memberArg}.complete,
	}
	cmd.Flags().BoolP("follow", "f", false, "Follow log output")
	cmd.Flags().Int("tail", 100, "Number of lines to show from the end of the logs (-1 = all)")
	cmd.Flags().Bool("timestamps", false, "Show timestamps")
	return cmd
}

func runLogs(cmd *cobra.Command, args []string) error {
	name := args[0]
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	member := ""
	if len(args) > 1 {
		if member, err = requireMember(p, args[1]); err != nil {
			return err
		}
	}
	st, err := e.StackOf(name)
	if err != nil {
		return fmt.Errorf("Failed to get logs of service '%s': %v", name, err)
	}
	if st.State == compose.StateNotCreated {
		return notCreatedError(name)
	}
	follow, _ := cmd.Flags().GetBool("follow")
	tail, _ := cmd.Flags().GetInt("tail")
	timestamps, _ := cmd.Flags().GetBool("timestamps")
	if err := e.Logs(p, compose.LogsOptions{Member: member, Follow: follow, Tail: tail, Timestamps: timestamps}); err != nil {
		return fmt.Errorf("Failed to get logs of service '%s': %v", name, err)
	}
	return nil
}
