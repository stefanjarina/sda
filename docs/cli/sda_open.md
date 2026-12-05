## sda open

Open a service in the browser

### Synopsis

Open a running service in the browser. Without an endpoint: its web UI (as
'sda connect --web'), else its first http(s) endpoint. With an endpoint: that
endpoint's URL, which must be http:// or https://.

```
sda open <service> [endpoint] [flags]
```

### Options

```
  -h, --help              help for open
  -p, --password string   Password to render the URL with
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

