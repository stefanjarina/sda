## sda logs

Show the logs of a service

### Synopsis

Show the logs of a service (docker compose logs): every member, prefixed with
its name, or only the given member. The output is a raw stream, also with --json.

```
sda logs <service> [member] [flags]
```

### Options

```
  -f, --follow       Follow log output
  -h, --help         help for logs
      --tail int     Number of lines to show from the end of the logs (-1 = all) (default 100)
      --timestamps   Show timestamps
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

