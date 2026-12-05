package cmd

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// fieldDiff is one setting whose value differs from the embedded default.
type fieldDiff struct {
	Field   string `json:"field"`
	Value   string `json:"value"`
	Default string `json:"default"`
	// Hidden marks a password whose values are not shown.
	Hidden bool `json:"hidden,omitempty"`
}

type serviceDiff struct {
	Name   string      `json:"name"`
	Fields []fieldDiff `json:"fields"`
}

// configDiff compares a user config with the defaults shipped in sda.
type configDiff struct {
	Path     string        `json:"path"`
	Settings []fieldDiff   `json:"settings"`
	Missing  []string      `json:"missing"` // default services absent from the user config
	Changed  []serviceDiff `json:"changed"` // default services the user config defines differently
	Custom   []string      `json:"custom"`  // user services that are not defaults
}

func newConfigDiffCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "diff",
		Short: "Compare the config file with the defaults built into sda",
		Long: `Compare the config file with the defaults built into this sda version,
service by service:

  missing  default services your config does not have (new in this version,
           or removed by you) - add them with 'sda config reset'
  changed  default services your config defines differently - restore one
           with 'sda config reset <service>'
  custom   your own services, which reset never touches`,
		Args: cobra.NoArgs,
		RunE: runConfigDiff,
	}
}

func runConfigDiff(cmd *cobra.Command, args []string) error {
	if err := ensureConfigFile(); err != nil {
		return err
	}
	_, user, err := readUserConfig()
	if err != nil {
		return err
	}
	defaults, err := defaultConfig()
	if err != nil {
		return err
	}
	d := diffConfigs(user, defaults)
	d.Path = cfgFile

	if utils.JSONMode() {
		utils.JSON(d)
		return nil
	}
	printConfigDiff(d)
	return nil
}

func diffConfigs(user, defaults config.Config) configDiff {
	d := configDiff{Settings: []fieldDiff{}, Missing: []string{}, Changed: []serviceDiff{}, Custom: []string{}}

	userTop := config.Config{Network: user.Network, Password: user.Password, Prefix: user.Prefix}
	defTop := config.Config{Network: defaults.Network, Password: defaults.Password, Prefix: defaults.Prefix}
	d.Settings = diffFields(userTop, defTop)

	for _, def := range defaults.Services {
		u := user.GetServiceByName(def.Name)
		if u == nil {
			d.Missing = append(d.Missing, def.Name)
			continue
		}
		if fields := diffFields(*u, def); len(fields) > 0 {
			d.Changed = append(d.Changed, serviceDiff{Name: def.Name, Fields: fields})
		}
	}
	for _, u := range user.Services {
		if !defaults.ServiceExists(u.Name) && !slices.Contains(d.Custom, u.Name) {
			d.Custom = append(d.Custom, u.Name)
		}
	}
	return d
}

func printConfigDiff(d configDiff) {
	fmt.Printf("Comparing %s with the defaults of sda %s\n", d.Path, versionOrDev())
	if len(d.Settings)+len(d.Missing)+len(d.Changed) == 0 {
		fmt.Println("\nNo differences from the defaults" + customSuffix(d.Custom))
		return
	}
	if len(d.Settings) > 0 {
		fmt.Println("\nSettings:")
		printFields(d.Settings, "  ")
	}
	if len(d.Missing) > 0 {
		fmt.Println("\nMissing default services (add with 'sda config reset'):")
		for _, n := range d.Missing {
			fmt.Printf("  + %s\n", n)
		}
	}
	if len(d.Changed) > 0 {
		fmt.Println("\nChanged default services (restore with 'sda config reset <service>'):")
		for _, s := range d.Changed {
			fmt.Printf("  ~ %s\n", s.Name)
			printFields(s.Fields, "      ")
		}
	}
	if len(d.Custom) > 0 {
		fmt.Println("\nCustom services (kept by reset):")
		for _, n := range d.Custom {
			fmt.Printf("  * %s\n", n)
		}
	}
}

func customSuffix(custom []string) string {
	if len(custom) == 0 {
		return ""
	}
	return fmt.Sprintf(" (plus %d custom service(s): %s)", len(custom), strings.Join(custom, ", "))
}

func printFields(fields []fieldDiff, indent string) {
	for _, f := range fields {
		if f.Hidden {
			fmt.Printf("%s%s: changed from the default\n", indent, f.Field)
			continue
		}
		fmt.Printf("%s%s: %s (default: %s)\n", indent, f.Field, f.Value, f.Default)
	}
}

func versionOrDev() string {
	if GitTag == "" {
		return "(dev)"
	}
	return GitTag
}

// secretFields are compared but never printed.
var secretFields = map[string]bool{"defaultPassword": true, "customPassword": true}

// diffFields compares two values of the same struct type field by field,
// naming fields by their YAML keys (e.g. docker.portMappings[0].host).
func diffFields(user, def any) []fieldDiff {
	u, d := map[string]string{}, map[string]string{}
	flattenFields("", reflect.ValueOf(user), u)
	flattenFields("", reflect.ValueOf(def), d)

	keys := map[string]bool{}
	for k := range u {
		keys[k] = true
	}
	for k := range d {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	var out []fieldDiff
	for _, k := range sorted {
		if u[k] == d[k] {
			continue
		}
		f := fieldDiff{Field: k, Value: display(u[k]), Default: display(d[k])}
		if secretFields[lastKey(k)] {
			f = fieldDiff{Field: k, Hidden: true}
		}
		out = append(out, f)
	}
	return out
}

func lastKey(path string) string {
	if i := strings.LastIndex(path, "."); i >= 0 {
		return path[i+1:]
	}
	return path
}

func display(v string) string {
	if v == "" {
		return `""`
	}
	return v
}

// flattenFields records every leaf of v under its dotted YAML path. Zero
// values are left out, so an absent key equals an empty one. Lists of
// scalars are one value; lists of structs are indexed.
func flattenFields(prefix string, v reflect.Value, out map[string]string) {
	switch v.Kind() {
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			tag := t.Field(i).Tag.Get("mapstructure")
			if tag == "" || tag == "-" || tag == "services" {
				continue
			}
			key := tag
			if prefix != "" {
				key = prefix + "." + tag
			}
			flattenFields(key, v.Field(i), out)
		}
	case reflect.Slice:
		if v.Len() == 0 {
			return
		}
		if v.Type().Elem().Kind() == reflect.Struct {
			for i := 0; i < v.Len(); i++ {
				flattenFields(fmt.Sprintf("%s[%d]", prefix, i), v.Index(i), out)
			}
			return
		}
		items := make([]string, v.Len())
		for i := range items {
			items[i] = fmt.Sprint(v.Index(i).Interface())
		}
		out[prefix] = "[" + strings.Join(items, ", ") + "]"
	default:
		if !v.IsZero() {
			out[prefix] = fmt.Sprint(v.Interface())
		}
	}
}
