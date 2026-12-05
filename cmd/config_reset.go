package cmd

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/catalog"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

func newConfigResetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "reset [service...]",
		Short: "Upgrade or restore service folders from the catalog",
		Long: `Write catalog files into service folders. The affected folders are copied to
backups/<timestamp>/ first.

  sda config reset               upgrade every outdated service (untouched by you);
                                 modified and conflicting ones are only listed
  sda config reset <service>...  restore these services from the catalog (installs
                                 new / removed ones); extra and local files stay
  sda config reset --all         restore every installed catalog service and the
                                 global sda.yaml

--include-local also deletes override.env and compose.override.yaml of the
affected services. Running services keep running: apply the new files with
'sda update <service>' or 'sda up <service>'.`,
		RunE:              runConfigReset,
		ValidArgsFunction: completeCatalogNames,
	}
	cmd.Flags().Bool("all", false, "Restore every installed catalog service and the global sda.yaml")
	cmd.Flags().Bool("include-local", false, "Also delete override.env and compose.override.yaml of the affected services")
	return cmd
}

type resetResult struct {
	Backup    string      `json:"backup,omitempty"`
	Upgraded  []string    `json:"upgraded"`
	Restored  []string    `json:"restored"`
	Installed []string    `json:"installed"`
	Global    bool        `json:"global"`
	Skipped   []diffEntry `json:"skipped"`
	nothing   bool
}

// resetNow is the backup timestamp. Tests replace it.
var resetNow = time.Now

func runConfigReset(cmd *cobra.Command, args []string) error {
	all, _ := cmd.Flags().GetBool("all")
	includeLocal, _ := cmd.Flags().GetBool("include-local")
	if all && len(args) > 0 {
		return fmt.Errorf("cannot specify services with --all")
	}
	if err := initializeConfig(); err != nil {
		return err
	}
	store, err := openStore()
	if err != nil {
		return err
	}
	states, err := store.States()
	if err != nil {
		return err
	}

	res := resetResult{Upgraded: []string{}, Restored: []string{}, Installed: []string{}, Skipped: []diffEntry{}}
	// targets: name -> what happens (upgraded / restored / installed).
	var upgrade, restore, install []string
	switch {
	case len(args) > 0:
		for _, name := range args {
			st, ok := states[name]
			if !ok {
				return unknownCatalogError(store, name)
			}
			switch {
			case st == config.StateNew || st == config.StateRemoved:
				install = appendUnique(install, name)
			case st == config.StateCustom || st == config.StateRetired:
				return fmt.Errorf("Service '%s' is not in the catalog of this sda (%s); nothing to reset it to", name, st)
			default:
				restore = appendUnique(restore, name)
			}
		}
	case all:
		for _, name := range slices.Sorted(maps.Keys(states)) {
			switch st := states[name]; st {
			case config.StateCurrent, config.StateOutdated, config.StateModified, config.StateConflict:
				restore = append(restore, name)
			case config.StateNew, config.StateRemoved:
				res.Skipped = append(res.Skipped, diffEntry{Name: name, State: string(st), Files: []diffFile{}})
			}
		}
		res.Global = true
	default:
		for _, name := range slices.Sorted(maps.Keys(states)) {
			switch st := states[name]; st {
			case config.StateOutdated:
				upgrade = append(upgrade, name)
			case config.StateModified, config.StateConflict:
				res.Skipped = append(res.Skipped, diffEntry{Name: name, State: string(st), Files: []diffFile{}})
			}
		}
	}

	touched := slices.Concat(upgrade, restore, install)
	if len(touched) == 0 && !res.Global {
		res.nothing = true
		return reportReset(res, all)
	}

	// Installing writes into folders that do not exist: only upgrades,
	// restores and the global file overwrite something worth a backup.
	needsBackup := len(upgrade) > 0 || len(restore) > 0 || res.Global

	if !yesFlag(cmd) {
		var parts []string
		if len(upgrade) > 0 {
			parts = append(parts, "upgrade "+strings.Join(upgrade, ", "))
		}
		if len(restore) > 0 {
			parts = append(parts, "restore "+strings.Join(restore, ", ")+" from the catalog")
		}
		if len(install) > 0 {
			parts = append(parts, "install "+strings.Join(install, ", "))
		}
		if res.Global {
			parts = append(parts, "reset the global sda.yaml")
		}
		if includeLocal {
			parts = append(parts, "delete their override.env and compose.override.yaml")
		}
		note := ""
		if needsBackup {
			note = " (a backup is made first)"
		}
		question := fmt.Sprintf("%s%s? (Y/n): ", capitalize(strings.Join(parts, "; ")), note)
		if err := confirmOrCancel(question); err != nil {
			return err
		}
	}

	if needsBackup {
		backup, err := store.Backup(slices.Concat(upgrade, restore), resetNow())
		if err != nil {
			return fmt.Errorf("Backup failed, nothing was changed: %v", err)
		}
		res.Backup = backup
		if res.Global {
			if data, err := os.ReadFile(cfgFile); err == nil {
				if err := os.WriteFile(filepath.Join(backup, config.GlobalFileName), data, 0600); err != nil {
					return fmt.Errorf("Backup failed, nothing was changed: %v", err)
				}
			}
		}
	}

	for _, name := range upgrade {
		if err := store.Materialize(name); err != nil {
			return fmt.Errorf("Failed to upgrade '%s': %v", name, err)
		}
		res.Upgraded = append(res.Upgraded, name)
	}
	for _, name := range restore {
		if err := restoreService(store, name); err != nil {
			return fmt.Errorf("Failed to restore '%s': %v", name, err)
		}
		res.Restored = append(res.Restored, name)
	}
	for _, name := range install {
		if err := store.Materialize(name); err != nil {
			return fmt.Errorf("Failed to install '%s': %v", name, err)
		}
		res.Installed = append(res.Installed, name)
	}
	if includeLocal {
		for _, name := range touched {
			dir := config.ServiceDir(store.Dir, name)
			for _, f := range config.LocalFileNames {
				if err := os.Remove(filepath.Join(dir, f)); err != nil && !os.IsNotExist(err) {
					return fmt.Errorf("Failed to delete %s of '%s': %v", f, name, err)
				}
			}
		}
	}
	if err := store.Save(); err != nil {
		return err
	}
	if res.Global {
		if err := os.WriteFile(cfgFile, catalog.DefaultGlobal(), 0600); err != nil {
			return fmt.Errorf("Failed to reset %s: %v", cfgFile, err)
		}
	}
	return reportReset(res, all)
}

