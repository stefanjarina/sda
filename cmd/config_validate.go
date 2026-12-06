package cmd

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// configIssue is one error or warning; Service "" is the global sda.yaml.
type configIssue struct {
	Service string `json:"service"`
	Message string `json:"message"`
}

type validationReport struct {
	OK       bool          `json:"ok"`
	Errors   []configIssue `json:"errors"`
	Warnings []configIssue `json:"warnings"`
}

func (r *validationReport) errorf(service, format string, args ...any) {
	r.Errors = append(r.Errors, configIssue{Service: service, Message: fmt.Sprintf(format, args...)})
}

func (r *validationReport) warnf(service, format string, args ...any) {
	r.Warnings = append(r.Warnings, configIssue{Service: service, Message: fmt.Sprintf(format, args...)})
}

func newConfigValidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate [service]",
		Short: "Check the configuration for errors",
		Long: `Check the global sda.yaml and every service folder (or only the given one),
collecting every problem: YAML syntax, unknown keys, invalid values, folder
names, 'docker compose config' failures, members referenced by sda.yaml,
templates, and the shared network declared by a compose file.

Warnings: internal members publishing ports, build: sections, host ports
published by several services when one of them uses portConflict: fail, entry
member names shared by several services, projects
whose folder was deleted, and folders in services/ that are not services.

Exits 1 when there are errors; warnings alone exit 0.`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: serviceCompletion{}.complete,
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := os.Stat(cfgFile); errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("Config file not found: %s", cfgFile)
			}
			scope := ""
			if len(args) == 1 {
				scope = args[0]
			}
			if scope != "" {
				if _, ok := config.LoadService(configDir(), scope); !ok {
					store, err := openStore()
					if err != nil {
						return err
					}
					st, err := catalogServiceState(store, scope)
					if err != nil {
						return err
					}
					if st == config.StateNew || st == config.StateRemoved {
						return &config.NotInstalledError{Name: scope}
					}
				}
			}
			return reportValidation(validateScope(scope, false))
		},
	}
}

// reportValidation prints r and returns an error when it has errors.
func reportValidation(r validationReport) error {
	if utils.JSONMode() {
		utils.JSON(r)
		if !r.OK {
			return errReported
		}
		return nil
	}

	groups := map[string][]string{}
	var order []string
	add := func(service, line string) {
		if _, ok := groups[service]; !ok {
			order = append(order, service)
		}
		groups[service] = append(groups[service], line)
	}
	for _, e := range r.Errors {
		add(e.Service, "error:   "+e.Message)
	}
	for _, w := range r.Warnings {
		add(w.Service, "warning: "+w.Message)
	}
	slices.SortStableFunc(order, func(a, b string) int {
		switch {
		case a == b:
			return 0
		case a == "":
			return -1
		case b == "":
			return 1
		}
		return strings.Compare(a, b)
	})
	for _, service := range order {
		title := service
		if title == "" {
			title = cfgFile
		}
		fmt.Printf("%s:\n", title)
		for _, line := range groups[service] {
			fmt.Printf("  %s\n", line)
		}
	}
	if !r.OK {
		return fmt.Errorf("Config has %d %s and %d %s", len(r.Errors), plural(len(r.Errors), "error", "errors"), len(r.Warnings), plural(len(r.Warnings), "warning", "warnings"))
	}
	if len(r.Warnings) > 0 {
		fmt.Printf("Config is valid (%d %s)\n", len(r.Warnings), plural(len(r.Warnings), "warning", "warnings"))
	} else {
		fmt.Println("Config is valid")
	}
	return nil
}

// serviceCheck is the result of checking one service.
type serviceCheck struct {
	name     string
	errors   []string
	warnings []string
	// entry members and published host ports, for the cross-service checks.
	entry []string
	ports []int
	// strategy is the service's own portConflict ("" inherits the global one).
	strategy string
}

