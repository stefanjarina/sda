package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
)

func newOpenCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "open <service> [endpoint]",
		Short: "Open a service in the browser",
		Long: `Open a running service in the browser. Without an endpoint: its web UI (as
'sda connect --web'), else its first http(s) endpoint. With an endpoint: that
endpoint's URL, which must be http:// or https://.`,
		Args:              cobra.RangeArgs(1, 2),
		RunE:              runOpen,
		ValidArgsFunction: serviceCompletion{state: stateRunning, next: endpointArg(true)}.complete,
	}
	cmd.Flags().StringP("password", "p", "", "Password to render the URL with")
	return cmd
}

func isWebURL(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")
}

func runOpen(cmd *cobra.Command, args []string) error {
	name := args[0]
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	password, _ := cmd.Flags().GetString("password")
	epName := ""
	if len(args) > 1 {
		epName = args[1]
		if p.Meta.Endpoint(epName) == nil {
			var web []string
			for _, ep := range p.Meta.Endpoints {
				if isWebURL(ep.URL) {
					web = append(web, ep.Name)
				}
			}
			if len(web) == 0 {
				return fmt.Errorf("Unknown endpoint '%s' of %s (it has no web endpoints)", epName, name)
			}
			return fmt.Errorf("Unknown endpoint '%s' of %s (web endpoints: %s)", epName, name, strings.Join(web, ", "))
		}
	}

	st, err := e.StackOf(name)
	if err != nil {
		return err
	}
	if !st.IsRunning() {
		return notRunningError(name)
	}
	containers, err := e.Ps(p)
	if err != nil {
		return err
	}
	render := func(tmpl, member string) (string, error) {
		return compose.Render(tmpl, compose.RenderContext{Project: p, Member: member, Password: password, Bindings: compose.BindingsFromPs(containers)})
	}

	if epName != "" {
		ep := p.Meta.Endpoint(epName)
		u, err := render(ep.URL, ep.Member)
		if err != nil {
			return fmt.Errorf("Endpoint '%s' of %s: %v", ep.Name, name, err)
		}
		if !isWebURL(u) {
			return fmt.Errorf("Endpoint '%s' of %s is not a web URL (%s); use sda url %s %s", ep.Name, name, u, name, ep.Name)
		}
		return openInBrowser(name, ep.Name, u)
	}

	for _, c := range p.Meta.Connect {
		if c.Web != "" {
			u, err := render(c.Web, c.Member)
			if err != nil {
				return fmt.Errorf("URL of %s/%s: %v", name, c.Member, err)
			}
			return openInBrowser(name, "", u)
		}
	}
	for _, ep := range p.Meta.Endpoints {
		if u, err := render(ep.URL, ep.Member); err == nil && isWebURL(u) {
			return openInBrowser(name, ep.Name, u)
		}
	}
	return fmt.Errorf("Service '%s' has nothing to open", name)
}
