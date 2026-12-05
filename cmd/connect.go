package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

func newConnectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "connect <service> [member]",
		Short: "Open a client shell (or the web UI) of a service",
		Long: `Run the service's client inside its container (e.g. psql, redis-cli), or open
its web UI in the browser with --web (or when it only has a web UI). Without a
member, the first connect entry of the service's sda.yaml is used.`,
		Args:              cobra.RangeArgs(1, 2),
		RunE:              runConnect,
		ValidArgsFunction: serviceCompletion{state: stateRunning, next: memberArg}.complete,
	}
	cmd.Flags().BoolP("web", "w", false, "Open the web UI in the browser")
	cmd.Flags().StringP("password", "p", "", "Password to render the command / URL with")
	return cmd
}

func runConnect(cmd *cobra.Command, args []string) error {
	name := args[0]
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	web, _ := cmd.Flags().GetBool("web")
	password, _ := cmd.Flags().GetString("password")
	var item *config.Connect
	member := ""
	if len(args) > 1 {
		if member, err = requireMember(p, args[1]); err != nil {
			return err
		}
		item = p.Meta.ConnectFor(member)
	} else if len(p.Meta.Connect) > 0 {
		item = defaultConnect(p.Meta.Connect, web)
		member = item.Member
	} else {
		member = p.Meta.Primary
	}
	if item == nil {
		return fmt.Errorf("No connect command for %s/%s (try: sda exec %s %s -- sh)", name, member, name, member)
	}

	st, err := e.StackOf(name)
	if err != nil {
		return err
	}
	if web || item.CLI == "" {
		if item.Web == "" {
			return fmt.Errorf("No web UI for %s/%s", name, member)
		}
		u, err := renderLiveURL(e, p, st, item.Web, member, password)
		if err != nil {
			return err
		}
		return openInBrowser(name, "", u)
	}

	if !st.MemberRunning(member) {
		if !st.IsRunning() {
			return notRunningError(name)
		}
		return fmt.Errorf("%s/%s is not running (sda up %s)", name, member, name)
	}
	line, err := compose.Render(item.CLI, compose.RenderContext{Project: p, Member: member, Password: password})
	if err != nil {
		return fmt.Errorf("Connect command of %s/%s: %v", name, member, err)
	}
	argv := compose.SplitArgs(line)
	if len(argv) == 0 {
		return fmt.Errorf("Connect command of %s/%s is empty", name, member)
	}
	if err := e.Exec(p, member, argv, stdioIsTerminal()); err != nil {
		if code, ok := compose.ExitCode(err); ok {
			return exitCodeError{code: code}
		}
		return fmt.Errorf("Failed to connect to service '%s': %v", name, err)
	}
	return nil
}

// defaultConnect picks the item used without a member argument: the first
// one, or with --web the first one that has a web UI (falling back to the
// first, which then reports that there is none).
func defaultConnect(items []config.Connect, web bool) *config.Connect {
	if web {
		for i := range items {
			if items[i].Web != "" {
				return &items[i]
			}
		}
	}
	return &items[0]
}

// renderLiveURL renders a web template against the running stack's ports.
func renderLiveURL(e *compose.Engine, p *compose.Project, st *compose.Stack, tmpl, member, password string) (string, error) {
	if !st.IsRunning() {
		return "", notRunningError(p.Service.Name)
	}
	containers, err := e.Ps(p)
	if err != nil {
		return "", err
	}
	u, err := compose.Render(tmpl, compose.RenderContext{Project: p, Member: member, Password: password, Bindings: compose.BindingsFromPs(containers)})
	if err != nil {
		return "", fmt.Errorf("URL of %s/%s: %v", p.Service.Name, member, err)
	}
	return u, nil
}

// openInBrowser opens url, then prints it (or emits it as JSON). Nothing is
// printed when the browser cannot be launched: the error carries the URL, and
// JSON mode keeps to one document.
func openInBrowser(name, endpoint, url string) error {
	if err := openURL(url); err != nil {
		return fmt.Errorf("Failed to open %s: %v", url, err)
	}
	if utils.JSONMode() {
		utils.JSON(urlResult{Name: name, Endpoint: endpoint, URL: url})
	} else {
		fmt.Printf("Opening %s\n", url)
	}
	return nil
}
