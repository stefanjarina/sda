## sda eject

Print the fully resolved compose file of a service

### Synopsis

Print the compose file sda runs for a service: every file merged (including
sda's generated override), variables resolved, named <prefix>-<service>. It
runs without sda as long as the shared network exists:

  sda eject postgres -o postgres.yaml
  docker compose -f postgres.yaml up -d

The output contains the resolved password and absolute paths.

```
sda eject <service> [flags]
```

### Options

```
  -h, --help            help for eject
  -o, --output string   Write to this file instead of stdout
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

