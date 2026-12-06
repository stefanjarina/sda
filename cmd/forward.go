package cmd

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/utils"
)

func newForwardCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "forward <service> <member> <port>[:<hostPort>]",
		Short: "Forward a host port to a member's port (temporary access to internal members)",
		Long: `Make a member's port reachable on 127.0.0.1 without touching compose files,
through a small socat container on the member's private network. Nothing is
persisted: the forward goes away with 'sda forward rm', 'sda stop' or 'sda rm'.

A clashing host port follows the service's portConflict setting. Tools running in Docker
reach a forward through host.docker.internal:<hostPort>.`,
		Example: `  sda forward supabase db 5432          # 127.0.0.1:5432 -> db:5432
  sda forward supabase db 5432:15432    # 127.0.0.1:15432 -> db:5432
  sda forward ls
  sda forward rm supabase`,
		Args:              cobra.ExactArgs(3),
		RunE:              runForward,
		ValidArgsFunction: completeForward,
	}
	cmd.Flags().BoolP("attach", "a", false, "Run in the foreground; Ctrl+C stops the forward")
	cmd.AddCommand(newForwardLsCmd(), newForwardRmCmd())
	return cmd
}

func parseForwardPort(s string) (port, hostPort int, err error) {
	invalid := fmt.Errorf("invalid port %q: use <port> or <port>:<hostPort>", s)
	p, h, hasHost := strings.Cut(s, ":")
	if port, err = strconv.Atoi(p); err != nil || port < 1 || port > 65535 {
		return 0, 0, invalid
	}
	if hasHost {
		if hostPort, err = strconv.Atoi(h); err != nil || hostPort < 1 || hostPort > 65535 {
			return 0, 0, invalid
		}
	}
	return port, hostPort, nil
}

func runForward(cmd *cobra.Command, args []string) error {
	name, member := args[0], args[1]
	port, hostPort, err := parseForwardPort(args[2])
	if err != nil {
		return err
	}
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	if _, err := requireMember(p, member); err != nil {
		return err
	}
	st, err := e.StackOf(name)
	if err != nil {
		return err
	}
	attach, _ := cmd.Flags().GetBool("attach")
	opts := compose.ForwardOptions{Member: member, Port: port, HostPort: hostPort, Attach: attach, Strategy: p.Meta.PortConflictOr(app.global.PortConflict)}
	if attach && !utils.JSONMode() {
		// Announced once every check passed and the host port is resolved,
		// right before the forward blocks in the foreground.
		opts.OnReady = func(f *compose.Forward) {
			fmt.Printf("Forwarding 127.0.0.1:%d -> %s/%s:%d (Ctrl+C to stop)\n", f.HostPort, name, member, port)
		}
	}
	fwd, err := e.StartForward(p, st, opts)
	if err != nil {
		if code, ok := compose.ExitCode(err); ok && attach {
			// Ctrl+C ends an attached forward: not a failure worth a message.
			if code == 130 || code == 143 {
				return nil
			}
		}
		return fmt.Errorf("Failed to forward %s/%s:%d: %v", name, member, port, err)
	}
	if attach {
		return nil
	}
	if utils.JSONMode() {
		utils.JSON(fwd)
		return nil
	}
	fmt.Printf("Forwarding 127.0.0.1:%d -> %s/%s:%d (sda forward rm %s %s)\n", fwd.HostPort, name, member, port, name, member)
	return nil
}

func newForwardLsCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "ls",
		Short:             "List port forwards",
		Args:              cobra.NoArgs,
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := app.engine()
			if err != nil {
				return err
			}
			fwds, err := e.ListForwards()
			if err != nil {
				return fmt.Errorf("Failed to list forwards: %v", err)
			}
			if fwds == nil {
				fwds = []compose.Forward{}
			}
			if utils.JSONMode() {
				utils.JSON(fwds)
				return nil
			}
			if len(fwds) == 0 {
				fmt.Println("No forwards.")
				return nil
			}
			rows := [][]tableCell{{{Text: "SERVICE"}, {Text: "MEMBER"}, {Text: "FORWARD"}, {Text: "AGE"}}}
			for _, f := range fwds {
				rows = append(rows, []tableCell{{Text: f.Service}, {Text: f.Member}, {Text: f.String()}, {Text: f.Age}})
			}
			return renderTable(os.Stdout, rows)
		},
	}
}

func newForwardRmCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rm <service> [member] [port] | --all",
		Short: "Remove port forwards",
		Args: func(cmd *cobra.Command, args []string) error {
			all, _ := cmd.Flags().GetBool("all")
			if all {
				if len(args) > 0 {
					return fmt.Errorf("cannot specify a service with --all")
				}
				return nil
			}
			return cobra.RangeArgs(1, 3)(cmd, args)
		},
		RunE:              runForwardRm,
		ValidArgsFunction: completeForwardRm,
	}
	cmd.Flags().Bool("all", false, "Remove every forward")
	return cmd
}

func runForwardRm(cmd *cobra.Command, args []string) error {
	var filter compose.ForwardFilter
	if len(args) > 0 {
		filter.Service = args[0]
	}
	if len(args) > 1 {
		filter.Member = args[1]
	}
	if len(args) > 2 {
		port, err := strconv.Atoi(args[2])
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("invalid port %q", args[2])
		}
		filter.Port = port
	}
	e, err := app.engine()
	if err != nil {
		return err
	}
	removed, err := e.RemoveForwards(filter)
	if err != nil {
		return fmt.Errorf("Failed to remove forwards: %v", err)
	}
	if removed == nil {
		removed = []compose.Forward{}
	}
	if utils.JSONMode() {
		utils.JSON(removed)
		return nil
	}
	if len(removed) == 0 {
		fmt.Println("No matching forwards.")
		return nil
	}
	for _, f := range removed {
		fmt.Printf("Removed forward %s/%s (%s)\n", f.Service, f.Member, f.String())
	}
	return nil
}
