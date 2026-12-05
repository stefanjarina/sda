package cmd

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/utils"
	"go.yaml.in/yaml/v3"
)

func newConfigResetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "reset [service...]",
		Short: "Merge or restore defaults built into sda into the config file",
		Long: `Bring defaults built into this sda version into the config file. Your
own services are never touched.

  sda config reset             add the default services your config is missing
  sda config reset <service>   restore these services to their default definition
  sda config reset --all       replace the whole file with the defaults

The previous file is saved next to it as sda.yaml.bak. Comments and
formatting of the rest of the file are kept (except with --all). Use
'sda config diff' to see what would change.`,
		RunE: runConfigReset,
	}
	cmd.Flags().Bool("all", false, "Replace the whole config file with the defaults")
	return cmd
}

func runConfigReset(cmd *cobra.Command, args []string) error {
	all, _ := cmd.Flags().GetBool("all")
	yes, _ := cmd.Flags().GetBool("yes")
	if all && len(args) > 0 {
		return fmt.Errorf("--all cannot be combined with service names")
	}
	if err := ensureConfigFile(); err != nil {
		return err
	}
	original, err := os.ReadFile(cfgFile)
	if err != nil {
		return fmt.Errorf("Failed to read config %s: %v", cfgFile, err)
	}

	var updated []byte
	var added, restored []string
	var question string
	if all {
		updated = defaultCfgFile
		question = fmt.Sprintf("Replace %s with the defaults? Custom services and settings will be lost (a backup is kept). (Y/n): ", cfgFile)
	} else {
		updated, added, restored, err = mergeDefaults(original, defaultCfgFile, args)
		if err != nil {
			return err
		}
		if len(added)+len(restored) == 0 {
			utils.Result("Config already has every default service; nothing to do")
			return nil
		}
		var parts []string
		if len(added) > 0 {
			parts = append(parts, "add "+strings.Join(added, ", "))
		}
		if len(restored) > 0 {
			parts = append(parts, "restore "+strings.Join(restored, ", ")+" to the defaults")
		}
		question = fmt.Sprintf("This will %s in %s. Continue? (Y/n): ", strings.Join(parts, " and "), cfgFile)
	}

	if !yes {
		if err := confirmOrCancel(question); err != nil {
			return err
		}
	}

	backup := cfgFile + ".bak"
	if err := os.WriteFile(backup, original, 0600); err != nil {
		return fmt.Errorf("Failed to write backup %s: %v", backup, err)
	}
	if err := os.WriteFile(cfgFile, updated, 0600); err != nil {
		return fmt.Errorf("Error writing config file: %v", err)
	}

	if utils.JSONMode() {
		utils.JSON(map[string]any{
			"ok": true, "path": cfgFile, "backup": backup, "all": all,
			"added": nonNil(added), "restored": nonNil(restored),
		})
		return nil
	}
	switch {
	case all:
		fmt.Printf("Replaced %s with the defaults\n", cfgFile)
	default:
		if len(added) > 0 {
			fmt.Printf("Added: %s\n", strings.Join(added, ", "))
		}
		if len(restored) > 0 {
			fmt.Printf("Restored: %s\n", strings.Join(restored, ", "))
		}
	}
	fmt.Printf("Backup of the previous config: %s\n", backup)
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// mergeDefaults returns userYAML with default services merged in. With no
// names it appends every default service the user config lacks; with names it
// replaces (or appends) exactly those, which must be default services. It
// edits the YAML node tree, so the user's comments, ordering and quoting
// survive.
func mergeDefaults(userYAML, defaultYAML []byte, names []string) (out []byte, added, restored []string, err error) {
	userDoc, err := parseYAMLDoc(userYAML)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("Failed to parse config %s: %v (run 'sda config validate')", cfgFile, err)
	}
	defDoc, err := parseYAMLDoc(defaultYAML)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("embedded default config is invalid: %v", err)
	}
	userSeq, err := servicesNode(userDoc, true)
	if err != nil {
		return nil, nil, nil, err
	}
	defSeq, err := servicesNode(defDoc, false)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("embedded default config: %v", err)
	}
	// `services: []` is a flow list; services are written as a block list.
	userSeq.Style &^= yaml.FlowStyle

	if len(names) == 0 {
		for _, def := range defSeq.Content {
			name := serviceNodeName(def)
			if indexOfService(userSeq, name) < 0 {
				userSeq.Content = append(userSeq.Content, def)
				added = append(added, name)
			}
		}
	} else {
		for _, name := range names {
			di := indexOfService(defSeq, name)
			if di < 0 {
				return nil, nil, nil, fmt.Errorf("'%s' is not a default service; reset only restores services built into sda", name)
			}
			if ui := indexOfService(userSeq, name); ui >= 0 {
				userSeq.Content[ui] = defSeq.Content[di]
				restored = append(restored, name)
			} else {
				userSeq.Content = append(userSeq.Content, defSeq.Content[di])
				added = append(added, name)
			}
		}
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(userDoc); err != nil {
		return nil, nil, nil, fmt.Errorf("Failed to encode config: %v", err)
	}
	if err := enc.Close(); err != nil {
		return nil, nil, nil, fmt.Errorf("Failed to encode config: %v", err)
	}
	out = buf.Bytes()
	if _, _, err := parseConfig(out); err != nil {
		return nil, nil, nil, fmt.Errorf("merged config does not parse: %v", err)
	}
	if bytes.Contains(userYAML, []byte("\r\n")) {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	return out, added, restored, nil
}

// parseYAMLDoc parses data into a document node holding a mapping. An empty
// file yields an empty mapping.
func parseYAMLDoc(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("top level must be a mapping")
	}
	return &doc, nil
}

// servicesNode returns the sequence under the top-level services key,
// creating an empty one when create is set and the key is missing or null.
func servicesNode(doc *yaml.Node, create bool) (*yaml.Node, error) {
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "services" {
			continue
		}
		v := root.Content[i+1]
		if v.Kind == yaml.SequenceNode {
			return v, nil
		}
		if create && v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
			*v = yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			return v, nil
		}
		return nil, fmt.Errorf("services must be a list")
	}
	if !create {
		return nil, fmt.Errorf("no services list")
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "services"}, seq)
	return seq, nil
}

func serviceNodeName(n *yaml.Node) string {
	if n.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == "name" {
			return n.Content[i+1].Value
		}
	}
	return ""
}

func indexOfService(seq *yaml.Node, name string) int {
	for i, n := range seq.Content {
		if serviceNodeName(n) == name {
			return i
		}
	}
	return -1
}
