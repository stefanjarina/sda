package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

func newUpCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "up [service]",
		Short: "Create and start a service, or apply config changes to it",
		Long: `Bring a service to "running" from any state (docker compose up --wait):
create it if needed, start what is stopped and recreate only the members whose
image or config changed. Safe to run repeatedly. A catalog service that is not
installed yet is installed first.

--port, --env, --network, --password and --version are saved in the service's
override.env, so later commands (and a later 'up --recreate') reuse them. Drop
them with 'sda config edit <service> --env'.

Without a service, lists the installed services (like 'sda ls -a').`,
		Example: `  sda up postgres
  sda up postgres --port 5433:5432 --password secret
  sda up postgres --recreate --volumes -y   # start over with empty data`,
		Args:              cobra.MaximumNArgs(1),
		RunE:              runUp,
		ValidArgsFunction: serviceCompletion{withCatalog: true}.complete,
	}
	f := cmd.Flags()
	f.Bool("no-start", false, "Create (or update) the containers without starting them")
	f.Bool("recreate", false, "Recreate every container even if nothing changed")
	f.Bool("volumes", false, "With --recreate: delete the service's volumes first (data is lost)")
	f.Bool("no-wait", false, "Do not wait for healthchecks / the running state")
	f.Bool("pull", false, "Pull the images first")
	f.StringArray("port", nil, "Publish a container port on another host port: [IP:]HOST:CONTAINER[@member] (repeatable)")
	f.Bool("random-port", false, "Publish clashing host ports on random free ports (portConflict: random for this run)")
	f.StringArrayP("env", "e", nil, "Set a compose variable KEY=VALUE in override.env (repeatable). It reaches a container only if the compose file references ${KEY}")
	f.StringP("network", "n", "", "Shared network to join (saved as SDA_NETWORK)")
	f.StringP("password", "p", "", "Password (saved as SDA_PASSWORD)")
	f.String("version", "", "Image tag (saved as SDA_VERSION)")
	return cmd
}

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// upFlags are the parsed and validated flags of up.
type upFlags struct {
	noStart, recreate, volumes, noWait, pull, randomPort bool
	ports                                                []compose.PortRequest
	// vars are the variables to persist (--env, --network, --password, --version).
	vars    map[string]string
	version bool
}

func readUpFlags(cmd *cobra.Command) (upFlags, error) {
	f := cmd.Flags()
	var u upFlags
	u.noStart, _ = f.GetBool("no-start")
	u.recreate, _ = f.GetBool("recreate")
	u.volumes, _ = f.GetBool("volumes")
	u.noWait, _ = f.GetBool("no-wait")
	u.pull, _ = f.GetBool("pull")
	u.randomPort, _ = f.GetBool("random-port")
	if u.volumes && !u.recreate {
		return u, fmt.Errorf("--volumes requires --recreate")
	}
	ports, _ := f.GetStringArray("port")
	for _, s := range ports {
		r, err := compose.ParsePortFlag(s)
		if err != nil {
			return u, err
		}
		u.ports = append(u.ports, r)
	}
	u.vars = map[string]string{}
	envs, _ := f.GetStringArray("env")
	for _, kv := range envs {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !envKeyRe.MatchString(k) {
			return u, fmt.Errorf("invalid --env %q: use KEY=VALUE", kv)
		}
		u.vars[k] = v
	}
	if f.Changed("network") {
		n, _ := f.GetString("network")
		if err := config.ValidateNetworkName(n); err != nil {
			return u, fmt.Errorf("--network: %v", err)
		}
		u.vars[compose.VarNetwork] = n
	}
	if f.Changed("password") {
		pw, _ := f.GetString("password")
		u.vars[compose.VarPassword] = pw
	}
	if f.Changed("version") {
		v, _ := f.GetString("version")
		if v == "" {
			return u, fmt.Errorf("--version must not be empty")
		}
		u.vars[compose.VarVersion] = v
		u.version = true
	}
	return u, nil
}

// upPort is one published port in up's JSON output.
type upPort struct {
	Member    string `json:"member"`
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Remapped  bool   `json:"remapped"`
}

type upResult struct {
	Name      string                     `json:"name"`
	Installed bool                       `json:"installed"`
	Created   bool                       `json:"created"`
	Started   bool                       `json:"started"`
	Recreated []string                   `json:"recreated"`
	Ports     []upPort                   `json:"ports"`
	Endpoints []compose.RenderedEndpoint `json:"endpoints"`
	Warnings  []string                   `json:"warnings,omitempty"`
}

