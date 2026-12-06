package cmd

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

func newShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <service>",
		Short: "Show the details of a service",
		Long: `Show a service: description, project, state, folder, local files, its members
(containers, health, image, ports) and its endpoints. A member without a
container shows the image its compose file configures (with override.env
applied), so you can check it before sda up. A catalog service that is not
installed is described from the catalog.`,
		Args:              cobra.ExactArgs(1),
		RunE:              runShow,
		ValidArgsFunction: serviceCompletion{}.complete,
	}
	cmd.Flags().StringP("password", "p", "", "Password to render the endpoints with")
	return cmd
}

// showMember is one row of the member table.
type showMember struct {
	Member    string   `json:"member"`
	Container string   `json:"container"`
	State     string   `json:"state"`
	Health    string   `json:"health"`
	Image     string   `json:"image"`
	Ports     []lsPort `json:"ports"`
	Role      string   `json:"role"`
}

type showResult struct {
	Name            string                     `json:"name"`
	DisplayName     string                     `json:"displayName"`
	Description     string                     `json:"description"`
	Category        string                     `json:"category"`
	Installed       bool                       `json:"installed"`
	Project         string                     `json:"project,omitempty"`
	State           string                     `json:"state,omitempty"`
	Folder          string                     `json:"folder,omitempty"`
	OverrideEnv     map[string]string          `json:"overrideEnv,omitempty"`
	ComposeOverride bool                       `json:"composeOverride"`
	Members         []showMember               `json:"members"`
	Endpoints       []compose.RenderedEndpoint `json:"endpoints"`
	Warnings        []string                   `json:"warnings,omitempty"`
}

// catalogShow is show for a catalog service that is not installed.
type catalogShow struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	Members     []string `json:"members"`
	Endpoints   []string `json:"endpoints"`
	Installed   bool     `json:"installed"`
}

func runShow(cmd *cobra.Command, args []string) error {
	name := args[0]
	if _, err := installedService(name); err != nil {
		st, stateErr := app.store.State(name)
		if stateErr == nil && (st == config.StateNew || st == config.StateRemoved) {
			return showCatalog(name)
		}
		return err
	}
	e, p, err := prepareService(name, nil)
	if err != nil {
		return err
	}
	password, _ := cmd.Flags().GetString("password")
	stack, err := e.StackOf(name)
	if err != nil {
		return err
	}

	res := showResult{
		Name: name, DisplayName: p.Meta.Name, Description: p.Meta.Description, Category: p.Meta.Category,
		Installed: true, Project: p.Name, State: stack.State, Folder: p.Service.Dir,
		ComposeOverride: p.Service.OverrideFile != "", Members: []showMember{}, Endpoints: []compose.RenderedEndpoint{},
	}
	if env, err := config.ReadEnvFile(p.Service.OverrideEnvFile); err == nil && len(env.Keys()) > 0 {
		res.OverrideEnv = env.Values()
		if _, ok := res.OverrideEnv[compose.VarPassword]; ok {
			res.OverrideEnv[compose.VarPassword] = "****"
		}
	}

	var containers []compose.ComposeContainer
	if stack.State != compose.StateNotCreated {
		if containers, err = e.Ps(p); err != nil {
			return err
		}
	}
	// The resolved model (docker compose config) is read at most once: it
	// gives the configured image of members without a container and the
	// configured ports of a stack that is not running.
	var model *compose.Model
	var modelErr error
	resolvedModel := func() (*compose.Model, error) {
		if model == nil && modelErr == nil {
			model, modelErr = e.ResolvedModel(p)
		}
		return model, modelErr
	}
	for _, m := range p.Members {
		role := "internal"
		if p.Meta.IsEntry(m) {
			role = "entry"
		}
		if m == p.Meta.Primary {
			role = "entry, primary"
		}
		found := false
		for _, c := range containers {
			if c.Service != m {
				continue
			}
			found = true
			sm := showMember{Member: m, Container: c.Name, State: c.State, Health: c.Health, Image: c.Image, Ports: []lsPort{}, Role: role}
			for _, pub := range c.Publishers {
				if pub.PublishedPort == 0 || slices.ContainsFunc(sm.Ports, func(lp lsPort) bool { return lp.Host == pub.PublishedPort && lp.Container == pub.TargetPort }) {
					continue
				}
				ip := pub.URL
				if ip == "0.0.0.0" || ip == "::" {
					ip = ""
				}
				sm.Ports = append(sm.Ports, lsPort{Member: m, Host: pub.PublishedPort, Container: pub.TargetPort, HostIP: ip})
			}
			res.Members = append(res.Members, sm)
		}
		if !found {
			sm := showMember{Member: m, State: compose.StateNotCreated, Ports: []lsPort{}, Role: role}
			if resolved, err := resolvedModel(); err == nil {
				sm.Image = resolved.Services[m].Image
			}
			res.Members = append(res.Members, sm)
		}
	}
	if modelErr != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("cannot read the configured images: %v", modelErr))
	}

	if len(p.Meta.Endpoints) > 0 {
		// Same choice as serviceBindings, reusing the containers and model above.
		bindings := compose.BindingsFromPs(containers)
		configured := !stack.IsRunning()
		var err error
		if configured {
			var resolved *compose.Model
			if resolved, err = resolvedModel(); err == nil {
				bindings = compose.BindingsFromPorts(compose.PublishedPorts(resolved, nil))
			}
		}
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("cannot render endpoints: %v", err))
		} else {
			if configured && stack.State != compose.StateNotCreated {
				res.Warnings = append(res.Warnings, fmt.Sprintf("service '%s' is %s, endpoints show configured ports", name, stack.State))
			}
			eps, err := compose.RenderEndpoints(p, bindings, password)
			res.Endpoints = append(res.Endpoints, eps...)
			if err != nil {
				res.Warnings = append(res.Warnings, err.Error())
			}
		}
	}

	if utils.JSONMode() {
		utils.JSON(res)
		return nil
	}
	for _, w := range res.Warnings {
		warnf("%s", w)
	}
	return writeShow(os.Stdout, res)
}

