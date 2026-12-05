package cmd

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/docker"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var GitTag string
var cfgFile string

//go:embed defaultConfig.yaml
var defaultCfgFile []byte

var rootCmd = newRootCmd()

// commandStarted is set once a command's flags and arguments have been
// validated and it begins to run; errors before that are usage errors.
var commandStarted bool

// newRootCmd builds the full sda command tree. Each call returns a fresh
// tree, so tests can execute commands without flag state leaking between
// runs.
func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:     "sda",
		Version: GitTag,
		Short:   "Simple Docker Apps",
		Long:    `Simple Docker Apps`,
		// Errors are reported once, as text or JSON, by handleError.
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			commandStarted = true
			return initConfig()
		},
	}

	root.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default is $HOME/.config/sda/sda.yaml)")
	root.PersistentFlags().Bool("json", false, "output as json")
	root.PersistentFlags().BoolP("yes", "y", false, "answer yes to all questions")
	_ = viper.BindPFlag("json", root.PersistentFlags().Lookup("json"))

	root.AddCommand(
		newCreateCmd(),
		newStartCmd(),
		newStopCmd(),
		newRestartCmd(),
		newRemoveCmd(),
		newListCmd(),
		newLogsCmd(),
		newShowCmd(),
		newConnectCmd(),
		newExecCmd(),
		newURLCmd(),
		newUpdateCmd(),
		newConfigCmd(),
	)

	return root
}

// Execute runs sda with the process arguments and exits with its status.
func Execute() {
	os.Exit(execute(rootCmd, os.Args[1:]))
}

// execute runs root with args and returns the exit code, reporting any error.
func execute(root *cobra.Command, args []string) int {
	commandStarted = false
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	return handleError(cmd, err, commandStarted)
}

// GetRootCommand returns the root command for documentation generation
func GetRootCommand() *cobra.Command {
	return rootCmd
}

type configReadAction int

const (
	configWriteDefaults configReadAction = iota
	configFail
)

func classifyConfigReadError(err error, userSupplied bool) (configReadAction, string) {
	var notFound viper.ConfigFileNotFoundError
	missing := errors.As(err, &notFound) || errors.Is(err, os.ErrNotExist)
	if missing {
		if userSupplied {
			return configFail, fmt.Sprintf("Config file not found: %s", cfgFile)
		}
		return configWriteDefaults, ""
	}
	return configFail, fmt.Sprintf("Failed to read config %s: %v", cfgFile, err)
}

// resolveConfigFile points cfgFile at the active config file: the --config
// value, or $HOME/.config/sda/sda.yaml (whose directory it creates). It
// reports whether the path was supplied by the user.
func resolveConfigFile() (userSupplied bool, err error) {
	if cfgFile != "" {
		return true, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	cfgPath := filepath.Join(home, ".config", "sda")
	cfgFile = filepath.Join(cfgPath, "sda.yaml")

	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		if err := os.MkdirAll(cfgPath, 0700); err != nil {
			return false, fmt.Errorf("Error creating config directory: %v", err)
		}
	}
	return false, nil
}

func initConfig() error {
	userSupplied, err := resolveConfigFile()
	if err != nil {
		return err
	}
	viper.SetConfigFile(cfgFile)

	viper.SetEnvPrefix("SDA")
	viper.AutomaticEnv()

	if err := viper.ReadInConfig(); err != nil {
		action, msg := classifyConfigReadError(err, userSupplied)
		switch action {
		case configWriteDefaults:
			if err := saveConfig(defaultCfgFile); err != nil {
				return err
			}
		default:
			return errors.New(msg)
		}
	}

	config.CONFIG = config.Config{}
	if err := viper.Unmarshal(&config.CONFIG); err != nil {
		return fmt.Errorf("Error reading config file: %v", err)
	}
	config.CONFIG.Dir = configDir(cfgFile)

	for i := range config.CONFIG.Services {
		if err := docker.ValidateServiceTemplates(&config.CONFIG.Services[i]); err != nil {
			return err
		}
	}
	return nil
}

// configDir returns the absolute directory of the active config file, which
// relative compose paths are resolved against.
func configDir(file string) string {
	dir := filepath.Dir(file)
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

func saveConfig(defaultConfig []byte) error {
	r := bytes.NewReader(defaultConfig)
	_ = viper.ReadConfig(r)

	if err := os.WriteFile(cfgFile, defaultConfig, 0600); err != nil {
		return fmt.Errorf("Error writing config file: %v", err)
	}
	return nil
}
