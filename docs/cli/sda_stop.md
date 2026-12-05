## sda stop

Stop a running service

### Synopsis

Stop the containers of a service (docker compose stop), keeping them and their
data. Port forwards of the service are removed.

```
sda stop [service] [flags]
```

### Options

```
      --all       Stop every created service
  -h, --help      help for stop
      --running   Stop every running service
      --stopped   Stop every stopped service
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

