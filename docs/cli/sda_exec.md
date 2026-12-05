## sda exec

Run a command inside a running service container

### Synopsis

Run an ad-hoc command inside a running member of a service (default: its
primary member). Put the command after '--' so its flags are not read as sda
flags. A TTY is allocated only when stdin and stdout are terminals, so input
can be piped in. sda exits with the command's exit code.

```
sda exec <service> [member] -- <command...> [flags]
```

### Examples

```
  sda exec postgres -- psql -U postgres -c '\l'
  sda exec redis -- redis-cli ping
  sda exec supabase db -- psql -U postgres < dump.sql
```

### Options

```
  -h, --help   help for exec
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

