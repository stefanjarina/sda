## sda config edit

Open the global sda.yaml or a service's files in $VISUAL / $EDITOR

### Synopsis

Open a config file in $VISUAL, $EDITOR, or a platform default (notepad on
Windows, vi elsewhere), then validate what was edited.

  sda config edit                    the global sda.yaml
  sda config edit <service>          services/<service>/compose.yaml
  sda config edit <service> --meta   services/<service>/sda.yaml
  sda config edit <service> --env    services/<service>/override.env

A catalog service that is not installed is installed first.

```
sda config edit [service] [flags]
```

### Options

```
      --env    Edit the service's override.env (saved variables), created if absent
  -h, --help   help for edit
      --meta   Edit the service's sda.yaml (metadata), created if absent
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda config](sda_config.md)	 - Inspect, edit, validate and upgrade the configuration

