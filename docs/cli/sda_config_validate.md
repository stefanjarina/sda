## sda config validate

Check the configuration for errors

### Synopsis

Check the global sda.yaml and every service folder (or only the given one),
collecting every problem: YAML syntax, unknown keys, invalid values, folder
names, 'docker compose config' failures, members referenced by sda.yaml,
templates, and the shared network declared by a compose file.

Warnings: internal members publishing ports, build: sections, host ports
published by several services when one of them uses portConflict: fail, entry
member names shared by several services, projects
whose folder was deleted, and folders in services/ that are not services.

Exits 1 when there are errors; warnings alone exit 0.

```
sda config validate [service] [flags]
```

### Options

```
  -h, --help   help for validate
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda config](sda_config.md)	 - Inspect, edit, validate and upgrade the configuration