func runUp(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return listInstalled(cmd)
	}
	name := args[0]
	flags, err := readUpFlags(cmd)
	if err != nil {
		return err
	}

	// 1. Resolve the service, installing a catalog service on demand.
	res := upResult{Name: name, Recreated: []string{}, Ports: []upPort{}, Endpoints: []compose.RenderedEndpoint{}}
	if _, err := installedService(name); err != nil {
		var notInstalled *config.NotInstalledError
		if !errors.As(err, &notInstalled) {
			return err
		}
		if _, err := app.store.Install(name); err != nil {
			return fmt.Errorf("Failed to install '%s' from the catalog: %v", name, err)
		}
		svc, ok := config.LoadService(app.global.Dir, name)
		if !ok {
			return fmt.Errorf("Failed to install '%s' from the catalog: no compose file", name)
		}
		app.services = append(app.services, svc)
		res.Installed = true
		if !utils.JSONMode() {
			fmt.Printf("Installed '%s' from the catalog\n", name)
		}
	}

	fail := func(err error) error {
		if errors.Is(err, errCancelled) {
			return err
		}
		return fmt.Errorf("Failed to start service '%s': %v", name, err)
	}

	// Flag values win over override.env for this run (network, generated
	// override, variables) and are persisted in step 4.
	e, p, err := prepareService(name, flags.vars)
	if err != nil {
		return fail(err)
	}

	// 3. Status before.
	before, err := e.StackOf(name)
	if err != nil {
		return fail(err)
	}
	exists := before.State != compose.StateNotCreated
	if flags.noStart && before.IsRunning() {
		return fmt.Errorf("Service '%s' is running; stop it first or drop --no-start", name)
	}

	// 4. Persist flag values.
	if err := p.Persist(flags.vars); err != nil {
		return fail(err)
	}
	if flags.version && !referencesVariable(p.Service, compose.VarVersion) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("--version has no effect: the compose files of '%s' do not use ${%s}", name, compose.VarVersion))
	}
	if len(flags.ports) > 0 {
		resolved, err := e.ResolvedModel(p)
		if err != nil {
			return fail(err)
		}
		raw, err := e.RawModel(p)
		if err != nil {
			return fail(err)
		}
		vars, err := compose.PortRequestVars(p, compose.PublishedPorts(resolved, raw), flags.ports)
		if err != nil {
			return err
		}
		if err := p.Persist(vars); err != nil {
			return fail(err)
		}
	}

	// 5. Shared network.
	if _, err := e.EnsureNetwork(p.Network); err != nil {
		return fail(err)
	}

	// 6. Pull.
	if flags.pull {
		if err := e.Pull(p); err != nil {
			return fail(err)
		}
	}

	// 7. Start over without data.
	if flags.recreate && flags.volumes && exists {
		if !yesFlag(cmd) {
			vols, err := e.Volumes(p.Name)
			if err != nil {
				return fail(err)
			}
			question := fmt.Sprintf("Recreate service '%s' and delete its volumes (%s)? (Y/n): ", name, strings.Join(vols, ", "))
			if len(vols) == 0 {
				question = fmt.Sprintf("Recreate service '%s' (it has no volumes)? (Y/n): ", name)
			}
			if err := confirmOrCancel(question); err != nil {
				return err
			}
		}
		if err := e.Down(p, true); err != nil {
			return fail(err)
		}
	}

	// 8. Ports.
	var ports []compose.PublishedPort
	var remaps []compose.Remap
	if !flags.noStart {
		strategy := p.Meta.PortConflictOr(app.global.PortConflict)
		if flags.randomPort {
			strategy = config.PortConflictRandom
		}
		ports, remaps, err = e.ResolvePorts(p, strategy)
		if err != nil {
			return fail(err)
		}
		for _, r := range remaps {
			if !utils.JSONMode() {
				fmt.Println(r.String())
			}
		}
	}

	// 9. Compose.
	opts := compose.UpOptions{NoStart: flags.noStart, ForceRecreate: flags.recreate && exists, Wait: !flags.noWait}
	if err := e.Up(p, opts); err != nil {
		return fail(err)
	}

	// 10. Result.
	after, err := e.StackOf(name)
	if err != nil {
		return fail(err)
	}
	if exists {
		res.Recreated = recreatedMembers(before, after)
	}
	res.Created = !exists
	res.Started = !flags.noStart
	for _, pp := range ports {
		up := upPort{Member: pp.Member, Host: pp.Host, Container: pp.Container}
		for _, r := range remaps {
			if r.Member == pp.Member && r.Container == pp.Container {
				up.Remapped = true
			}
		}
		res.Ports = append(res.Ports, up)
	}
	if !flags.noStart {
		eps, err := compose.RenderEndpoints(p, compose.BindingsFromPorts(ports), "")
		if eps != nil {
			res.Endpoints = eps
		}
		if err != nil {
			res.Warnings = append(res.Warnings, err.Error())
		}
	}

	if utils.JSONMode() {
		utils.JSON(res)
		return nil
	}
	for _, w := range res.Warnings {
		warnf("%s", w)
	}
	fmt.Println(upMessage(name, before, res, flags.noStart))
	for _, ep := range res.Endpoints {
		fmt.Printf("  %s: %s\n", ep.Name, ep.URL)
	}
	return nil
}

// upMessage is the outcome line of up.
func upMessage(name string, before *compose.Stack, res upResult, noStart bool) string {
	recreated := ""
	if len(res.Recreated) > 0 {
		recreated = fmt.Sprintf(" (recreated: %s)", strings.Join(res.Recreated, ", "))
	}
	switch {
	case res.Created && noStart:
		return fmt.Sprintf("Service '%s' created (not started)", name)
	case res.Created:
		return fmt.Sprintf("Service '%s' created and started", name)
	case noStart && recreated != "":
		return fmt.Sprintf("Service '%s' updated, not started%s", name, recreated)
	case noStart:
		return fmt.Sprintf("Service '%s' is up to date (not started)", name)
	case before.State == compose.StateRunning && recreated != "":
		return fmt.Sprintf("Service '%s' updated%s", name, recreated)
	case before.State == compose.StateRunning:
		return fmt.Sprintf("Service '%s' is up to date", name)
	default:
		return fmt.Sprintf("Service '%s' started%s", name, recreated)
	}
}

// referencesVariable reports whether the service's compose files mention
// the variable (the raw model is built from them).
func referencesVariable(svc config.Service, name string) bool {
	for _, f := range []string{svc.ComposeFile, svc.OverrideFile} {
		if f == "" {
			continue
		}
		if data, err := os.ReadFile(f); err == nil && bytes.Contains(data, []byte(name)) {
			return true
		}
	}
	return false
}
