package cmd

import (
	"fmt"
	"os"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
)

// stdioIsTerminal reports whether stdin and stdout are both terminals, i.e.
// whether `docker compose exec` may allocate a pseudo-TTY. Tests replace it.
var stdioIsTerminal = func() bool {
	isTerm := func(f *os.File) bool {
		return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
	}
	return isTerm(os.Stdin) && isTerm(os.Stdout)
}

func newExecCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "exec <service> [member] -- <command...>",
		Short: "Run a command inside a running service container",
		Long: `Run an ad-hoc command inside a running member of a service (default: its
primary member). Put the command after '--' so its flags are not read as sda
flags. A TTY is allocated only when stdin and stdout are terminals, so input
can be piped in. sda exits with the command's exit code.`,
		Example: `  sda exec postgres -- psql -U postgres -c '\l'
  sda exec redis -- redis-cli ping
  sda exec supabase db -- psql -U postgres < dump.sql`,
		Args:              execArgs,
		RunE:              runExec,
		ValidArgsFunction: completeExec,
	}
}

func execArgs(cmd *cobra.Command, args []string) error {
	dash := cmd.ArgsLenAtDash()
	if dash < 0 {
		return fmt.Errorf("put the command after '--' (sda exec <service> [member] -- <command...>)")
	}
	if dash == 0 || dash > 2 {
		return fmt.Errorf("expected a service and an optional member before '--', got %d arguments", dash)
	}
	if len(args) == dash {
		return fmt.Errorf("requires a command to run (sda exec %s -- <command...>)", args[0])
	}
	return nil
}

func runExec(cmd *cobra.Command, args []string) error {
	dash := cmd.ArgsLenAtDash()
	name, command := args[0], args[dash:]
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	member := ""
	if dash == 2 {
		member = args[1]
	}
	if member, err = requireMember(p, member); err != nil {
		return err
	}
	st, err := e.StackOf(name)
	if err != nil {
		return err
	}
	if !st.MemberRunning(member) {
		if !st.IsRunning() {
			return notRunningError(name)
		}
		return fmt.Errorf("%s/%s is not running (sda up %s)", name, member, name)
	}
	if err := e.Exec(p, member, command, stdioIsTerminal()); err != nil {
		// The command ran and its output was shown: pass its status through.
		if code, ok := compose.ExitCode(err); ok {
			return exitCodeError{code: code}
		}
		return fmt.Errorf("Failed to exec in service '%s': %v", name, err)
	}
	return nil
}