// restoreService rewrites a service's shipped files from the catalog and
// deletes shipped files the catalog no longer has (the backup keeps them).
func restoreService(store *config.Store, name string) error {
	cat, err := store.Catalog.Hash(name)
	if err != nil {
		return err
	}
	if entry, ok := store.Manifest.Services[name]; ok {
		dir := config.ServiceDir(store.Dir, name)
		for rel := range entry.Files {
			if _, still := cat[rel]; !still && !config.IsLocalFile(rel) {
				if err := os.Remove(filepath.Join(dir, filepath.FromSlash(rel))); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
		}
	}
	return store.Materialize(name)
}

func reportReset(res resetResult, all bool) error {
	if utils.JSONMode() {
		utils.JSON(res)
		return nil
	}
	if res.Backup != "" {
		fmt.Printf("Backup: %s\n", res.Backup)
	}
	for _, n := range res.Upgraded {
		fmt.Printf("Upgraded '%s'\n", n)
	}
	for _, n := range res.Restored {
		fmt.Printf("Restored '%s' from the catalog\n", n)
	}
	for _, n := range res.Installed {
		fmt.Printf("Installed '%s' from the catalog\n", n)
	}
	if res.Global {
		fmt.Printf("Reset %s\n", cfgFile)
	}
	if res.nothing {
		fmt.Println("Nothing to upgrade.")
	}
	for _, s := range res.Skipped {
		if all {
			fmt.Printf("Skipped %s (%s; sda ls --catalog)\n", s.Name, s.State)
		} else {
			fmt.Printf("Skipped %s (%s; restore it with sda config reset %s)\n", s.Name, s.State, s.Name)
		}
	}
	if changed := slices.Concat(res.Upgraded, res.Restored); len(changed) > 0 {
		fmt.Println("Running services keep their old files until 'sda update <service>' or 'sda up <service>'.")
	}
	return nil
}

func appendUnique(s []string, v string) []string {
	if slices.Contains(s, v) {
		return s
	}
	return append(s, v)
}
