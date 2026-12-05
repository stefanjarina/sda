package cmd

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// outputFormats are the values accepted by the --format flag.
var outputFormats = []string{"table", "json"}

// addFormatFlag registers a validated --format flag (table|json) on cmd.
// Invalid values are rejected by cobra at flag-parse time.
func addFormatFlag(cmd *cobra.Command) {
	cmd.Flags().VarP(utils.NewEnum(outputFormats, "table"), "format", "f", "Output format: table, json")
	_ = cmd.RegisterFlagCompletionFunc("format", cobra.FixedCompletions(outputFormats, cobra.ShellCompDirectiveNoFileComp))
}

// applyFormatFlag switches the global JSON mode on when --format json is
// given, so errors and messages are emitted as JSON just like with --json.
// Call it first thing in the command's Run.
func applyFormatFlag(cmd *cobra.Command) {
	if wantsJSON(cmd) {
		viper.Set("json", true)
	}
}

func wantsJSON(cmd *cobra.Command) bool {
	if viper.GetBool("json") {
		return true
	}
	format, err := cmd.Flags().GetString("format")
	return err == nil && format == "json"
}

// yesFlag reads the global -y.
func yesFlag(cmd *cobra.Command) bool {
	yes, _ := cmd.Flags().GetBool("yes")
	return yes
}

// --- services ---------------------------------------------------------------

// installedService returns the discovered service called name. Catalog
// services that are not installed fail with config.NotInstalledError,
// anything else with "Unknown service" plus close matches.
func installedService(name string) (config.Service, error) {
	for _, s := range app.services {
		if s.Name == name {
			warnMetaKeys(s)
			return s, nil
		}
	}
	return config.Service{}, serviceLookupError(name)
}

// serviceLookupError explains why name is not a usable installed service.
func serviceLookupError(name string) error {
	err := app.store.RequireInstalled(name)
	var notInstalled *config.NotInstalledError
	switch {
	case errors.As(err, &notInstalled):
		return err
	case err == nil:
		// A folder exists, but discovery skipped it.
		if nameErr := config.ValidateServiceName(name); nameErr != nil {
			return fmt.Errorf("Service folder %s is skipped: %v", config.ServiceDir(app.global.Dir, name), nameErr)
		}
		return fmt.Errorf("Service folder %s has no compose file (%s)", config.ServiceDir(app.global.Dir, name), strings.Join(config.ComposeFileNames, ", "))
	}
	return unknownServiceError(name)
}

// unknownServiceError is "Unknown service 'x'" plus up to three close matches
// among installed and catalog services.
func unknownServiceError(name string) error {
	candidates := map[string]bool{}
	for _, s := range app.services {
		candidates[s.Name] = true
	}
	if names, err := app.store.Catalog.List(); err == nil {
		for _, n := range names {
			candidates[n] = true
		}
	}
	matches := closeMatches(name, slices.Sorted(func(yield func(string) bool) {
		for n := range candidates {
			if !yield(n) {
				return
			}
		}
	}), 3)
	if len(matches) == 0 {
		return fmt.Errorf("Unknown service '%s'", name)
	}
	return fmt.Errorf("Unknown service '%s' (did you mean %s?)", name, strings.Join(matches, ", "))
}

// closeMatches returns up to max candidates within a small edit distance of
// name, or that contain it or are contained in it, best first.
func closeMatches(name string, candidates []string, max int) []string {
	type match struct {
		name string
		dist int
	}
	var ms []match
	for _, c := range candidates {
		d := levenshtein(name, c)
		limit := 2
		if len(name) > 6 {
			limit = 3
		}
		if d <= limit || (len(name) >= 3 && (strings.Contains(c, name) || strings.Contains(name, c))) {
			ms = append(ms, match{c, d})
		}
	}
	slices.SortStableFunc(ms, func(a, b match) int { return a.dist - b.dist })
	var out []string
	for i := 0; i < len(ms) && i < max; i++ {
		out = append(out, ms[i].name)
	}
	return out
}