// validateScope checks the global file and every service (scope ""), only
// the service called scope, or only the global file (globalOnly).
func validateScope(scope string, globalOnly bool) (r validationReport) {
	r = validationReport{Errors: []configIssue{}, Warnings: []configIssue{}}
	defer func() { r.OK = len(r.Errors) == 0 }()

	global := config.DefaultGlobal()
	global.Dir = configDir()
	if g, unknown, err := config.LoadGlobal(cfgFile); err != nil {
		if scope == "" {
			r.errorf("", "%v", err)
		}
	} else {
		global = g
		if scope == "" {
			for _, u := range unknown {
				r.errorf("", "unknown key '%s'", u)
			}
			if err := g.Validate(); err != nil {
				for _, line := range strings.Split(err.Error(), "\n") {
					r.errorf("", "%s", line)
				}
			}
		}
	}
	if globalOnly {
		return r
	}

	services, warnings, err := config.Discover(global.Dir)
	if err != nil {
		r.errorf("", "cannot read %s: %v", config.ServicesDir(global.Dir), err)
		return r
	}
	for _, w := range warnings {
		if scope != "" && w.Name != scope {
			continue
		}
		if w.Kind == config.WarnNoComposeFile {
			r.warnf(w.Name, "%s", w.Message)
		} else {
			r.errorf(w.Name, "%s", w.Message)
		}
	}
	if scope != "" {
		services = slices.DeleteFunc(services, func(s config.Service) bool { return s.Name != scope })
	}

	e, engineErr := newEngine(&global)
	checks := make([]serviceCheck, len(services))
	sem := make(chan struct{}, max(1, runtime.NumCPU()))
	var wg sync.WaitGroup
	for i, svc := range services {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			checks[i] = checkService(e, engineErr, svc)
		}()
	}
	wg.Wait()

	portOwners := map[int][]string{}
	strategies := map[string]string{}
	memberOwners := map[string][]string{}
	for _, c := range checks {
		for _, msg := range c.errors {
			r.errorf(c.name, "%s", msg)
		}
		for _, msg := range c.warnings {
			r.warnf(c.name, "%s", msg)
		}
		strategies[c.name] = c.strategy
		for _, port := range c.ports {
			if !slices.Contains(portOwners[port], c.name) {
				portOwners[port] = append(portOwners[port], c.name)
			}
		}
		for _, m := range c.entry {
			memberOwners[m] = append(memberOwners[m], c.name)
		}
	}
	if scope != "" {
		return r
	}

	for _, port := range slices.Sorted(maps.Keys(portOwners)) {
		owners := portOwners[port]
		if len(owners) < 2 {
			continue
		}
		// A clash is moved to another port unless the service started
		// second uses portConflict: fail; only those are worth a warning.
		var failing []string
		for _, o := range owners {
			if (config.Meta{PortConflict: strategies[o]}).PortConflictOr(global.PortConflict) == config.PortConflictFail {
				failing = append(failing, o)
			}
		}
		switch {
		case len(failing) == len(owners):
			r.warnf("", "host port %d is published by %s; only one of them can run at a time (portConflict: fail)", port, strings.Join(owners, ", "))
		case len(failing) > 0:
			r.warnf("", "host port %d is published by %s; %s cannot start while another one holds it (portConflict: fail)", port, strings.Join(owners, ", "), strings.Join(failing, ", "))
		}
	}
	for _, m := range slices.Sorted(maps.Keys(memberOwners)) {
		if owners := memberOwners[m]; len(owners) > 1 {
			r.warnf("", "entry member name '%s' is used by %s; on the shared network use the aliases (%s)", m, strings.Join(owners, ", "), aliasList(m, owners))
		}
	}

	if engineErr == nil {
		if stacks, err := e.Status(); err == nil {
			installed := map[string]bool{}
			for _, s := range services {
				installed[s.Name] = true
			}
			for _, name := range compose.SortedServices(stacks) {
				if !installed[name] {
					r.warnf(name, "project %s has no service folder (folder removed; sda rm %s)", stacks[name].Project, name)
				}
			}
		}
	}
	return r
}

func aliasList(member string, services []string) string {
	var out []string
	for _, s := range services {
		if s == member {
			out = append(out, s)
		} else {
			out = append(out, s+"-"+member)
		}
	}
	return strings.Join(out, ", ")
}

// checkComposeOnly validates the compose file of a service whose sda.yaml
// cannot be read (no early exit). The metadata is replaced by the defaults
// with the first member as primary, only so a project can be prepared;
// checks that depend on the metadata (templates, entry, ports) are skipped.
func checkComposeOnly(e *compose.Engine, engineErr error, svc config.Service, errf func(string, ...any)) {
	members, err := compose.Members(svc)
	if err != nil {
		errf("%v", err)
		return
	}
	if len(members) == 0 {
		errf("%s defines no services", fileBase(svc.ComposeFile))
		return
	}
	if engineErr != nil {
		errf("%v", engineErr)
		return
	}
	stand := svc
	stand.MetaErr = nil
	stand.Meta = config.DefaultMeta(svc.Name)
	stand.Meta.Primary = members[0]
	p, err := e.Prepare(stand, nil)
	if err != nil {
		errf("%v", err)
		return
	}
	checkSharedNetwork(svc, p.Network, errf)
	if err := e.ValidateConfig(p); err != nil {
		errf("docker compose config failed: %v", err)
	}
}

