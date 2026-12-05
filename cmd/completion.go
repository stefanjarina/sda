package cmd

import (
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
)

// Shell completion. Cobra provides the `completion` command (bash, zsh,
// fish, powershell) and the hidden `__complete` command the scripts call on
// TAB; the functions here are the ValidArgsFunctions that make service,
// member and endpoint arguments complete dynamically.
//
// Completion never writes anything: it does not run the first-run setup
// (no config directory is created on TAB), prints no warnings, and when
// Docker is unreachable a state filter falls back to every installed
// service rather than offering nothing.

// completing is set while a completion request loads the config, so warnf
// stays silent (stderr would end up in the shell).
var completing bool

// completionLine is the argument list sda was run with. cmd.ArgsLenAtDash()
// cannot tell whether "--" was typed during completion (cobra parses the
// line twice, once with an extra "--", and pflag keeps the first result),
// so dashTyped looks at the words themselves.
var completionLine []string

// dashTyped reports whether a "--" precedes the word being completed.
func dashTyped() bool {
	if len(completionLine) < 2 {
		return false
	}
	return slices.Contains(completionLine[:len(completionLine)-1], "--")
}

// isCompletionCmd reports whether cmd is cobra's `completion` command (or
// one of its shell subcommands) or the hidden `__complete` request, which
// need no loaded config.
func isCompletionCmd(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		switch c.Name() {
		case cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
			return true
		case "completion":
			return c.Parent() != nil && c.Parent().Parent() == nil
		}
	}
	return false
}

// completionApp loads the config for a completion request: the --config
// value (cobra has parsed the completed command line by now) or the default
// file. It returns false when there is nothing to complete from, without
// creating anything.
func completionApp() bool {
	completing = true
	if err := resolveConfigFile(); err != nil {
		return false
	}
	if _, err := os.Stat(cfgFile); err != nil {
		return false
	}
	if err := loadState(); err != nil {
		return false
	}
	return true
}

// serviceState filters services by their stack (nil = not created).
type serviceState func(st *compose.Stack) bool

var (
	stateCreated serviceState = func(st *compose.Stack) bool { return st != nil }
	stateRunning serviceState = func(st *compose.Stack) bool { return st != nil && st.IsRunning() }
	// stateStartable: created, but not every member running.
	stateStartable serviceState = func(st *compose.Stack) bool { return st != nil && st.State != compose.StateRunning }
)

// serviceCompletion completes the first argument with installed services
// whose stack matches state (nil: every installed service). Later
// arguments are completed by next (nil: nothing). withCatalog also offers
// catalog services that are not installed (up, config edit); withOrphans
// offers projects whose folder is gone (rm).
type serviceCompletion struct {
	state       serviceState
	withCatalog bool
	withOrphans bool
	next        func(svc config.Service, args []string, toComplete string) []string
}

