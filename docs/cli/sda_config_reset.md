## sda config reset

Upgrade or restore service folders from the catalog

### Synopsis

Write catalog files into service folders. The affected folders are copied to
backups/<timestamp>/ first.

  sda config reset               upgrade every outdated service (untouched by you);
                                 modified and conflicting ones are only listed
  sda config reset <service>...  restore these services from the catalog (installs
                                 new / removed ones); extra and local files stay
  sda config reset --all         restore every installed catalog service and the
                                 global sda.yaml

--include-local also deletes override.env and compose.override.yaml of the
affected services. Running services keep running: apply the new files with
'sda update <service>' or 'sda up <service>'.

```
sda config reset [service...] [flags]
```

### Options

```
      --all             Restore every installed catalog service and the global sda.yaml
  -h, --help            help for reset
      --include-local   Also delete override.env and compose.override.yaml of the affected services
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda config](sda_config.md)	 - Inspect, edit, validate and upgrade the configuration

