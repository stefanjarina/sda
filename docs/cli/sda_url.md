## sda url

Print a service's connection string / URL

### Synopsis

Print the rendered URL of an endpoint (default: the first one) and nothing
else, for use in scripts:

  export DATABASE_URL=$(sda url postgres)

Ports are those the running service actually publishes. For a service that is
not running, the configured ports are used (with a note on stderr).

```
sda url <service> [endpoint] [flags]
```

### Options

```
  -h, --help              help for url
  -p, --password string   Password to render with (default: the service's SDA_PASSWORD)
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

