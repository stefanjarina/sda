## sda ls

List services (default: running)

### Synopsis

List services. By default only running (and partially running) ones.

  -a  every installed service (a folder in services/), with its state; works
      without Docker (state unknown). Ends with a summary when the catalog has
      new services or upgrades.
  --catalog  everything this sda ships, installed or not (--new, --not-installed).

A project whose service folder was deleted is shown as "(folder removed)";
remove it with 'sda rm <name>'.

```
sda ls [flags]
```

### Options

```
  -a, --available       List every installed service
      --catalog         List every service shipped with sda and whether it is installed
  -c, --created         List every created service
  -f, --format string   Output format: table, json (default "table")
  -h, --help            help for ls
      --new             With --catalog: only services never installed
      --no-color        Disable color output
      --not-installed   With --catalog: only services that are not installed (new and removed)
  -r, --running         List running services (default)
  -s, --stopped         List stopped services
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

