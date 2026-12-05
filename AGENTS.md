# Project Context: sda (Simple Docker Apps)

## Overview

`sda` is a Go-based CLI tool for spinning up local development servers (databases, caches,
queues, whole stacks such as Supabase) with Docker Compose. Every service is a folder holding a
`compose.yaml` plus optional sda metadata; sda ships a catalog of ready-made service folders and
manages them with short, consistent commands (`sda up postgres`, `sda url postgres`, ...).

The v2 design (compose-only) is specified in `spec/` (`00-background.md` ... `05-implementation.md`).
The spec is the source of truth for behaviour, messages and decisions (`D<n>`); this file is the
map of the code.

## Key Features

* **Compose only:** every service, single-container or multi-member stack, is a compose project
  named `<prefix>-<service>`
* **Catalog:** shipped service folders embedded in the binary, materialized into the config
  directory on first use, upgradable per file (`config diff` / `config reset`)
* **Custom services:** any folder under `services/` with a compose file is a service
* **Shared network:** entry members join one external network so stacks can reach each other
* **Port handling:** conflict check before `up`, `portConflict: fail|increment|random`,
  `--port` / `--random-port`, saved in `override.env`
* **Templates:** connect commands and endpoints (`{{.PASSWORD}}`, `{{port N}}`, `{{env "X"}}`)
* **Bulk operations:** `--all`, `--running`, `--stopped`
* **JSON output:** `--json` (one document on stdout) for every command

## Key Technologies

