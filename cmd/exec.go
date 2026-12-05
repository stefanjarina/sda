package cmd

import (
	"fmt"
	"os"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/docker"
)

// stdioIsTerminal reports whether stdin and stdout are both terminals, i.e.
// whether `docker exec` should allocate a pseudo-TTY. Tests replace it.
var stdioIsTerminal = func() bool {
	isTerm := func(f *os.File) bool {
		return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
	}
	return isTerm(os.Stdin) && isTerm(os.Stdout)
}

func newExecCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "exec [service] -- [command...]",
		Short: "Run a command inside a running service container",
		Long: `Run an ad-hoc command inside a running service container, without looking up
its prefixed container name. Put the command after '--' so its flags are not
read as sda flags. A TTY is allocated only when stdin and stdout are terminals,
so input can be piped in. sda exits with the command's exit code.`,
		Example: `  sda exec postgres -- psql -U postgres -c '\l'
  sda exec redis -- redis-cli ping
  sda exec postgres -- psql -U postgres < dump.sql`,
		Args: execArgs,
		RunE: runExec,
	}
}

func execArgs(cmd *cobra.Command, args []string) error {
	if dash := cmd.ArgsLenAtDash(); dash > 1 {
		return fmt.Errorf("expected exactly one service before '--', got %d", dash)
	}
	if len(args) == 0 {
		return fmt.Errorf("requires a service and a command (sda exec <service> -- <command...>)")
	}
	if len(args) < 2 {
		return fmt.Errorf("requires a command to run (sda exec %s -- <command...>)", args[0])
	}
	return nil
}

func runExec(cmd *cobra.Command, args []string) error {
	name, command := args[0], args[1:]

	service, err := lookupConfiguredService(name)
	if err != nil {
		return err
	}
	if service.IsComposeService() {
		return fmt.Errorf("Service '%s' is a compose service. Exec is not yet supported for compose services", name)
	}

	client, err := newDockerClient()
	if err != nil {
		return err
	}
	info, found, err := client.Find(name)
	if err != nil {
		return fmt.Errorf("Failed to check if service '%s' exists: %v", name, err)
	}
	if !found {
		return fmt.Errorf("Service '%s' not found", name)
	}
	if info.State != "running" {
		return fmt.Errorf("Service '%s' is not running (start it with 'sda start %s')", name, name)
	}

	if err := client.Exec(name, command, stdioIsTerminal()); err != nil {
		// The command ran and its output was shown: pass its status through.
		if code, ok := docker.ExitCode(err); ok {
			return exitCodeError{code: code}
		}
		return fmt.Errorf("Failed to exec in service '%s': %v", name, err)
	}
	return nil
}