func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// warnMetaKeys warns about unknown keys in a service's sda.yaml.
func warnMetaKeys(s config.Service) {
	if len(s.MetaUnknownKeys) > 0 {
		warnf("%s: unknown keys (typo?): %s", s.Dir+string(os.PathSeparator)+config.MetaFileName, strings.Join(s.MetaUnknownKeys, ", "))
	}
}

// prepareService resolves an installed service for compose.
func prepareService(name string, flags map[string]string) (*compose.Engine, *compose.Project, error) {
	svc, err := installedService(name)
	if err != nil {
		return nil, nil, err
	}
	e, err := app.engine()
	if err != nil {
		return nil, nil, err
	}
	p, err := e.Prepare(svc, flags)
	if err != nil {
		return nil, nil, err
	}
	return e, p, nil
}

// requireMember checks a [member] argument; "" means the primary member.
func requireMember(p *compose.Project, member string) (string, error) {
	if member == "" {
		return p.Meta.Primary, nil
	}
	if !slices.Contains(p.Members, member) {
		return "", fmt.Errorf("Unknown member '%s' of %s (members: %s)", member, p.Service.Name, strings.Join(p.Members, ", "))
	}
	return member, nil
}

// resolvedMeta returns the service's metadata with member defaults filled
// in, reading only the compose files (no docker process).
func resolvedMeta(svc config.Service) (config.Meta, error) {
	if svc.MetaErr != nil {
		return svc.Meta, svc.MetaErr
	}
	members, err := compose.Members(svc)
	if err != nil {
		return svc.Meta, err
	}
	meta := svc.Meta
	meta.Entry = slices.Clone(meta.Entry)
	meta.Connect = slices.Clone(meta.Connect)
	meta.Endpoints = slices.Clone(meta.Endpoints)
	err = meta.Resolve(members)
	return meta, err
}

func notCreatedError(name string) error {
	return fmt.Errorf("Service '%s' is not created (sda up %s)", name, name)
}

func notRunningError(name string) error {
	return fmt.Errorf("Service '%s' is not running (sda up %s)", name, name)
}

// recreatedMembers compares container IDs before and after a compose call:
// members whose container (same name) got a new ID. Never nil, so JSON
// output shows [] rather than null.
func recreatedMembers(before, after *compose.Stack) []string {
	old := before.ContainerIDs()
	out := []string{}
	for _, c := range after.Containers {
		if id, ok := old[c.Name]; ok && id != c.ID && !slices.Contains(out, c.Member) {
			out = append(out, c.Member)
		}
	}
	slices.Sort(out)
	return out
}

// --- bulk mode ----------------------------------------------------------------

type bulkSelector struct {
	all, running, stopped bool
}

func (s bulkSelector) count() int {
	n := 0
	for _, b := range []bool{s.all, s.running, s.stopped} {
		if b {
			n++
		}
	}
	return n
}

func (s bulkSelector) describe() string {
	switch {
	case s.running:
		return "all running services"
	case s.stopped:
		return "all stopped services"
	default:
		return "all services"
	}
}

func (s bulkSelector) selects(st *compose.Stack) bool {
	switch {
	case s.running:
		return st.IsRunning()
	case s.stopped:
		return st.IsStopped()
	default:
		return st.State != compose.StateNotCreated
	}
}

func readBulkFlags(cmd *cobra.Command) bulkSelector {
	var s bulkSelector
	if f := cmd.Flags().Lookup("all"); f != nil {
		s.all, _ = cmd.Flags().GetBool("all")
	}
	if f := cmd.Flags().Lookup("running"); f != nil {
		s.running, _ = cmd.Flags().GetBool("running")
	}
	if f := cmd.Flags().Lookup("stopped"); f != nil {
		s.stopped, _ = cmd.Flags().GetBool("stopped")
	}
	return s
}

// addBulkFlags registers the selectors in which (all, running, stopped).
func addBulkFlags(cmd *cobra.Command, verb string, which ...string) {
	if len(which) == 0 {
		which = []string{"all", "running", "stopped"}
	}
	for _, w := range which {
		switch w {
		case "all":
			cmd.Flags().Bool("all", false, fmt.Sprintf("%s every created service", verb))
		case "running":
			cmd.Flags().Bool("running", false, fmt.Sprintf("%s every running service", verb))
		case "stopped":
			cmd.Flags().Bool("stopped", false, fmt.Sprintf("%s every stopped service", verb))
		}
	}
}

