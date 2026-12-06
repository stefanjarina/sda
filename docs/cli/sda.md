## sda

Simple Docker Apps

### Synopsis

Simple Docker Apps: local development services (databases, caches, queues,
tools) as Docker Compose stacks, one folder per service in the config directory.

### Options

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
  -h, --help            help for sda
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda completion](sda_completion.md)	 - Generate the autocompletion script for the specified shell
* [sda config](sda_config.md)	 - Inspect, edit, validate and upgrade the configuration
* [sda connect](sda_connect.md)	 - Open a client shell (or the web UI) of a service
* [sda eject](sda_eject.md)	 - Print the fully resolved compose file of a service
* [sda exec](sda_exec.md)	 - Run a command inside a running service container
* [sda forward](sda_forward.md)	 - Forward a host port to a member's port (temporary access to internal members)
* [sda logs](sda_logs.md)	 - Show the logs of a service
* [sda ls](sda_ls.md)	 - List services (default: running)
* [sda open](sda_open.md)	 - Open a service in the browser
* [sda restart](sda_restart.md)	 - Restart a service
* [sda rm](sda_rm.md)	 - Remove a service's containers (and volumes with --volumes)
* [sda show](sda_show.md)	 - Show the details of a service
* [sda start](sda_start.md)	 - Start a created service, changing nothing
* [sda stop](sda_stop.md)	 - Stop a running service
* [sda up](sda_up.md)	 - Create and start a service, or apply config changes to it
* [sda update](sda_update.md)	 - Pull the latest images and recreate what changed, keeping data
* [sda url](sda_url.md)	 - Print a service's connection string / URL
* [sda version](sda_version.md)	 - Print the sda version

