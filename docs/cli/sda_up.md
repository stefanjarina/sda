## sda up

Create and start a service, or apply config changes to it

### Synopsis

Bring a service to "running" from any state (docker compose up --wait):
create it if needed, start what is stopped and recreate only the members whose
image or config changed. Safe to run repeatedly. A catalog service that is not
installed yet is installed first.

--port, --env, --network, --password and --version are saved in the service's
override.env, so later commands (and a later 'up --recreate') reuse them. Drop
them with 'sda config edit <service> --env'.

Without a service, lists the installed services (like 'sda ls -a').

```
sda up [service] [flags]
```

### Examples

```
  sda up postgres
  sda up postgres --port 5433:5432 --password secret
  sda up postgres --recreate --volumes -y   # start over with empty data
```

### Options

```
  -e, --env stringArray    Set a compose variable KEY=VALUE in override.env (repeatable). It reaches a container only if the compose file references ${KEY}
  -h, --help               help for up
  -n, --network string     Shared network to join (saved as SDA_NETWORK)
      --no-start           Create (or update) the containers without starting them
      --no-wait            Do not wait for healthchecks / the running state
  -p, --password string    Password (saved as SDA_PASSWORD)
      --port stringArray   Publish a container port on another host port: [IP:]HOST:CONTAINER[@member] (repeatable)
      --pull               Pull the images first
      --random-port        Publish clashing host ports on random free ports (portConflict: random for this run)
      --recreate           Recreate every container even if nothing changed
      --version string     Image tag (saved as SDA_VERSION)
      --volumes            With --recreate: delete the service's volumes first (data is lost)
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

