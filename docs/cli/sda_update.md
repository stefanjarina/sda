## sda update

Pull the latest images and recreate what changed, keeping data

### Synopsis

Pull the images of a service (docker compose pull), then recreate only the
members whose image or config changed. A running service keeps running
(compose up --wait); a stopped one stays stopped (compose create). Volumes are
kept.

Changing the password or network needs 'sda up --recreate --password/--network'.

```
sda update [service] [flags]
```

### Options

```
      --all       Update every created service
  -h, --help      help for update
      --running   Update every running service
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

