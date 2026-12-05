## sda connect

Open a client shell (or the web UI) of a service

### Synopsis

Run the service's client inside its container (e.g. psql, redis-cli), or open
its web UI in the browser with --web (or when it only has a web UI). Without a
member, the first connect entry of the service's sda.yaml is used.

```
sda connect <service> [member] [flags]
```

### Options

```
  -h, --help              help for connect
  -p, --password string   Password to render the command / URL with
  -w, --web               Open the web UI in the browser
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

