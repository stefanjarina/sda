## sda config diff

Compare the service folders with the catalog of this sda

### Synopsis

List every service that is not identical to this sda's catalog, with the
files that differ:

  outdated   untouched by you; the catalog has a newer version (sda config reset upgrades it)
  modified   you edited shipped files
  conflict   you edited shipped files and the catalog changed them too
  new        in the catalog, never installed (sda up <name>)
  removed    installed once, then deleted by you
  custom     your own service
  retired    no longer in the catalog

Local files (override.env, compose.override.yaml) never appear.

```
sda config diff [service...] [flags]
```

### Options

```
      --all    Also list services that are current
  -h, --help   help for diff
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda config](sda_config.md)	 - Inspect, edit, validate and upgrade the configuration