// writeShow renders show's text output.
func writeShow(w io.Writer, res showResult) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", res.DisplayName)
	if res.Description != "" {
		fmt.Fprintf(&b, "%s\n", res.Description)
	}
	b.WriteString("\n")
	rows := [][]tableCell{
		{{Text: "Service:"}, {Text: res.Name}},
		{{Text: "Project:"}, {Text: res.Project}},
		{{Text: "State:"}, {Text: res.State}},
		{{Text: "Folder:"}, {Text: res.Folder}},
	}
	if res.Category != "" {
		rows = append(rows, []tableCell{{Text: "Category:"}, {Text: res.Category}})
	}
	env := "none"
	if len(res.OverrideEnv) > 0 {
		var kv []string
		for _, k := range slices.Sorted(maps.Keys(res.OverrideEnv)) {
			kv = append(kv, k+"="+res.OverrideEnv[k])
		}
		env = strings.Join(kv, ", ")
	}
	rows = append(rows, []tableCell{{Text: "override.env:"}, {Text: env}})
	override := "no"
	if res.ComposeOverride {
		override = "yes"
	}
	rows = append(rows, []tableCell{{Text: "compose.override.yaml:"}, {Text: override}})
	if err := renderTable(&b, rows); err != nil {
		return err
	}

	b.WriteString("\n")
	members := [][]tableCell{{{Text: "MEMBER"}, {Text: "CONTAINER"}, {Text: "STATE"}, {Text: "HEALTH"}, {Text: "IMAGE"}, {Text: "PORTS"}, {Text: "ROLE"}}}
	for _, m := range res.Members {
		members = append(members, []tableCell{
			{Text: m.Member}, {Text: orDash(m.Container)}, {Text: m.State}, {Text: orDash(m.Health)},
			{Text: orDash(m.Image)}, {Text: orDash(formatPorts(m.Ports))}, {Text: m.Role},
		})
	}
	if err := renderTable(&b, members); err != nil {
		return err
	}

	if len(res.Endpoints) > 0 {
		b.WriteString("\nEndpoints:\n")
		for _, ep := range res.Endpoints {
			fmt.Fprintf(&b, "  %s: %s\n", ep.Name, ep.URL)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// showCatalog describes a catalog service that is not installed, from the
// embedded catalog only: no Docker call, nothing written.
func showCatalog(name string) error {
	meta := catalogMeta(name)
	res := catalogShow{Name: name, DisplayName: meta.Name, Description: meta.Description, Category: meta.Category,
		Members: catalogMembers(name), Endpoints: endpointNames(meta.Endpoints)}
	if utils.JSONMode() {
		utils.JSON(res)
		return nil
	}
	fmt.Println(res.DisplayName)
	if res.Description != "" {
		fmt.Println(res.Description)
	}
	fmt.Println()
	rows := [][]tableCell{{{Text: "Service:"}, {Text: name}}}
	if res.Category != "" {
		rows = append(rows, []tableCell{{Text: "Category:"}, {Text: res.Category}})
	}
	rows = append(rows, []tableCell{{Text: "Members:"}, {Text: strings.Join(res.Members, ", ")}})
	if len(res.Endpoints) > 0 {
		rows = append(rows, []tableCell{{Text: "Endpoints:"}, {Text: strings.Join(res.Endpoints, ", ")}})
	}
	if err := renderTable(os.Stdout, rows); err != nil {
		return err
	}
	fmt.Printf("\nNot installed (sda up %s)\n", name)
	return nil
}

// catalogMembers reads the member names of a catalog service's compose file.
func catalogMembers(name string) []string {
	for _, f := range config.ComposeFileNames {
		data, err := app.store.Catalog.ReadFile(name, f)
		if err != nil {
			continue
		}
		var doc struct {
			Services map[string]yaml.Node `yaml:"services"`
		}
		if yaml.Unmarshal(data, &doc) != nil {
			return []string{}
		}
		return slices.Sorted(maps.Keys(doc.Services))
	}
	return []string{}
}
