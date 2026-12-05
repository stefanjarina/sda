## sda config

Inspect, edit, validate and upgrade the configuration

### Synopsis

Inspect, edit, validate and upgrade the configuration: the global sda.yaml and
the service folders in services/.

Unlike other commands, these do not load the configuration first, so they
still work when it is broken.

### Options

```
  -h, --help   help for config
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda](sda.md)	 - Simple Docker Apps
* [sda config diff](sda_config_diff.md)	 - Compare the service folders with the catalog of this sda
* [sda config edit](sda_config_edit.md)	 - Open the global sda.yaml or a service's files in $VISUAL / $EDITOR
* [sda config path](sda_config_path.md)	 - Print the path of the global sda.yaml or of a service folder
* [sda config reset](sda_config_reset.md)	 - Upgrade or restore service folders from the catalog
* [sda config validate](sda_config_validate.md)	 - Check the configuration for errors

