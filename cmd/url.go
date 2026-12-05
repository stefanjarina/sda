package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

func newURLCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "url <service> [endpoint]",
		Short: "Print a service's connection string / URL",
		Long: `Print the rendered URL of an endpoint (default: the first one) and nothing
else, for use in scripts:

  export DATABASE_URL=$(sda url postgres)

Ports are those the running service actually publishes. For a service that is
not running, the configured ports are used (with a note on stderr).`,
		Args:              cobra.RangeArgs(1, 2),
		RunE:              runURL,
		ValidArgsFunction: serviceCompletion{next: endpointArg(false)}.complete,
	}
	cmd.Flags().StringP("password", "p", "", "Password to render with (default: the service's SDA_PASSWORD)")
	return cmd
}

type urlResult struct {
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	URL      string `json:"url"`
}

func runURL(cmd *cobra.Command, args []string) error {
	name := args[0]
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	if len(p.Meta.Endpoints) == 0 {
		return fmt.Errorf("Service '%s' defines no endpoints", name)
	}
	epName := ""
	if len(args) > 1 {
		epName = args[1]
	}
	ep := p.Meta.Endpoint(epName)
	if ep == nil {
		return fmt.Errorf("Unknown endpoint '%s' of %s (endpoints: %s)", epName, name, strings.Join(endpointNames(p.Meta.Endpoints), ", "))
	}
	st, err := e.StackOf(name)
	if err != nil {
		return err
	}
	bindings, configured, err := serviceBindings(e, p, st)
	if err != nil {
		return err
	}
	if configured {
		_, _ = fmt.Fprintf(os.Stderr, "note: service '%s' is %s, showing configured ports\n", name, st.State)
	}
	password, _ := cmd.Flags().GetString("password")
	u, err := compose.Render(ep.URL, compose.RenderContext{Project: p, Member: ep.Member, Password: password, Bindings: bindings})
	if err != nil {
		return fmt.Errorf("Endpoint '%s' of %s: %v", ep.Name, name, err)
	}
	if utils.JSONMode() {
		utils.JSON(urlResult{Name: name, Endpoint: ep.Name, URL: u})
		return nil
	}
	fmt.Println(u)
	return nil
}

func endpointNames(eps []config.Endpoint) []string {
	names := make([]string, len(eps))
	for i, ep := range eps {
		names[i] = ep.Name
	}
	return names
}

// serviceBindings returns the host ports templates render with: the actual
// bindings of a running stack (compose ps), else the configured ports of the
// resolved model (configured = true).
func serviceBindings(e *compose.Engine, p *compose.Project, st *compose.Stack) ([]compose.PortBinding, bool, error) {
	if st.IsRunning() {
		containers, err := e.Ps(p)
		if err != nil {
			return nil, false, err
		}
		return compose.BindingsFromPs(containers), false, nil
	}
	ports, err := configuredPorts(e, p)
	if err != nil {
		return nil, true, err
	}
	return compose.BindingsFromPorts(ports), true, nil
}

// configuredPorts are the ports the resolved model publishes.
func configuredPorts(e *compose.Engine, p *compose.Project) ([]compose.PublishedPort, error) {
	resolved, err := e.ResolvedModel(p)
	if err != nil {
		return nil, err
	}
	return compose.PublishedPorts(resolved, nil), nil
}
