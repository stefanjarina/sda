package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

type listMode int

const (
	listRunning listMode = iota
	listStopped
	listCreated
	listAvailable
	listCompose
)

func selectListMode(available, created, running, stopped, compose bool) (listMode, error) {
	n := 0
	if available {
		n++
	}
	if created {
		n++
	}
	if running {
		n++
	}
	if stopped {
		n++
	}
	if compose {
		n++
	}
	if n > 1 {
		return 0, fmt.Errorf("only one of --available, --created, --running, --stopped, or --compose can be specified")
	}
	switch {
	case available:
		return listAvailable, nil
	case created:
		return listCreated, nil
	case stopped:
		return listStopped, nil
	case compose:
		return listCompose, nil
	default:
		return listRunning, nil
	}
}

// outputFormats are the values accepted by the --format flag.
var outputFormats = []string{"table", "json"}

// addFormatFlag registers a validated --format flag (table|json) on cmd.
// Invalid values are rejected by cobra at flag-parse time.
func addFormatFlag(cmd *cobra.Command) {
	cmd.Flags().Var(utils.NewEnum(outputFormats, "table"), "format", "Output format: table, json")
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

func requireRecreateForVolumes(recreate, volumes bool) error {
	if volumes && !recreate {
		return fmt.Errorf("--volumes flag requires --recreate flag")
	}
	return nil
}

func rejectNoOpBulk(verb string, running, stopped bool) error {
	if verb == "start" && running {
		return fmt.Errorf("cannot use --running with start; services are already running (use --stopped or --all)")
	}
	if verb == "restart" && stopped {
		return fmt.Errorf("cannot use --stopped with restart; use 'sda start --stopped' instead (or --running / --all)")
	}
	if verb == "stop" && stopped {
		return fmt.Errorf("cannot use --stopped with stop; services are already stopped (use --running or --all)")
	}
	return nil
}

func lookupConfiguredService(name string) (*config.V1Service, error) {
	svc := config.CONFIG.GetServiceByName(name)
	if svc == nil {
		return nil, fmt.Errorf("Service '%s' is not in the list of available services", name)
	}
	return svc, nil
}

type bulkSelector struct {
	all, running, stopped bool
}

func (s bulkSelector) count() int {
	n := 0
	if s.all {
		n++
	}
	if s.running {
		n++
	}
	if s.stopped {
		n++
	}
	return n
}

func (s bulkSelector) validate() error {
	if s.count() > 1 {
		return fmt.Errorf("Only one of --all, --running, or --stopped can be specified")
	}
	return nil
}

func (s bulkSelector) list(client *docker.Api) ([]docker.ServiceInfo, string, error) {
	switch {
	case s.all:
		svcs, err := client.ListCreated()
		return svcs, "all services", err
	case s.running:
		svcs, err := client.ListRunning()
		return svcs, "all running services", err
	case s.stopped:
		svcs, err := client.ListStopped()
		return svcs, "all stopped services", err
	default:
		return nil, "", fmt.Errorf("no bulk selector set")
	}
}

func readBulkFlags(cmd *cobra.Command) (bulkSelector, bool) {
	all, _ := cmd.Flags().GetBool("all")
	running, _ := cmd.Flags().GetBool("running")
	stopped, _ := cmd.Flags().GetBool("stopped")
	yes, _ := cmd.Flags().GetBool("yes")
	return bulkSelector{all: all, running: running, stopped: stopped}, yes
}

func addBulkFlags(cmd *cobra.Command, verb string) {
	cmd.Flags().Bool("all", false, fmt.Sprintf("%s all services", verb))
	cmd.Flags().Bool("running", false, fmt.Sprintf("%s all running services", verb))
	cmd.Flags().Bool("stopped", false, fmt.Sprintf("%s all stopped services", verb))
}

func bulkOrExactArgs(cmd *cobra.Command, args []string) error {
	sel, _ := readBulkFlags(cmd)
	if sel.count() > 0 {
		if len(args) > 0 {
			return fmt.Errorf("cannot specify service name with bulk flags")
		}
		return nil
	}
	return cobra.ExactArgs(1)(cmd, args)
}

func bulkPrompt(prompt, actionDesc string, names []string, volumes bool) string {
	joined := strings.Join(names, ", ")
	if volumes {
		return fmt.Sprintf("%s %s (%s) and all volumes? (Y/n): ", prompt, actionDesc, joined)
	}
	return fmt.Sprintf("%s %s (%s)? (Y/n): ", prompt, actionDesc, joined)
}

type bulkItem struct {
	Service string `json:"service"`
	Error   string `json:"error,omitempty"`
}

type bulkDocument struct {
	OK       []string   `json:"ok"`
	Failed   []bulkItem `json:"failed"`
	Warnings []string   `json:"warnings,omitempty"`
}

type bulkOutcome struct {
	verb    string
	started string
	ok      []string
	failed  []bulkItem
	warns   []string
}

func newBulkOutcome(verb, started string) *bulkOutcome {
	return &bulkOutcome{
		verb:    verb,
		started: started,
		ok:      []string{},
		failed:  []bulkItem{},
	}
}

func (o *bulkOutcome) record(name string, err error) {
	if err != nil {
		o.failed = append(o.failed, bulkItem{Service: name, Error: err.Error()})
		if !utils.JSONMode() {
			utils.Error(fmt.Sprintf("Failed to %s service '%s': %v", o.verb, name, err))
		}
		return
	}
	o.ok = append(o.ok, name)
	if !utils.JSONMode() {
		fmt.Printf("%s service '%s'\n", o.started, name)
	}
}

func (o *bulkOutcome) warn(msg string) {
	o.warns = append(o.warns, msg)
	if !utils.JSONMode() {
		utils.Error(msg)
	}
}

func (o *bulkOutcome) document() bulkDocument {
	return bulkDocument{OK: o.ok, Failed: o.failed, Warnings: o.warns}
}

// finish emits the JSON document (in JSON mode) and returns an error when
// any service failed.
func (o *bulkOutcome) finish() error {
	if utils.JSONMode() {
		utils.JSON(o.document())
		if len(o.failed) > 0 {
			return errReported
		}
		return nil
	}
	if len(o.failed) > 0 {
		names := make([]string, len(o.failed))
		for i, f := range o.failed {
			names[i] = f.Service
		}
		return fmt.Errorf("Failed to %s: %s", o.verb, strings.Join(names, ", "))
	}
	return nil
}

func emitEmptyBulk(msg string) {
	if utils.JSONMode() {
		utils.JSON(bulkDocument{OK: []string{}, Failed: []bulkItem{}})
		return
	}
	fmt.Println(msg)
}

type bulkSpec struct {
	verb     string
	started  string
	empty    string
	prompt   string
	yes      bool
	volumes  bool
	action   func(docker.ServiceInfo) error
	afterOK  func(docker.ServiceInfo, *bulkOutcome)
	afterAll func(*bulkOutcome)
}

func runBulk(client *docker.Api, sel bulkSelector, spec bulkSpec) error {
	if err := sel.validate(); err != nil {
		return err
	}
	if err := rejectNoOpBulk(spec.verb, sel.running, sel.stopped); err != nil {
		return err
	}
	services, actionDesc, err := sel.list(client)
	if err != nil {
		return fmt.Errorf("Failed to list services: %v", err)
	}
	if len(services) == 0 {
		emitEmptyBulk(spec.empty)
		return nil
	}
	if !spec.yes {
		names := make([]string, len(services))
		for i, s := range services {
			names[i] = s.Name
		}
		if err := confirmOrCancel(bulkPrompt(spec.prompt, actionDesc, names, spec.volumes)); err != nil {
			return err
		}
	}
	outcome := newBulkOutcome(spec.verb, spec.started)
	for _, s := range services {
		err := spec.action(s)
		outcome.record(s.Name, err)
		if err == nil && spec.afterOK != nil {
			spec.afterOK(s, outcome)
		}
	}
	if spec.afterAll != nil {
		spec.afterAll(outcome)
	}
	return outcome.finish()
}

// volumeOptions are the mount options `docker run --volume` accepts in its
// third segment (comma-separated).
var volumeOptions = map[string]bool{
	"ro": true, "rw": true, "z": true, "Z": true, "nocopy": true,
	"shared": true, "slave": true, "private": true,
	"rshared": true, "rslave": true, "rprivate": true,
	"consistent": true, "cached": true, "delegated": true,
}

// hasDrivePrefix reports whether s starts with a Windows drive path such as
// `C:\` or `C:/`, whose colon must not be read as a volume separator.
func hasDrivePrefix(s string) bool {
	if len(s) < 3 || s[1] != ':' || (s[2] != '\\' && s[2] != '/') {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// nextVolumeSegment returns s up to the next separating colon and the rest
// after it (ok is false when there is no further colon).
func nextVolumeSegment(s string) (segment, rest string, ok bool) {
	start := 0
	if hasDrivePrefix(s) {
		start = 2
	}
	i := strings.IndexByte(s[start:], ':')
	if i < 0 {
		return s, "", false
	}
	return s[:start+i], s[start+i+1:], true
}

// parseVolumeFlag parses a --volume value of the form SOURCE:TARGET[:OPTIONS].
// SOURCE may be a named volume, a Unix path, a relative path or a Windows
// drive path (C:\data or C:/data); TARGET must be absolute.
func parseVolumeFlag(value string) (config.Volume, error) {
	invalid := func(reason string) (config.Volume, error) {
		return config.Volume{}, fmt.Errorf("invalid volume format: %s (%s; expected SOURCE:TARGET[:OPTIONS])", value, reason)
	}

	source, rest, ok := nextVolumeSegment(value)
	if !ok {
		return invalid("missing target")
	}
	target, options, hasOptions := nextVolumeSegment(rest)
	if source == "" {
		return invalid("empty source")
	}
	if target == "" {
		return invalid("empty target")
	}
	if !strings.HasPrefix(target, "/") && !hasDrivePrefix(target) {
		return invalid("target must be an absolute path")
	}
	if hasOptions {
		if options == "" {
			return invalid("empty options")
		}
		for opt := range strings.SplitSeq(options, ",") {
			if !volumeOptions[opt] {
				return invalid(fmt.Sprintf("unknown option %q", opt))
			}
		}
	}

	isBind := strings.HasPrefix(source, "/") || strings.HasPrefix(source, "\\") ||
		strings.HasPrefix(source, ".") || strings.HasPrefix(source, "~") ||
		hasDrivePrefix(source)

	return config.Volume{
		Source:  source,
		Target:  target,
		Options: options,
		IsNamed: !isBind,
	}, nil
}

// requireContainer returns an error unless the service's container exists.
func requireContainer(client *docker.Api, name string) error {
	exists, err := client.Exists(name)
	if err != nil {
		return fmt.Errorf("Failed to check if service '%s' exists: %v", name, err)
	}
	if !exists {
		return fmt.Errorf("Service '%s' not found", name)
	}
	return nil
}
