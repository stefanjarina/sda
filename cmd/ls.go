package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// stateUnknown is shown by ls -a when Docker cannot be asked.
const stateUnknown = "unknown"

// ANSI colors of ls output.
const (
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorRed    = "\033[31m"
	colorDim    = "\033[2m"
)

// statusIcon returns the icon and color of a stack state.
func statusIcon(state string) (string, string) {
	switch state {
	case compose.StateRunning:
		return "●", colorGreen
	case compose.StatePartial:
		return "◐", colorYellow
	case compose.StateStopped:
		return "✗", colorRed
	case compose.StateCreated:
		return "○", colorYellow
	case compose.StateNotCreated:
		return "○", colorDim
	default:
		return "?", colorDim
	}
}

// statusColor returns the ANSI color of a stack state.
func statusColor(state string) string {
	_, c := statusIcon(state)
	return c
}

func newLsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List services (default: running)",
		Long: `List services. By default only running (and partially running) ones.

  -a  every installed service (a folder in services/), with its state; works
      without Docker (state unknown). Ends with a summary when the catalog has
      new services or upgrades.
  --catalog  everything this sda ships, installed or not (--new, --not-installed).

A project whose service folder was deleted is shown as "(folder removed)";
remove it with 'sda rm <name>'.`,
		Args:              cobra.NoArgs,
		RunE:              runLs,
		ValidArgsFunction: cobra.NoFileCompletions,
	}
	f := cmd.Flags()
	f.BoolP("available", "a", false, "List every installed service")
	f.BoolP("created", "c", false, "List every created service")
	f.BoolP("running", "r", false, "List running services (default)")
	f.BoolP("stopped", "s", false, "List stopped services")
	f.Bool("catalog", false, "List every service shipped with sda and whether it is installed")
	f.Bool("new", false, "With --catalog: only services never installed")
	f.Bool("not-installed", false, "With --catalog: only services that are not installed (new and removed)")
	f.Bool("no-color", false, "Disable color output")
	addFormatFlag(cmd)
	return cmd
}

type lsMode int

const (
	lsRunning lsMode = iota
	lsCreated
	lsStopped
	lsAvailable
	lsCatalog
)

func readLsMode(cmd *cobra.Command) (lsMode, error) {
	f := cmd.Flags()
	modes := []struct {
		flag string
		mode lsMode
	}{{"available", lsAvailable}, {"created", lsCreated}, {"running", lsRunning}, {"stopped", lsStopped}, {"catalog", lsCatalog}}
	mode, n := lsRunning, 0
	for _, m := range modes {
		if v, _ := f.GetBool(m.flag); v {
			mode = m.mode
			n++
		}
	}
	if n > 1 {
		return 0, fmt.Errorf("only one of --available, --created, --running, --stopped or --catalog can be specified")
	}
	newOnly, _ := f.GetBool("new")
	notInstalled, _ := f.GetBool("not-installed")
	if (newOnly || notInstalled) && mode != lsCatalog {
		return 0, fmt.Errorf("--new and --not-installed require --catalog")
	}
	if newOnly && notInstalled {
		return 0, fmt.Errorf("only one of --new or --not-installed can be specified")
	}
	return mode, nil
}

func useColor(cmd *cobra.Command) bool {
	if noColor, _ := cmd.Flags().GetBool("no-color"); noColor {
		return false
	}
	if _, set := os.LookupEnv("NO_COLOR"); set {
		return false
	}
	return isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())
}

// lsPort is one published host port in ls output.
type lsPort struct {
	Member    string `json:"member"`
	Host      int    `json:"host"`
	Container int    `json:"container"`
	HostIP    string `json:"hostIp"`
}

type lsContainers struct {
	Running int `json:"running"`
	Total   int `json:"total"`
}

// lsItem is one row of ls.
type lsItem struct {
	Name        string       `json:"name"`
	DisplayName string       `json:"displayName"`
	State       string       `json:"state"`
	StatusIcon  string       `json:"statusIcon"`
	Containers  lsContainers `json:"containers"`
	Ports       []lsPort     `json:"ports"`
	Image       string       `json:"image"`
	Category    string       `json:"category"`
	Description string       `json:"description"`
	Installed   bool         `json:"installed"`
	Orphaned    bool         `json:"orphaned,omitempty"`
}

