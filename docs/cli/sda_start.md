## sda start

Start a created service, changing nothing

### Synopsis

Start the containers of a service that already exists (docker compose start).
Nothing is created or recreated: use 'sda up' to create a service or apply
config changes.

```
sda start [service] [flags]
```

### Options

```
      --all       Start every created service
  -h, --help      help for start
      --running   Start every running service
      --stopped   Start every stopped service
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