// bulkOrExactArgs accepts either one service or a bulk flag.
func bulkOrExactArgs(cmd *cobra.Command, args []string) error {
	sel := readBulkFlags(cmd)
	if sel.count() > 1 {
		return fmt.Errorf("only one of --all, --running or --stopped can be specified")
	}
	if sel.count() > 0 {
		if len(args) > 0 {
			return fmt.Errorf("cannot specify a service name with --all, --running or --stopped")
		}
		return nil
	}
	return cobra.ExactArgs(1)(cmd, args)
}

// bulkItem is one service in a bulk JSON document.
type bulkItem struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// bulkTarget is a stack selected by a bulk flag.
type bulkTarget struct {
	name  string
	stack *compose.Stack
	// orphan: the project's folder is gone (only rm handles it).
	orphan bool
}

// bulkSpec drives runBulk.
type bulkSpec struct {
	sel bulkSelector
	// verb is used in prompts and errors ("start"), done in messages ("started").
	verb, done string
	// orphans includes projects whose folder was deleted (rm only).
	orphans bool
	// prompt overrides the confirmation question; "" = "<Verb> <selection> (a, b)? (Y/n): ".
	prompt func(names []string) string
	yes    bool
	action func(bulkTarget) error
}

// runBulk applies spec.action to every selected stack. One failure does not
// stop the rest; the exit code is 1 if any failed. JSON output is an array
// of {name, ok, error?}.
func runBulk(spec bulkSpec) error {
	e, err := app.engine()
	if err != nil {
		return err
	}
	stacks, err := e.Status()
	if err != nil {
		return fmt.Errorf("Failed to list services: %v", err)
	}
	installed := map[string]bool{}
	for _, s := range app.services {
		installed[s.Name] = true
	}
	var targets []bulkTarget
	for _, name := range compose.SortedServices(stacks) {
		st := stacks[name]
		if !spec.sel.selects(st) {
			continue
		}
		orphan := !installed[name]
		if orphan && !spec.orphans {
			continue
		}
		targets = append(targets, bulkTarget{name: name, stack: st, orphan: orphan})
	}

	if len(targets) == 0 {
		if utils.JSONMode() {
			utils.JSON([]bulkItem{})
			return nil
		}
		fmt.Printf("No services to %s\n", spec.verb)
		return nil
	}

	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = t.name
	}
	if !spec.yes {
		question := fmt.Sprintf("%s %s (%s)? (Y/n): ", capitalize(spec.verb), spec.sel.describe(), strings.Join(names, ", "))
		if spec.prompt != nil {
			question = spec.prompt(names)
		}
		if err := confirmOrCancel(question); err != nil {
			return err
		}
	}

	items := []bulkItem{}
	var failed []string
	for _, t := range targets {
		err := spec.action(t)
		item := bulkItem{Name: t.name, OK: err == nil}
		if err != nil {
			item.Error = err.Error()
			failed = append(failed, t.name)
			if !utils.JSONMode() {
				utils.Error(fmt.Sprintf("Failed to %s service '%s': %v", spec.verb, t.name, err))
			}
		} else if !utils.JSONMode() {
			fmt.Printf("Service '%s' %s\n", t.name, spec.done)
		}
		items = append(items, item)
	}
	if utils.JSONMode() {
		utils.JSON(items)
		if len(failed) > 0 {
			return errReported
		}
		return nil
	}
	if len(failed) > 0 {
		return fmt.Errorf("Failed to %s: %s", spec.verb, strings.Join(failed, ", "))
	}
	return nil
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// removeForwards removes the forwards of a service after stop / rm. A
// failure is a warning: the stack itself was handled.
func removeForwards(e *compose.Engine, service string) {
	if _, err := e.RemoveForwards(compose.ForwardFilter{Service: service}); err != nil {
		warnf("failed to remove the forwards of '%s': %v", service, err)
	}
}