func runLs(cmd *cobra.Command, args []string) error {
	applyFormatFlag(cmd)
	mode, err := readLsMode(cmd)
	if err != nil {
		return err
	}
	switch mode {
	case lsCatalog:
		return listCatalog(cmd)
	case lsAvailable:
		return listInstalled(cmd)
	}

	e, err := app.engine()
	if err != nil {
		return err
	}
	stacks, err := e.Status()
	if err != nil {
		return fmt.Errorf("Failed to list services: %v", err)
	}
	byName := map[string]config.Service{}
	for _, s := range app.services {
		byName[s.Name] = s
	}
	items := []lsItem{}
	for _, name := range compose.SortedServices(stacks) {
		st := stacks[name]
		switch mode {
		case lsRunning:
			if !st.IsRunning() {
				continue
			}
		case lsStopped:
			if !st.IsStopped() {
				continue
			}
		}
		svc, installed := byName[name]
		items = append(items, stackItem(name, svc, installed, st))
	}
	if wantsJSON(cmd) {
		utils.JSON(items)
		return nil
	}
	if len(items) == 0 {
		fmt.Println("No services found.")
		return nil
	}
	return writeLsTable(os.Stdout, items, false, useColor(cmd))
}

// stackItem builds the ls row of a service; st may be nil (state unknown)
// or not created.
func stackItem(name string, svc config.Service, installed bool, st *compose.Stack) lsItem {
	it := lsItem{Name: name, DisplayName: name, Ports: []lsPort{}, Installed: installed, Orphaned: !installed}
	var meta config.Meta
	metaOK := false
	if installed {
		it.DisplayName = svc.Meta.Name
		it.Category = svc.Meta.Category
		it.Description = svc.Meta.Description
		if m, err := resolvedMeta(svc); err == nil {
			meta, metaOK = m, true
		}
	}
	if st == nil {
		it.State = stateUnknown
	} else {
		it.State = st.State
		it.Containers = lsContainers{Running: st.Running(), Total: len(st.Containers)}
		for _, c := range st.Containers {
			if !metaOK || meta.IsEntry(c.Member) {
				for _, pm := range compose.ParsePorts(c.Ports) {
					if pm.Protocol == "tcp" {
						it.Ports = append(it.Ports, lsPort{Member: c.Member, Host: pm.Host, Container: pm.Container, HostIP: pm.HostIP})
					}
				}
			}
			if it.Image == "" && (!metaOK || c.Member == meta.Primary) {
				it.Image = c.Image
			}
		}
	}
	it.StatusIcon, _ = statusIcon(it.State)
	return it
}

// listInstalled is ls -a (and up without a service): every installed
// service with its state. Works without Docker: the state is unknown then.
func listInstalled(cmd *cobra.Command) error {
	applyFormatFlag(cmd)
	var stacks map[string]*compose.Stack
	e, err := app.engine()
	if err == nil {
		stacks, err = e.Status()
	}
	unknown := err != nil
	if unknown {
		if !errors.Is(err, compose.ErrDaemonNotRunning) {
			err = fmt.Errorf("cannot query Docker: %v", err)
		}
		warnf("%v; service states are unknown", err)
	}

	items := []lsItem{}
	for _, svc := range app.services {
		var st *compose.Stack
		if !unknown {
			st = stacks[svc.Name]
			if st == nil {
				st = &compose.Stack{Service: svc.Name, State: compose.StateNotCreated}
			}
		}
		items = append(items, stackItem(svc.Name, svc, true, st))
	}
	sortByCategory(items, func(it lsItem) (string, string) { return it.Category, it.Name })

	if wantsJSON(cmd) {
		utils.JSON(items)
		return nil
	}
	if len(items) == 0 {
		fmt.Println("No services installed (sda ls --catalog).")
	} else if err := writeLsTable(os.Stdout, items, true, useColor(cmd)); err != nil {
		return err
	}
	if line := catalogSummary(); line != "" {
		fmt.Println(line)
	}
	return nil
}

// sortByCategory sorts by category (uncategorized last), then name.
func sortByCategory[T any](items []T, key func(T) (string, string)) {
	slices.SortStableFunc(items, func(a, b T) int {
		ca, na := key(a)
		cb, nb := key(b)
		if ca != cb {
			switch {
			case ca == "":
				return 1
			case cb == "":
				return -1
			}
			return strings.Compare(ca, cb)
		}
		return strings.Compare(na, nb)
	})
}

