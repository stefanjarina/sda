## sda rm

Remove a service's containers (and volumes with --volumes)

### Synopsis

Remove the containers and the private network of a service (docker compose
down). The service folder and its override.env stay, so 'sda up' recreates it
with the same settings. --volumes also deletes its data. Port forwards of the
service are removed.

A project whose service folder was deleted ("(folder removed)" in sda ls) is
removed by name.

```
sda rm [service] [flags]
```

### Options

```
      --all       Remove every created service
  -h, --help      help for rm
      --running   Remove every running service
      --stopped   Remove every stopped service
      --volumes   Also remove the service's volumes (its data)
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