* **Language:** Go (1.27)
* **CLI Framework:** [Cobra](https://github.com/spf13/cobra)
* **Config decoding:** `go.yaml.in/yaml/v3` + `github.com/go-viper/mapstructure/v2` (strict, reports unknown keys).
  Viper is only used for the `--json` flag binding (`utils.JSONMode`), not for config files.
* **Container Runtime:** `docker` CLI + `docker compose` plugin, invoked via `os/exec` (no Docker SDK)
* **Task Runner:** [Task](https://taskfile.dev/)
* **Interactive Prompts:** [Promptkit](https://github.com/erikgeiser/promptkit)

## Architecture

### Entry Point

* `main.go` calls `cmd.Execute()`

### CLI Commands (`cmd/`)

* `root.go` - `newRootCmd()` builds the tree; `resolveConfigFile()` / `configDir()`;
  `initializeConfig()` (first run: writes the global `sda.yaml` and materializes the catalog);
  `loadApp()` in the root `PersistentPreRunE` loads the global file, discovers services and opens
  the manifest store into the global `app` (`appState{global, services, store}` + lazy `engine()`);
  `Execute()` sets the exit code
* `errors.go` - `handleError()`, `errCancelled`, `errReported`, `exitCodeError`, and the test
  seams `newEngine` (= `compose.New`), `shippedCatalog` (= `catalog.Embedded`), `openURL`,
  `confirm`, `confirmOrCancel`
* `helpers.go` - service lookup (`installedService`, `prepareService`, `unknownServiceError` with
  close matches), `requireMember`, `notCreatedError`/`notRunningError`, format flags
  (`addFormatFlag`, `wantsJSON`), and the bulk machinery (`addBulkFlags`, `bulkSpec`, `runBulk`)
* `up.go` - create if needed, then start (`docker compose up --detach`); installs a catalog
  service on first use; `--port`/`--password`/`--version`/`--network`/`-e` persist to `override.env`
* `start.go`, `stop.go`, `restart.go`, `rm.go` - lifecycle + bulk; `stop`/`rm` remove forwards;
  `rm` also removes orphaned projects
* `update.go` - `compose pull` + `up` (`--no-start` when the stack is not running)
* `ls.go` - running/created/stopped/available views, `--catalog [--new|--not-installed]`, orphans
* `table.go` - `renderTable()`, ANSI- and wide-rune-aware column alignment
* `logs.go`, `show.go`, `connect.go`, `open.go`, `exec.go`, `url.go` - inspection and access;
  `exec` keeps the `stdioIsTerminal` seam (`-T` when not a terminal) and passes the exit code through
* `forward.go` - `forward`, `forward ls`, `forward rm` (helper containers publishing an internal
  member's port on 127.0.0.1)
* `eject.go` - print / write the resolved compose file (`docker compose config`)
* `config.go` - `config path`, `config edit` (`runEditor` seam); its own `PersistentPreRunE` only
  resolves the path, so `config *` works on a broken config
* `config_validate.go` - `validateScope()`: collects every error/warning (`validationReport`),
  per service in parallel
* `config_diff.go` - per-file comparison of installed catalog services with the embedded catalog
* `config_reset.go` - upgrade outdated services, restore named ones, `--all`; backs up first
  (`resetNow` seam for the backup timestamp)

### Configuration Layer (`internal/config/`)

* `global.go` - `Global{Prefix, Network, Password, PortConflict}`, `LoadGlobal`, `Validate`
* `service.go` - `Service{Name, Dir, Meta, ComposeFile, ...}`, `Discover(configDir)` (+ warnings
  for invalid / reserved folder names), `LoadService`, `FindComposeFile`
* `meta.go` - service `sda.yaml`: `Meta{Name, Description, Category, Primary, Entry, Connect,
  Endpoints}`, defaults, `Resolve(members)`, `Validate`
* `names.go` - service name / prefix / network name rules (`ls`, `rm` are reserved)
* `dotenv.go` - `override.env` read/update preserving comments and order
* `manifest.go` - `catalog.lock.json`, `Store` (`State`, `States`, `Install`, `Materialize`,
  `Backup`, `RequireInstalled`), `Initialize` (first run); per-service states current, outdated,
  modified, conflict, new, removed, retired, custom, dropped
* `decode.go` - strict YAML decoding shared by the global and service files

### Catalog (`internal/catalog/`)

* `catalog.go` - embedded FS (`Embedded()`), `List`, `Has`, `Files`, `ReadFile`, `Hash`,
  `DefaultGlobal()`
* `services/<name>/` - one folder per shipped service (`compose.yaml`, `sda.yaml`, companions);
  `services/supabase/` is the multi-member stack, upstream's files with the adaptations listed
  in its `compose.yaml` header
* `default-sda.yaml` - the default global config
* `conventions_test.go` - rules every shipped service must follow (see `spec/04-catalog.md`),
  plus `TestCatalogTemplatesRender` (every template renders against the default model)
* `readme_test.go` - the service table in `README.md` (between the `catalog:start` / `catalog:end`
  markers) must match the catalog; `-update` rewrites it

### Compose Engine (`internal/compose/`)

* `api.go` - `Engine`; `New(global)` resolves `docker` on `PATH`; `NewWithRunner(global, runner)`
  for tests (host port probe off, streams discarded); seams `Environ`, `FreePort`,
  `DockerIsLocal`, `HostPortInUse`
* `runner.go` - `Runner` interface + `ExecRunner`, the only place a process is started
* `dockertest/` - `FakeRunner`: records argv + env, answers from stubs
  (`On(tokens...).Returns/Fails/FailsWith/Times`), plus `ps` / `compose ps` line helpers
* `exec.go` - `capture` / `run` / `runInteractive`; daemon-down stderr is mapped to
  "Docker is not running"; `ExitCode(err)`
* `project.go` - `Prepare(svc, flags)` -> `Project` (file set, generated `sda.compose.yaml`
  override in the user cache dir, resolved variables), `ProjectName`, `Members`
* `model.go` - `docker compose config --format json` (resolved and `--no-interpolate` raw)
  parsing, `PublishedPorts`, `ConfigYAML`, `ValidateConfig`
* `status.go` - `Status()` / `StackOf()` group `docker ps` by compose project (states running,
  partial, stopped, created); `Ps` (`compose ps`), `ParsePorts`, `Volumes`
* `lifecycle.go` - `Up`, `Start`, `Stop`, `Restart`, `Down`, `DownProject`, `Pull`, `Logs`,
  `Exec`, `EnsureNetwork`
* `ports.go` - conflict check, `ResolvePorts` (strategies), `--port` parsing
  (`ParsePortFlag`, `PortRequestVars`), `Project.Persist`
* `templates.go` - `Render`, `RenderEndpoints`, `BindingsFromPs` / `BindingsFromPorts`
* `forward.go` - `StartForward`, `ListForwards`, `RemoveForwards`
* `shellwords.go` - `SplitArgs()` for connect commands

### Utilities (`internal/utils/`)

* `output.go` - Message, Result, Error, JSON output; `JSONMode`
* `prompts.go` - confirmation prompts (refused in JSON mode)
* `commands.go` - `OpenURL` (browser launch)
* `customFlags.go` - `Enum` flag type

### Build Tools (`bin/`, not shipped)

* `gendocs/main.go` - markdown + man pages from the Cobra tree into `docs/` (gitignored,
  `-output`); stale pages are removed first
* `increment_version/main.go` - creates the next semver git tag (patch by default)

### Testing

* Unit tests live next to the code (`*_test.go`); engine fixtures (real `docker compose config`
  / `ps` output) in `test/fixtures/compose/`
* `cmd/harness_test.go` - `newHarness(t)`: temp config dir with fixture services (postgres,
  redis, a 3-member `stack`), a `FakeRunner` behind `newEngine`, scripted prompt answers,
  stubbed `openURL` / `runEditor` / `stdioIsTerminal`, and a fixed test catalog behind the
  `shippedCatalog` seam (`testCatalogServices`: eight real folders), so adding a catalog service
  changes no cmd test; `run(...)` returns exit code + stdout/stderr
* `cmd/testdata/*.golden` - exact expected `ls` / `show` table output; `go test ./cmd -update`
  rewrites them (review the diff before committing)
* Tests never open sockets or start processes: the engine runs on a `FakeRunner`
  (`NewWithRunner` stubs `FreePort` and turns the host port probe off)
* `task test-integration` - tests behind the `integration` build tag (need Docker)
* Run `task test` for current coverage numbers (do not hardcode them here)

## Build and Run

### Prerequisites

* Go 1.27 (see `go.mod`)
* Docker CLI with the Docker Compose v2 plugin (`docker compose`), daemon running
* `task` (optional, for convenience)

### Commands (using `task`)

* **Build:** `task build` (outputs to `publish/sda.exe` or `publish/sda`)
* **Run:** `task run -- [command]` (runs the built binary)
* **Build and Run:** `task runb`
* **Test:** `task test` (`go test -v ./...` with coverage); `task test-integration`
* **Build All Platforms:** `task build-all`
* **Generate Docs:** `task docs` (CLI reference + README service table)
* **Clean:** `task clean`
* **Version Increment:** `task increment -- [--major | --minor] [--dry-run] [--yes]`

### Commands (standard Go)

* **Build:** `go build -o publish/sda main.go`
* **Run:** `go run main.go [command]`
* **Test:** `go test ./...`
* **Generate Docs:** `go run bin/gendocs/main.go [-output docs]`

When smoke-testing against a real Docker, use a temp `--config <dir>/sda.yaml` with a non-default
`prefix` / `defaultNetwork`, and clean up the containers, volumes and network afterwards.

## Configuration

Full reference: `spec/01-configuration.md`.

```text
~/.config/sda/                   # config directory = directory of the --config file
├── sda.yaml                     # global: prefix, defaultNetwork, defaultPassword, portConflict
├── catalog.lock.json            # manifest of materialized shipped files (sda-owned)
├── backups/<timestamp>/         # written by config reset
└── services/
    ├── postgres/                # catalog service
    │   ├── compose.yaml         # shipped
    │   ├── sda.yaml             # shipped metadata (optional for custom services)
    │   └── override.env         # local: saved up --port/--password/... variables
    └── myapp/compose.yaml       # custom service
```

* First run (missing global file, also for `--config`) writes the default global `sda.yaml` and
  materializes the catalog.
* A catalog service that is not installed is installed by `up` (and `config edit` / `reset`);
  other commands fail with `Service 'x' is not installed`.
* Compose project `<prefix>-<service>`; containers keep Compose's names (`sda-postgres-postgres-1`).
  Projects named `<prefix>-*` without a matching folder are orphans (`ls`, `rm`, `config validate`).

## Command Reference

Full behaviour, messages and JSON shapes: `spec/03-commands.md`.

```bash
sda up [service]          # no service: same as ls -a
  --port [IP:]HOST:CONTAINER[@member]  --random-port  -p/--password  --version  -n/--network
  -e/--env KEY=VALUE  --pull  --recreate [--volumes]  --no-start  --no-wait
sda start|stop|restart|rm [service|--all|--running|--stopped]   # rm --volumes; restart rejects --stopped
sda update [service|--all|--running]
sda ls [-r|-c|-s|-a] [--catalog [--new|--not-installed]] [-f table|json] [--no-color]
sda logs <service> [member] [-f] [--tail N] [--timestamps]
sda show <service> [-p PASS]
sda connect <service> [member] [-w] [-p PASS]
sda open <service> [endpoint] [-p PASS]
sda exec <service> [member] -- <command...>
sda url <service> [endpoint] [-p PASS]
sda forward <service> <member> <port>[:<hostPort>] [-a]
sda forward ls
sda forward rm <service> [member] [port] | --all
sda eject <service> [-o FILE]
sda config path [service]
sda config edit [service] [--meta|--env]
sda config validate [service]
sda config diff [service...] [--all]
sda config reset [service...] [--all] [--include-local]
```

Global flags: `--config <file>`, `--json`, `-y/--yes`.

## Development Conventions

### Code Patterns

**Error Handling:** commands use `RunE` and return errors; nothing in `cmd/` or `internal/` calls
`os.Exit` except `Execute()`. `handleError()` prints the error once (stderr in text mode, a
`{"error": ...}` document on stdout in JSON mode) and returns exit code 1. Return `errReported`
when the command already printed its own failure output (bulk JSON documents).

**Output streams (D26):** stdout carries the command's result including informational lines;
stderr only errors and warnings about something wrong or degraded in this invocation. A
successful command on a healthy config writes nothing to stderr (tests assert this with
`result.ok`). Warnings go through `warnf` (text mode only).

**Confirmation Prompts:** use `confirmOrCancel` (or `confirm` when "no" is not a cancellation).
Declining returns `errCancelled` (exit 0, silent). In JSON mode prompts are refused without `-y`.

**Service access:**

```go
e, p, err := prepareService(name, nil) // installed service -> engine + prepared Project
if err != nil {
    return err
}
st, err := e.StackOf(p.Name)
```

### Testing Conventions

* Standard `testing` package, table-driven where appropriate
* Command tests go through `newHarness(t)`; engine tests assert the exact argv/env recorded by
  `dockertest.FakeRunner`
* Target: 70%+ coverage on core logic; run `task test` for current numbers

### Formatting and Style

* Standard Go formatting (`gofmt`)
* No emojis in code (only in output where appropriate, e.g. status icons)
* Clear, descriptive error messages, matching the wording quoted in `spec/03-commands.md`

### Status Icons (`ls`)

* ● green - running
* ◐ yellow - partial (some members running)
* ✗ red - stopped
* ○ yellow - created; dim - not created (`ls -a`)
* ? dim - unknown (Docker not reachable, `ls -a`)

## Development Workflow

### Adding a New Command

1. Create `cmd/{command}.go` with a `new{Command}Cmd() *cobra.Command` constructor (Use, Short,
   Long, Args, `RunE`) that also registers its flags
2. Add it to the `AddCommand` list in `newRootCmd()` (no `init()` registration)
3. Get the engine via `prepareService` / `app.engine()` (never `compose.New` directly) and prompts
   via `confirm` / `confirmOrCancel`
4. Return errors instead of exiting
5. Add tests through `newHarness(t)`
6. Regenerate docs: `task docs`

### Adding a New Engine Operation

1. Add a method on `*Engine` in `internal/compose/`; build compose argv only via `Project.Args()`
2. Read config from `e.Global()`, never a package global
3. Test with `NewWithRunner(global, &dockertest.FakeRunner{})` and assert the recorded argv

### Adding a Catalog Service

1. Create `internal/catalog/services/<name>/` with `compose.yaml` (header comment first) and
   `sda.yaml` (`name`, `description`, `category`; `primary` only for multi-member stacks)
2. Follow `spec/04-catalog.md`: `${SDA_VERSION:-<tag>}` images, `${SDA_PASSWORD:-Start123++}`,
   `"${SDA_PORT_<N>:-<host>}:<N>"` ports (`SDA_PORT_<MEMBER>_<N>` in stacks), named volumes,
   healthchecks on entry members, no `container_name` / `restart` / `build`
3. Upstream stacks (like `supabase`): keep upstream files byte-identical where possible and list
   every adaptation in the `compose.yaml` header, so the next upstream update can reapply them
4. `go test ./internal/catalog` (conventions, templates, README table: run `task docs` to
   regenerate it), then `go test -tags integration -run TestIntegrationCatalogConfig ./internal/compose`
   (`docker compose config` with sda's override), then smoke-test `sda up <name>` against Docker
5. Catalog files are embedded as-is and must stay LF (`.gitattributes` forces it; check files
   copied from elsewhere for CRLF)

## Important Implementation Details

Behaviour lives in `spec/`; these are the traps in the code:

* **Variable priority** (`Engine.variables`): built-ins < `SDA_*` from the environment <
  `override.env` < flags. They reach compose as process environment, which Compose ranks above
  the service's `.env`; `{{env "X"}}` resolves the same way (`Project.Lookup`).
* **Generated override** (`GenerateOverride`): written to the user cache dir
  (`<cache>/sda/<project>/sda.compose.yaml`) before every compose call; it is the only place the
  shared network appears. Compose argv is built only by `Project.Args()`.
* **Status** comes from one `docker ps` grouped by the `com.docker.compose.project` label, not
  from `docker compose ls`; one-off containers are ignored.
* **Ports**: published-port variables are discovered from `config --no-interpolate`
  (`${VAR:-default}`), so a literal port works but cannot be remapped.
* **Manifest hashes** normalize line endings; the embedded bytes are written as-is.
* **First run** (`config.Initialize`) materializes the catalog only when neither the global
  `sda.yaml` nor the manifest exists; `config *` commands never trigger it (their
  `PersistentPreRunE` only resolves the path). Writing a custom `sda.yaml` first therefore skips
  materialization: for a smoke test, run `sda --config <dir>/sda.yaml ls -a` once, then edit
  `prefix` / `defaultNetwork`.

## Versioning and Releases

* **Version:** `GitTag` in `cmd/root.go`, injected at build time
  (`-X github.com/stefanjarina/sda/cmd.GitTag=…` in `Taskfile.yaml`). It is also recorded in the
  manifest. Do not hardcode a version number here.
* **Reading the latest tag:** `git describe --tags --abbrev=0` or `git tag --sort=v:refname` —
  not `git tag | tail` (lexicographic; `v0.0.9` sorts after `v0.0.10`)
* **Release Process:** create a tag (manually or `task increment`); GitHub Actions builds and
  publishes binaries for all platforms

## Dependencies

* `github.com/spf13/cobra` - CLI framework (`cobra/doc` for docs generation)
* `github.com/spf13/viper` - `--json` flag binding only
* `github.com/erikgeiser/promptkit` - interactive prompts
* `go.yaml.in/yaml/v3`, `github.com/go-viper/mapstructure/v2` - config decoding, compose member
  discovery, catalog convention tests
* `github.com/mattn/go-isatty`, `github.com/mattn/go-runewidth` - color detection, table widths

No Docker SDK: sda shells out to `docker` / `docker compose` (see `internal/compose/exec.go`).