// catalogSummary is the last line of ls -a: new catalog services, services
// config reset upgrades (outdated) and services it skips because they
// changed on both sides (conflict). Removed ones are not counted.
func catalogSummary() string {
	states, err := app.store.States()
	if err != nil {
		return ""
	}
	newCount, upgradable, conflicts := 0, 0, 0
	for _, st := range states {
		switch st {
		case config.StateNew:
			newCount++
		case config.StateOutdated:
			upgradable++
		case config.StateConflict:
			conflicts++
		}
	}
	var parts []string
	if newCount > 0 {
		parts = append(parts, fmt.Sprintf("%d new %s in the catalog (sda ls --catalog)", newCount, plural(newCount, "service", "services")))
	}
	if upgradable > 0 {
		parts = append(parts, fmt.Sprintf("%d can be upgraded (sda config reset)", upgradable))
	}
	if conflicts > 0 {
		parts = append(parts, fmt.Sprintf("%d %s conflicts (sda config diff)", conflicts, plural(conflicts, "has", "have")))
	}
	return strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// writeLsTable renders ls rows; available adds DESCRIPTION.
func writeLsTable(w io.Writer, items []lsItem, available, color bool) error {
	header := []tableCell{{Text: ""}, {Text: "NAME"}, {Text: "STATE"}, {Text: "CONTAINERS"}, {Text: "PORTS"}, {Text: "IMAGE"}}
	if available {
		header = append(header, tableCell{Text: "DESCRIPTION"})
	}
	rows := [][]tableCell{header}
	for _, it := range items {
		c := ""
		if color {
			c = statusColor(it.State)
		}
		name := it.Name
		if it.Orphaned {
			name += " (folder removed)"
		}
		containers := "-"
		if it.Containers.Total > 0 {
			containers = fmt.Sprintf("%d/%d", it.Containers.Running, it.Containers.Total)
		}
		row := []tableCell{
			{Text: it.StatusIcon, Color: c},
			{Text: name},
			{Text: it.State, Color: c},
			{Text: containers},
			{Text: formatPorts(it.Ports)},
			{Text: it.Image},
		}
		if available {
			row = append(row, tableCell{Text: it.Description})
		}
		rows = append(rows, row)
	}
	if err := renderTable(w, rows); err != nil {
		return fmt.Errorf("Failed to write output: %v", err)
	}
	return nil
}

// formatPorts renders "5432→5432, 8080→80", at most four then "+N".
func formatPorts(ports []lsPort) string {
	var parts []string
	for i, p := range ports {
		if i == 4 {
			parts = append(parts, fmt.Sprintf("+%d", len(ports)-4))
			break
		}
		host := fmt.Sprint(p.Host)
		if p.HostIP != "" {
			host = p.HostIP + ":" + host
		}
		parts = append(parts, fmt.Sprintf("%s→%d", host, p.Container))
	}
	return strings.Join(parts, ", ")
}

// catalogItem is one row of ls --catalog.
type catalogItem struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

// Install statuses of ls --catalog.
const (
	catalogInstalled = "installed"
	catalogNew       = "new"
	catalogRemoved   = "removed"
)

// catalogStatus maps a per-service state to an ls --catalog status.
func catalogStatus(st config.State) string {
	switch st {
	case config.StateNew:
		return catalogNew
	case config.StateRemoved:
		return catalogRemoved
	default:
		return catalogInstalled
	}
}

// catalogMeta reads a catalog service's sda.yaml from the binary.
func catalogMeta(name string) config.Meta {
	data, err := app.store.Catalog.ReadFile(name, config.MetaFileName)
	if err != nil {
		return config.DefaultMeta(name)
	}
	m, _, err := config.ParseMeta(data, name)
	if err != nil {
		return config.DefaultMeta(name)
	}
	return m
}

// listCatalog is ls --catalog: reads only the embedded catalog, the
// manifest and the disk.
func listCatalog(cmd *cobra.Command) error {
	newOnly, _ := cmd.Flags().GetBool("new")
	notInstalled, _ := cmd.Flags().GetBool("not-installed")
	names, err := app.store.Catalog.List()
	if err != nil {
		return err
	}
	items := []catalogItem{}
	for _, name := range names {
		st, err := app.store.State(name)
		if err != nil {
			return err
		}
		status := catalogStatus(st)
		if newOnly && status != catalogNew || notInstalled && status == catalogInstalled {
			continue
		}
		m := catalogMeta(name)
		items = append(items, catalogItem{Name: name, DisplayName: m.Name, Category: m.Category, Description: m.Description, Status: status})
	}
	sortByCategory(items, func(it catalogItem) (string, string) { return it.Category, it.Name })

	if wantsJSON(cmd) {
		utils.JSON(items)
		return nil
	}
	if len(items) == 0 {
		fmt.Println("No services found.")
		return nil
	}
	if err := writeCatalogTable(os.Stdout, items, useColor(cmd)); err != nil {
		return err
	}
	fmt.Println("Install with: sda up <name>  (or sda config reset <name> to install without starting)")
	return nil
}

func writeCatalogTable(w io.Writer, items []catalogItem, color bool) error {
	rows := [][]tableCell{{{Text: "NAME"}, {Text: "CATEGORY"}, {Text: "DESCRIPTION"}, {Text: "STATUS"}}}
	for _, it := range items {
		c := ""
		if color {
			switch it.Status {
			case catalogNew:
				c = colorGreen
			case catalogRemoved:
				c = colorDim
			}
		}
		rows = append(rows, []tableCell{{Text: it.Name, Color: c}, {Text: it.Category}, {Text: it.Description}, {Text: it.Status, Color: c}})
	}
	if err := renderTable(w, rows); err != nil {
		return fmt.Errorf("Failed to write output: %v", err)
	}
	return nil
}
