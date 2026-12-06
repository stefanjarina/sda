## sda show

Show the details of a service

### Synopsis

Show a service: description, project, state, folder, local files, its members
(containers, health, image, ports) and its endpoints. A member without a
container shows the image its compose file configures (with override.env
applied), so you can check it before sda up. A catalog service that is not
installed is described from the catalog.

```
sda show <service> [flags]
```

### Options

```
  -h, --help              help for show
  -p, --password string   Password to render the endpoints with
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps

