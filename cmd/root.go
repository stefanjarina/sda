package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// GitTag is the version injected at build time (-ldflags -X); see Version.
var GitTag string

// cfgFile is the --config flag: the global sda.yaml. Its directory is the
// config directory.
var cfgFile string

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
		Version: Version(),
		Short:   "Simple Docker Apps",
		Long: `Simple Docker Apps: local development services (databases, caches, queues,
tools) as Docker Compose stacks, one folder per service in the config directory.`,
		// Errors are reported once, as text or JSON, by handleError.
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			commandStarted = true
			// Completion scripts and TAB requests need no config (and must
			// not create one): completion functions load it themselves.
			if isCompletionCmd(cmd) {
				return nil
			}
			return loadApp()
		},
	}

	root.PersistentFlags().StringVar(&cfgFile, "config", "", "global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)")
	root.PersistentFlags().Bool("json", false, "output as json")
	root.PersistentFlags().BoolP("yes", "y", false, "answer yes to all questions")
	_ = viper.BindPFlag("json", root.PersistentFlags().Lookup("json"))
	root.SetVersionTemplate("sda {{.Version}}\n")

	root.AddCommand(
		newUpCmd(),
		newStartCmd(),
		newStopCmd(),
		newRestartCmd(),
		newRmCmd(),
		newUpdateCmd(),
		newLsCmd(),
		newLogsCmd(),
		newShowCmd(),
		newConnectCmd(),
		newOpenCmd(),
		newExecCmd(),
		newURLCmd(),
		newForwardCmd(),
		newEjectCmd(),
		newConfigCmd(),
		newVersionCmd(),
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
	completing = false
	completionLine = args
	app = nil
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	return handleError(cmd, err, commandStarted)
}

// GetRootCommand returns the root command for documentation generation
func GetRootCommand() *cobra.Command {
	return rootCmd
}

// resolveConfigFile points cfgFile at the active global file: the --config
// value, or $HOME/.config/sda/sda.yaml.
func resolveConfigFile() error {
	if cfgFile != "" {
		if abs, err := filepath.Abs(cfgFile); err == nil {
			cfgFile = abs
		}
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfgFile = filepath.Join(home, ".config", "sda", config.GlobalFileName)
	return nil
}

// configDir is the directory of the active global file.
func configDir() string {
	return filepath.Dir(cfgFile)
}

// initializeConfig creates the config directory on first run, silently
// (nothing is printed): the default global file and every catalog service.
func initializeConfig() error {
	if err := os.MkdirAll(configDir(), 0700); err != nil {
		return fmt.Errorf("Error creating config directory: %v", err)
	}
	if _, err := config.Initialize(cfgFile, shippedCatalog(), Version()); err != nil {
		return err
	}
	return nil
}

// loadApp is the root PersistentPreRunE: config directory, first run,
// global file, service discovery, catalog store. The engine is built on
// first use, so commands that need no Docker never look for it.
func loadApp() error {
	if err := resolveConfigFile(); err != nil {
		return err
	}
	if err := initializeConfig(); err != nil {
		return err
	}
	return loadState()
}

// loadState loads the existing global file, discovers the services and
// opens the catalog store into app.
func loadState() error {
	g, unknown, err := config.LoadGlobal(cfgFile)
	if err != nil {
		return fmt.Errorf("Failed to read config %v (sda config validate)", err)
	}
	if err := g.Validate(); err != nil {
		return fmt.Errorf("Invalid config %s: %s (sda config validate)", cfgFile, strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	if len(unknown) > 0 {
		warnf("%s: unknown keys (typo?): %s", cfgFile, strings.Join(unknown, ", "))
	}
	services, warnings, err := config.Discover(g.Dir)
	if err != nil {
		return fmt.Errorf("Failed to read services: %v", err)
	}
	for _, w := range warnings {
		if w.Kind != config.WarnNoComposeFile {
			warnf("%s", w.Message)
		}
	}
	store, err := config.OpenStore(g.Dir, shippedCatalog(), Version())
	if err != nil {
		return err
	}
	app = &appState{global: &g, services: services, store: store}
	return nil
}

// appState is what the root PersistentPreRunE loaded for the running command.
type appState struct {
	global   *config.Global
	services []config.Service
	store    *config.Store
	eng      *compose.Engine
}

var app *appState

// engine returns the compose engine, building it on first use.
func (a *appState) engine() (*compose.Engine, error) {
	if a.eng == nil {
		e, err := newEngine(a.global)
		if err != nil {
			return nil, err
		}
		a.eng = e
	}
	return a.eng, nil
}

// warnf prints a warning on stderr, in text mode only (warnings are
// about something wrong in this invocation; JSON mode keeps stderr for
// errors and compose's own output).
func warnf(format string, args ...any) {
	if utils.JSONMode() || completing {
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "warning: "+format+"\n", args...)
}
