package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/catalog"
	"github.com/stefanjarina/sda/internal/config"
	"github.com/stefanjarina/sda/internal/utils"
)

// File changes reported by config diff.
const (
	changeChanged          = "changed"            // edited by you
	changeDeleted          = "deleted"            // a shipped file you deleted
	changeExtra            = "extra"              // a file you added (kept by reset)
	changeAddedInCatalog   = "added-in-catalog"   // new in this sda's catalog
	changeRemovedInCatalog = "removed-in-catalog" // no longer in the catalog
	changeChangedInCatalog = "changed-in-catalog" // updated in the catalog
	changeChangedByBoth    = "changed-by-both"    // edited by you and updated in the catalog
)

var changeText = map[string]string{
	changeChanged:          "changed",
	changeDeleted:          "deleted",
	changeExtra:            "extra",
	changeAddedInCatalog:   "new in catalog",
	changeRemovedInCatalog: "removed from catalog",
	changeChangedInCatalog: "changed in catalog",
	changeChangedByBoth:    "changed by you and in catalog",
}

type diffFile struct {
	Path   string `json:"path"`
	Change string `json:"change"`
}

type diffEntry struct {
	Name  string     `json:"name"`
	State string     `json:"state"`
	Files []diffFile `json:"files"`
}

func newConfigDiffCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "diff [service...]",
		Short: "Compare the service folders with the catalog of this sda",
		Long: `List every service that is not identical to this sda's catalog, with the
files that differ:

  outdated   untouched by you; the catalog has a newer version (sda config reset upgrades it)
  modified   you edited shipped files
  conflict   you edited shipped files and the catalog changed them too
  new        in the catalog, never installed (sda up <name>)
  removed    installed once, then deleted by you
  custom     your own service
  retired    no longer in the catalog

Local files (override.env, compose.override.yaml) never appear.`,
		RunE:              runConfigDiff,
		ValidArgsFunction: completeCatalogNames,
	}
	cmd.Flags().Bool("all", false, "Also list services that are current")
	return cmd
}

func runConfigDiff(cmd *cobra.Command, args []string) error {
	all, _ := cmd.Flags().GetBool("all")
	store, err := openStore()
	if err != nil {
		return err
	}
	states, err := store.States()
	if err != nil {
		return err
	}
	names := slices.Sorted(maps.Keys(states))
	if len(args) > 0 {
		names = nil
		for _, a := range args {
			if _, ok := states[a]; !ok {
				return unknownCatalogError(store, a)
			}
			if !slices.Contains(names, a) {
				names = append(names, a)
			}
		}
	}

	entries := []diffEntry{}
	for _, name := range names {
		st := states[name]
		if st == config.StateCurrent && !all && len(args) == 0 {
			continue
		}
		files, err := diffFiles(store, name, st)
		if err != nil {
			return err
		}
		entries = append(entries, diffEntry{Name: name, State: string(st), Files: files})
	}

	if utils.JSONMode() {
		utils.JSON(entries)
		return nil
	}
	if len(entries) == 0 {
		fmt.Println("Every service matches the catalog.")
		return nil
	}
	rows := [][]tableCell{}
	for _, e := range entries {
		var parts []string
		for _, f := range e.Files {
			parts = append(parts, fmt.Sprintf("%s (%s)", f.Path, changeText[f.Change]))
		}
		rows = append(rows, []tableCell{{Text: e.State}, {Text: e.Name}, {Text: strings.Join(parts, ", ")}})
	}
	return renderTable(os.Stdout, rows)
}

// diffFiles compares one service's disk (D), manifest (M) and catalog (C)
// file by file. A catalog service missing from the manifest compares
// against the catalog (M = C).
func diffFiles(store *config.Store, name string, st config.State) ([]diffFile, error) {
	files := []diffFile{}
	if !store.Catalog.Has(name) || !st.Installed() {
		return files, nil
	}
	cat, err := store.Catalog.Hash(name)
	if err != nil {
		return nil, err
	}
	man := cat
	if entry, ok := store.Manifest.Services[name]; ok {
		man = entry.Files
	}
	dir := config.ServiceDir(store.Dir, name)
	disk, err := diskHashes(dir)
	if err != nil {
		return nil, err
	}

	paths := map[string]bool{}
	for _, m := range []map[string]string{cat, man, disk} {
		for p := range m {
			paths[p] = true
		}
	}
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		if config.IsLocalFile(p) {
			continue
		}
		c, inC := cat[p]
		m, inM := man[p]
		d, inD := disk[p]
		if !inM && !inC {
			files = append(files, diffFile{p, changeExtra})
			continue
		}
		userChanged := inM && d != m // includes deletion (d == "")
		catalogChanged := c != m
		switch {
		case userChanged && catalogChanged:
			files = append(files, diffFile{p, changeChangedByBoth})
		case userChanged && !inD:
			files = append(files, diffFile{p, changeDeleted})
		case userChanged:
			files = append(files, diffFile{p, changeChanged})
		case catalogChanged && !inM:
			if !inD {
				files = append(files, diffFile{p, changeAddedInCatalog})
			} else if d != c {
				// The user's own file at a path the catalog now ships.
				files = append(files, diffFile{p, changeChangedByBoth})
			}
		case catalogChanged && !inC:
			files = append(files, diffFile{p, changeRemovedInCatalog})
		case catalogChanged:
			files = append(files, diffFile{p, changeChangedInCatalog})
		}
	}
	return files, nil
}

// diskHashes hashes every regular file below dir (slash-separated paths).
func diskHashes(dir string) (map[string]string, error) {
	out := map[string]string{}
	root := dir
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		root = resolved
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = catalog.HashBytes(data)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	return out, err
}