func (sc serviceCompletion) complete(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	// --all / --running / --stopped take no service.
	if readBulkFlags(cmd).count() > 0 || !completionApp() {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	if len(args) > 0 {
		if sc.next == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		svc, ok := findService(args[0])
		if !ok {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return filterPrefix(sc.next(svc, args[1:], toComplete), toComplete), cobra.ShellCompDirectiveNoFileComp
	}
	return filterPrefix(sc.services(), toComplete), cobra.ShellCompDirectiveNoFileComp
}

// services lists the candidates for the service argument, "name\tdescription".
func (sc serviceCompletion) services() []string {
	var stacks map[string]*compose.Stack
	statusKnown := false
	if sc.state != nil || sc.withOrphans {
		if e, err := app.engine(); err == nil {
			if s, err := e.Status(); err == nil {
				stacks, statusKnown = s, true
			}
		}
	}

	var out []string
	installed := map[string]bool{}
	for _, s := range app.services {
		installed[s.Name] = true
		st := stacks[s.Name]
		// Docker unreachable: offer every installed service.
		if sc.state != nil && statusKnown && !sc.state(st) {
			continue
		}
		out = append(out, completionEntry(s.Name, s.Meta.Description, st))
	}
	if sc.withCatalog {
		if names, err := app.store.Catalog.List(); err == nil {
			for _, n := range names {
				if !installed[n] {
					out = append(out, completionEntry(n, catalogMeta(n).Description+" (not installed)", nil))
				}
			}
		}
	}
	if sc.withOrphans && statusKnown {
		for _, n := range compose.SortedServices(stacks) {
			if !installed[n] {
				out = append(out, completionEntry(n, "orphaned project", stacks[n]))
			}
		}
	}
	slices.Sort(out)
	return out
}

// completionEntry is "name\tdescription [state]"; shells without
// descriptions (bash) show the name only.
func completionEntry(name, description string, st *compose.Stack) string {
	desc := strings.TrimSpace(description)
	if st != nil {
		if desc != "" {
			desc += " "
		}
		desc += "[" + st.State + "]"
	}
	if desc == "" {
		return name
	}
	return name + "\t" + desc
}

func findService(name string) (config.Service, bool) {
	for _, s := range app.services {
		if s.Name == name {
			return s, true
		}
	}
	return config.Service{}, false
}

// filterPrefix keeps the candidates that start with toComplete (cobra
// leaves filtering to the shell for some shells, not all).
func filterPrefix(candidates []string, toComplete string) []string {
	var out []string
	for _, c := range candidates {
		if strings.HasPrefix(c, toComplete) {
			out = append(out, c)
		}
	}
	return out
}

// memberArg completes [member] (the second argument) with the service's
// compose members, read from its files (no docker call).
func memberArg(svc config.Service, rest []string, _ string) []string {
	if len(rest) > 0 {
		return nil
	}
	return serviceMembers(svc)
}

func serviceMembers(svc config.Service) []string {
	members, err := compose.Members(svc)
	if err != nil {
		return nil
	}
	meta, _ := resolvedMeta(svc)
	out := make([]string, 0, len(members))
	for _, m := range members {
		if m == meta.Primary && len(members) > 1 {
			out = append(out, m+"\tprimary")
			continue
		}
		out = append(out, m)
	}
	return out
}

// endpointArg completes [endpoint] with the service's endpoint names;
// webOnly keeps http(s) ones (open).
func endpointArg(webOnly bool) func(config.Service, []string, string) []string {
	return func(svc config.Service, rest []string, _ string) []string {
		if len(rest) > 0 {
			return nil
		}
		meta, err := resolvedMeta(svc)
		if err != nil {
			return nil
		}
		var out []string
		for _, ep := range meta.Endpoints {
			// The URL is still a template; its scheme is literal.
			if webOnly && !isWebURL(ep.URL) {
				continue
			}
			out = append(out, ep.Name)
		}
		return out
	}
}

// completeExec completes the service and member before "--"; after it, the
// command is the shell's business (files).
func completeExec(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if dashTyped() {
		return nil, cobra.ShellCompDirectiveDefault
	}
	return serviceCompletion{state: stateRunning, next: memberArg}.complete(cmd, args, toComplete)
}

// completeForward: <service> (running) <member> <port> (the member's
// container ports from the compose model, when it can be read).
func completeForward(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return serviceCompletion{state: stateRunning, next: func(svc config.Service, rest []string, _ string) []string {
		if len(rest) == 0 {
			return serviceMembers(svc)
		}
		return nil
	}}.complete(cmd, args, toComplete)
}

// completeForwardRm completes from the existing forwards: service, member,
// port.
func completeForwardRm(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if all, _ := cmd.Flags().GetBool("all"); all || len(args) > 2 || !completionApp() {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	e, err := app.engine()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	fwds, err := e.ListForwards()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []string
	for _, f := range fwds {
		var v string
		switch len(args) {
		case 0:
			v = f.Service
		case 1:
			if f.Service != args[0] {
				continue
			}
			v = f.Member
		case 2:
			if f.Service != args[0] || f.Member != args[1] {
				continue
			}
			v = strconv.Itoa(f.Port) + "\t" + f.String()
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return filterPrefix(out, toComplete), cobra.ShellCompDirectiveNoFileComp
}

// completeCatalogNames completes any number of catalog service names (config
// diff / reset), skipping those already given.
func completeCatalogNames(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if !completionApp() {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	names, err := app.store.Catalog.List()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []string
	for _, n := range names {
		if !slices.Contains(args, n) {
			out = append(out, completionEntry(n, catalogMeta(n).Description, nil))
		}
	}
	return filterPrefix(out, toComplete), cobra.ShellCompDirectiveNoFileComp
}
