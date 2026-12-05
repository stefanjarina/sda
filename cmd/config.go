package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

// configUserSupplied records whether the config subcommand runs against a
// --config path (which is never created implicitly) or the default one.
var configUserSupplied bool

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect, edit and validate the sda config file",
		Long: `Inspect, edit and validate the sda config file (sda.yaml).

Unlike other commands, these do not load the config first, so they still
work when sda.yaml is broken.`,
		// Replaces the root hook: only resolve the path, do not parse or
		// validate the file.
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			commandStarted = true
			var err error
			configUserSupplied, err = resolveConfigFile()
			return err
		},
	}
	cmd.AddCommand(
		newConfigPathCmd(),
		newConfigEditCmd(),
		newConfigValidateCmd(),
		newConfigDiffCmd(),
		newConfigResetCmd(),
	)
	return cmd
}

func newConfigPathCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "path",
		Short: "Print the path of the active config file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if utils.JSONMode() {
				_, err := os.Stat(cfgFile)
				utils.JSON(map[string]any{"path": cfgFile, "exists": err == nil})
				return nil
			}
			fmt.Println(cfgFile)
			return nil
		},
	}
}

func newConfigEditCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "edit",
		Short: "Open the config file in $VISUAL / $EDITOR",
		Long: `Open the config file in $VISUAL, $EDITOR, or a platform default
(notepad on Windows, vi elsewhere), then validate it.`,
		Args: cobra.NoArgs,
		RunE: runConfigEdit,
	}
}

// runEditor runs the editor attached to the terminal. Tests replace it.
var runEditor = func(argv []string) error {
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

// editorCommand returns the editor argv: $VISUAL, then $EDITOR (both may
// carry arguments, e.g. "code --wait"), then a platform default.
func editorCommand() []string {
	for _, env := range []string{"VISUAL", "EDITOR"} {
		if argv := docker.SplitArgs(strings.TrimSpace(os.Getenv(env))); len(argv) > 0 {
			return argv
		}
	}
	if runtime.GOOS == "windows" {
		return []string{"notepad"}
	}
	return []string{"vi"}
}

func runConfigEdit(cmd *cobra.Command, args []string) error {
	if err := ensureConfigFile(); err != nil {
		return err
	}
	argv := append(editorCommand(), cfgFile)
	if err := runEditor(argv); err != nil {
		return fmt.Errorf("Editor %q failed: %v", argv[0], err)
	}
	return reportValidation(validateConfigFile(cfgFile))
}

// ensureConfigFile writes the default config when the default config path
// does not exist yet, like every other command does. A missing --config file
// is an error.
func ensureConfigFile() error {
	_, err := os.Stat(cfgFile)
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("Failed to read config %s: %v", cfgFile, err)
	}
	if configUserSupplied {
		return fmt.Errorf("Config file not found: %s", cfgFile)
	}
	if err := os.WriteFile(cfgFile, defaultCfgFile, 0600); err != nil {
		return fmt.Errorf("Error writing config file: %v", err)
	}
	return nil
}

// parseConfig decodes YAML the way initConfig does, using a private viper
// instance (no env overrides, no global state). The second result lists keys
// the config structs do not know, which usually are typos.
func parseConfig(data []byte) (config.Config, []string, error) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
		return config.Config{}, nil, err
	}
	var cfg config.Config
	if err := v.Unmarshal(&cfg); err != nil {
		return config.Config{}, nil, err
	}

	var unknown []string
	var strict config.Config
	if err := v.Unmarshal(&strict, func(dc *mapstructure.DecoderConfig) { dc.ErrorUnused = true }); err != nil {
		for _, line := range strings.Split(err.Error(), "\n") {
			if line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "*")); strings.Contains(line, "invalid keys") {
				unknown = append(unknown, line)
			}
		}
	}
	return cfg, unknown, nil
}

// defaultConfig returns the config embedded in this sda binary.
func defaultConfig() (config.Config, error) {
	cfg, _, err := parseConfig(defaultCfgFile)
	if err != nil {
		return config.Config{}, fmt.Errorf("embedded default config is invalid: %v", err)
	}
	return cfg, nil
}

// readUserConfig reads and parses the active config file.
func readUserConfig() ([]byte, config.Config, error) {
	data, err := os.ReadFile(cfgFile)
	if err != nil {
		return nil, config.Config{}, fmt.Errorf("Failed to read config %s: %v", cfgFile, err)
	}
	cfg, _, err := parseConfig(data)
	if err != nil {
		return nil, config.Config{}, fmt.Errorf("Failed to parse config %s: %v (run 'sda config validate')", cfgFile, err)
	}
	return data, cfg, nil
}
