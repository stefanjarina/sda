## sda forward

Forward a host port to a member's port (temporary access to internal members)

### Synopsis

Make a member's port reachable on 127.0.0.1 without touching compose files,
through a small socat container on the member's private network. Nothing is
persisted: the forward goes away with 'sda forward rm', 'sda stop' or 'sda rm'.

A clashing host port follows the service's portConflict setting. Tools running in Docker
reach a forward through host.docker.internal:<hostPort>.

```
sda forward <service> <member> <port>[:<hostPort>] [flags]
```

### Examples

```
  sda forward supabase db 5432          # 127.0.0.1:5432 -> db:5432
  sda forward supabase db 5432:15432    # 127.0.0.1:15432 -> db:5432
  sda forward ls
  sda forward rm supabase
```

### Options

```
  -a, --attach   Run in the foreground; Ctrl+C stops the forward
  -h, --help     help for forward
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps
* [sda forward ls](sda_forward_ls.md)	 - List port forwards
* [sda forward rm](sda_forward_rm.md)	 - Remove port forwards