// checkSharedNetwork reports a compose file that declares the shared network.
func checkSharedNetwork(svc config.Service, network string, errf func(string, ...any)) {
	if names := sharedNetworkDeclarations(svc.ComposeFile, network); len(names) > 0 {
		errf("%s declares the shared network %s (%s); sda adds it to entry members itself, remove it", fileBase(svc.ComposeFile), network, strings.Join(names, ", "))
	}
}

// checkService runs every per-service check.
func checkService(e *compose.Engine, engineErr error, svc config.Service) serviceCheck {
	c := serviceCheck{name: svc.Name, strategy: svc.Meta.PortConflict}
	errf := func(format string, args ...any) { c.errors = append(c.errors, fmt.Sprintf(format, args...)) }
	warn := func(format string, args ...any) { c.warnings = append(c.warnings, fmt.Sprintf(format, args...)) }

	if svc.MetaErr != nil {
		errf("%v", svc.MetaErr)
		checkComposeOnly(e, engineErr, svc, errf)
		return c
	}
	for _, u := range svc.MetaUnknownKeys {
		errf("%s: unknown key '%s'", config.MetaFileName, u)
	}
	if err := svc.Meta.Validate(); err != nil {
		for _, line := range strings.Split(err.Error(), "\n") {
			errf("%s: %s", config.MetaFileName, line)
		}
	}
	templates := map[string]string{}
	for i, cn := range svc.Meta.Connect {
		if cn.CLI != "" {
			templates[fmt.Sprintf("connect[%d].cli", i)] = cn.CLI
		}
		if cn.Web != "" {
			templates[fmt.Sprintf("connect[%d].web", i)] = cn.Web
		}
	}
	for i, ep := range svc.Meta.Endpoints {
		templates[fmt.Sprintf("endpoints[%d].url", i)] = ep.URL
	}
	parseOK := true
	for _, field := range slices.Sorted(maps.Keys(templates)) {
		if err := compose.ParseTemplate(templates[field]); err != nil {
			errf("%s: %s: %v", config.MetaFileName, field, err)
			parseOK = false
		}
	}

	if engineErr != nil {
		errf("%v", engineErr)
		return c
	}
	p, err := e.Prepare(svc, nil)
	if err != nil {
		errf("%s: %v", config.MetaFileName, strings.TrimPrefix(err.Error(), svc.Name+": "))
		return c
	}
	c.entry = p.Meta.Entry

	checkSharedNetwork(svc, p.Network, errf)

	resolved, err := e.ResolvedModel(p)
	if err != nil {
		errf("docker compose config failed: %v", err)
		return c
	}
	raw, err := e.RawModel(p)
	if err != nil {
		errf("docker compose config failed: %v", err)
		return c
	}
	ports := compose.PublishedPorts(resolved, raw)
	for _, pp := range ports {
		if !p.Meta.IsEntry(pp.Member) {
			warn("internal member %s publishes host port %d (only entry members should; add it to entry or use expose:)", pp.Member, pp.Host)
		} else if pp.Protocol == "tcp" {
			c.ports = append(c.ports, pp.Host)
		}
	}
	for _, m := range resolved.MemberNames() {
		if len(resolved.Services[m].Build) > 0 && string(resolved.Services[m].Build) != "null" {
			warn("member %s has a build: section; sda never builds images", m)
		}
	}

	if parseOK {
		bindings := compose.BindingsFromPorts(ports)
		for i, cn := range p.Meta.Connect {
			if cn.Web != "" {
				if _, err := compose.Render(cn.Web, compose.RenderContext{Project: p, Member: cn.Member, Bindings: bindings}); err != nil {
					errf("%s: connect[%d].web: %v", config.MetaFileName, i, err)
				}
			}
			if cn.CLI != "" {
				if _, err := compose.Render(cn.CLI, compose.RenderContext{Project: p, Member: cn.Member, Bindings: bindings}); err != nil {
					errf("%s: connect[%d].cli: %v", config.MetaFileName, i, err)
				}
			}
		}
		for i, ep := range p.Meta.Endpoints {
			if _, err := compose.Render(ep.URL, compose.RenderContext{Project: p, Member: ep.Member, Bindings: bindings}); err != nil {
				errf("%s: endpoints[%d].url: %v", config.MetaFileName, i, err)
			}
		}
	}
	return c
}

// sharedNetworkDeclarations returns the top-level networks of a compose file
// that name the shared network.
func sharedNetworkDeclarations(file, network string) []string {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var doc struct {
		Networks map[string]struct {
			Name string `yaml:"name"`
		} `yaml:"networks"`
	}
	if yaml.Unmarshal(data, &doc) != nil {
		return nil
	}
	var out []string
	for _, key := range slices.Sorted(maps.Keys(doc.Networks)) {
		n := doc.Networks[key].Name
		if key == network || n == network {
			out = append(out, key)
		}
	}
	return out
}

func fileBase(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}
