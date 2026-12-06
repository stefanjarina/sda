package cmd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect, edit, validate and upgrade the configuration",
		Long: `Inspect, edit, validate and upgrade the configuration: the global sda.yaml and
the service folders in services/.

Unlike other commands, these do not load the configuration first, so they
still work when it is broken.`,
		// Replaces the root hook: only resolve the path, do not parse or
		// validate anything.
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			commandStarted = true
			return resolveConfigFile()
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

// openStore opens the catalog store of the config directory.
func openStore() (*config.Store, error) {
	return config.OpenStore(configDir(), shippedCatalog(), Version())
}

// catalogServiceState returns the state of name, with "Unknown service"
// (and close matches) when it is neither on disk nor in the catalog.
func catalogServiceState(store *config.Store, name string) (config.State, error) {
	st, err := store.State(name)
	if errors.Is(err, config.ErrUnknownService) {
		return "", unknownCatalogError(store, name)
	}
	return st, err
}

func unknownCatalogError(store *config.Store, name string) error {
	var candidates []string
	if states, err := store.States(); err == nil {
		for n := range states {
			candidates = append(candidates, n)
		}
	}
	slices.Sort(candidates)
	matches := closeMatches(name, candidates, 3)
	if len(matches) == 0 {
		return fmt.Errorf("Unknown service '%s'", name)
	}
	return fmt.Errorf("Unknown service '%s' (did you mean %s?)", name, strings.Join(matches, ", "))
}

func newConfigPathCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "path [service]",
		Short:             "Print the path of the global sda.yaml or of a service folder",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: serviceCompletion{}.complete,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := cfgFile
			if len(args) == 1 {
				store, err := openStore()
				if err != nil {
					return err
				}
				if _, err := catalogServiceState(store, args[0]); err != nil {
					return err
				}
				path = config.ServiceDir(configDir(), args[0])
			}
			if utils.JSONMode() {
				_, err := os.Stat(path)
				utils.JSON(map[string]any{"path": path, "exists": err == nil})
				return nil
			}
			fmt.Println(path)
			return nil
		},
	}
}

func newConfigEditCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "edit [service]",
		Short: "Open the global sda.yaml or a service's files in $VISUAL / $EDITOR",
		Long: `Open a config file in $VISUAL, $EDITOR, or a platform default (notepad on
Windows, vi elsewhere), then validate what was edited.

  sda config edit                    the global sda.yaml
  sda config edit <service>          services/<service>/compose.yaml
  sda config edit <service> --meta   services/<service>/sda.yaml
  sda config edit <service> --env    services/<service>/override.env

A catalog service that is not installed is installed first.`,
		Args:              cobra.MaximumNArgs(1),
		RunE:              runConfigEdit,
		ValidArgsFunction: serviceCompletion{withCatalog: true}.complete,
	}
	cmd.Flags().Bool("meta", false, "Edit the service's sda.yaml (metadata), created if absent")
	cmd.Flags().Bool("env", false, "Edit the service's override.env (saved variables), created if absent")
	return cmd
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
		if argv := compose.SplitArgs(strings.TrimSpace(os.Getenv(env))); len(argv) > 0 {
			return argv
		}
	}
	if runtime.GOOS == "windows" {
		return []string{"notepad"}
	}
	return []string{"vi"}
}

// metaSkeleton is written by config edit --meta when sda.yaml is absent.
func metaSkeleton(name string) string {
	return fmt.Sprintf(`# sda metadata of %[1]s. Every key is optional.
# name: %[1]s                  # display name
# description: One line shown by sda ls -a and sda show
# category: tools
# primary: <member>            # required when compose.yaml has several services
# entry: [<member>]            # members joined to the shared network (default: primary)
# connect:
#   - member: <member>         # default: primary
#     cli: sh                  # run by sda connect inside the container
#     web: 'http://{{.HOST}}:{{port 8080}}'
# endpoints:
#   - name: default
#     url: 'http://{{.HOST}}:{{port 8080}}'
`, name)
}

func runConfigEdit(cmd *cobra.Command, args []string) error {
	meta, _ := cmd.Flags().GetBool("meta")
	env, _ := cmd.Flags().GetBool("env")
	if meta && env {
		return fmt.Errorf("only one of --meta or --env can be specified")
	}
	if len(args) == 0 && (meta || env) {
		return fmt.Errorf("--meta and --env need a service (sda config edit <service> --meta)")
	}
	if err := initializeConfig(); err != nil {
		return err
	}

	if len(args) == 0 {
		argv := append(editorCommand(), cfgFile)
		if err := runEditor(argv); err != nil {
			return fmt.Errorf("Editor %q failed: %v", argv[0], err)
		}
		return reportValidation(validateScope("", true))
	}

	name := args[0]
	store, err := openStore()
	if err != nil {
		return err
	}
	st, err := catalogServiceState(store, name)
	if err != nil {
		return err
	}
	if st == config.StateNew || st == config.StateRemoved {
		if _, err := store.Install(name); err != nil {
			return fmt.Errorf("Failed to install '%s' from the catalog: %v", name, err)
		}
		if !utils.JSONMode() {
			fmt.Printf("Installed '%s' from the catalog\n", name)
		}
	}
	dir := config.ServiceDir(configDir(), name)
	var file string
	switch {
	case meta:
		file = filepath.Join(dir, config.MetaFileName)
		if err := createIfMissing(file, metaSkeleton(name)); err != nil {
			return err
		}
	case env:
		file = filepath.Join(dir, config.OverrideEnvName)
		if err := createIfMissing(file, config.EnvFileHeader+"\n"); err != nil {
			return err
		}
	default:
		if file = config.FindComposeFile(dir); file == "" {
			return fmt.Errorf("Service folder %s has no compose file (%s)", dir, strings.Join(config.ComposeFileNames, ", "))
		}
	}
	argv := append(editorCommand(), file)
	if err := runEditor(argv); err != nil {
		return fmt.Errorf("Editor %q failed: %v", argv[0], err)
	}
	return reportValidation(validateScope(name, false))
}

func createIfMissing(path, content string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0644)
}
