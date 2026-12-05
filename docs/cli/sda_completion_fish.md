## sda completion fish

Generate the autocompletion script for fish

### Synopsis

Generate the autocompletion script for the fish shell.

To load completions in your current shell session:

	sda completion fish | source

To load completions for every new session, execute once:

	sda completion fish > ~/.config/fish/completions/sda.fish

You will need to start a new shell for this setup to take effect.


```
sda completion fish [flags]
```

### Options

```
  -h, --help              help for fish
      --no-descriptions   disable completion descriptions
```

### Options inherited from parent commands

```
      --config string   global config file; its directory is the config directory (default $HOME/.config/sda/sda.yaml)
      --json            output as json
  -y, --yes             answer yes to all questions
```

### SEE ALSO

* [sda completion](sda_completion.md)	 - Generate the autocompletion script for the specified shell

