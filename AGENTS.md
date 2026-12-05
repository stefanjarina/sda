# Project Context: sda (Simple Docker Apps)

## Overview

`sda` is a Go-based CLI tool designed to simplify the process of spinning up development servers (databases, caches, etc.) using Docker and Docker Compose. It provides a unified interface for managing both standalone Docker containers and multi-container Compose stacks, allowing users to define services in a configuration file and manage them with simple, consistent commands.

The tool is intended for local development to avoid repetitive `docker run` commands, manual volume/port configuration, and the complexity of managing both Docker and Compose services separately.

## Key Features

* **Unified Interface:** Same commands work for both Docker and Compose services - users don't need to know the difference
* **Service Configuration:** YAML-based config file with predefined services
* **Compose Integration:** First-class support for Docker Compose files via the `docker compose` CLI
* **Bulk Operations:** Operate on multiple services at once (`--all`, `--running`, `--stopped`)
* **Customization:** Override config settings via CLI flags
* **Interactive Prompts:** Confirmation prompts for destructive operations
* **JSON Output:** All commands support `--json` flag for scripting

## Key Technologies

* **Language:** Go (1.27)
* **CLI Framework:** [Cobra](https://github.com/spf13/cobra)
* **Configuration:** [Viper](https://github.com/spf13/viper)
* **Container Runtime:** Docker CLI, invoked via `os/exec` (no Docker SDK dependency - sda is a thin wrapper and assumes `docker` is already installed)
* **Compose Runtime:** `docker compose` CLI plugin, invoked the same way
* **Task Runner:** [Task](https://taskfile.dev/)
* **Interactive Prompts:** [Promptkit](https://github.com/erikgeiser/promptkit)

## Architecture

### Entry Point

* `main.go` calls `cmd.Execute()`

### CLI Commands

Defined in `cmd/` directory:

* `root.go` - `newRootCmd()` builds the command tree; config is loaded in the root `PersistentPreRunE`; `Execute()` sets the exit code
* `errors.go` - Central error handling: `handleError()` (text/JSON error output + exit code), `errCancelled`, `errReported`, and the injectable `newDockerClient`/`confirm` seams
* `helpers.go` - Shared command helpers (`requireContainer`, bulk selection, list-mode flags)
* `create.go` - Create/start services (acts as `docker create` + `docker compose up`)
* `start.go` - Start services (acts as `docker start` + `docker compose start`)
* `stop.go` - Stop services (acts as `docker stop` + `docker compose stop`)
* `restart.go` - Restart services (acts as `docker restart` + `docker compose restart`)
* `remove.go` - Remove services (acts as `docker rm` + `docker compose down`)
* `list.go` - List services with filtering options
* `table.go` - `renderTable()`, ANSI- and wide-rune-aware column alignment for `list` output (replaces `text/tabwriter`)
* `logs.go` - View service logs
* `show.go` - Show service details (Docker only)
* `connect.go` - Connect to services (Docker only)
* `exec.go` - Run an ad-hoc command in a running service container (Docker only); `-t` only when stdin/stdout are terminals (`stdioIsTerminal` seam), exit code passed through via `exitCodeError`
* `url.go` - Print a service's rendered `connectionString` (bare string, for `$(sda url postgres)`)
* `update.go` - Pull the latest image and recreate a service, keeping volumes (acts as `docker pull` + recreate / `docker compose pull` + `up`)
* `config.go` - `sda config` (`path`, `edit`) plus shared helpers: `parseConfig()` decodes YAML with a private viper instance (and reports unknown keys), `ensureConfigFile()`. Its own `PersistentPreRunE` replaces the root one and only resolves the path (`resolveConfigFile()`), so these commands work on a broken `sda.yaml`
* `config_validate.go` - `sda config validate`: collects every error/warning (`validationReport`) instead of stopping at the first
* `config_diff.go` - `sda config diff`: per-service comparison with the embedded defaults (missing / changed / custom), field-level via `diffFields()`
* `config_reset.go` - `sda config reset`: `mergeDefaults()` edits the `go.yaml.in/yaml/v3` node tree so user comments, quoting and order survive; writes `sda.yaml.bak` first

### Configuration Layer

Located in `internal/config/`:

* **Core Structs:** `Config`, `Service`, `Docker`
* **Service Types:** Services can be either Docker containers OR Compose stacks
  * `Service.Compose` field determines type
  * `Service.IsComposeService()` method for detection
* **Config File:** `~/.config/sda/sda.yaml`
* **Default Config:** Embedded in `cmd/defaultConfig.yaml`

### Docker Integration

Located in `internal/docker/`:

* `api.go` - Resolves the `docker` binary on `PATH` (`exec.LookPath`); `New(cfg)` stores the binary path, `*config.Config` and an `ExecRunner` on `Api`; `NewWithRunner(cfg, runner)` injects a different `Runner` (tests)
* `runner.go` - `Runner` interface + `ExecRunner` (`os/exec`), the only place a process is started
* `dockertest/fake.go` - `FakeRunner`: records argv and answers from stubs (`On(tokens...).Returns/Fails/Times`), plus `PsLine()` for `docker ps` JSON
* `exec.go` - Builds every invocation and sends it through the `Runner`: `capture` (silent, returns stdout, error includes stderr), `run` (stdout/stderr attached, for pull/compose progress), `runInteractive` (+ stdin, for `docker exec -it`)
  * Daemon-unreachable stderr ("Cannot connect to the Docker daemon", "failed to connect to the docker API", ...) is mapped to `ErrDaemonNotRunning`, so every command reports "Docker is not running" instead of raw CLI output - no pre-flight check, zero extra cost
* `create.go` - Builds `docker create` argv from a `config.Service` (`buildCreateArgs`), pulls the image first if missing; `PullImage` (forced pull), `ImageID`/`ContainerImageID` (used by `update` to skip recreation when nothing changed)
* `compose.go` - Wraps the `docker compose` CLI
  * `ComposeUp()` - `docker compose up --detach --remove-orphans [--build] [--force-recreate]`
  * `ComposePull()` - `docker compose pull --ignore-buildable`
  * `ComposeStart()` - `docker compose start`
  * `ComposeStop()` - `docker compose stop`
  * `ComposeRestart()` - `docker compose restart`
  * `ComposeDown()` - `docker compose down --remove-orphans [--volumes]`
  * `ComposeLogs()` - `docker compose logs [--follow]`
* `compose_status.go` - Compose project status via `docker compose ls --all --format json`
  * `ListCompose()` - every configured compose service with its real state (`--compose` view)
  * Configured compose projects are merged into `ListCreated`/`ListRunning`/`ListStopped`, so
    `list -c/-r/-s` and bulk `start`/`stop`/`remove` include them (`ServiceInfo.Compose` routes
    bulk actions to `ComposeStart`/`ComposeStop`/`ComposeDown`)
  * Skips the `docker compose` call entirely when no compose services are configured
  * Path resolution (relative/absolute, file/directory)
  * Folder name validation (must match service name)
* `operations.go` - List, Start, Stop, Restart, Remove, Connect, Exec, GetInfo/Find, Logs operations, all shelling out to `docker ps`/`start`/`stop`/`restart`/`rm`/`volume rm`/`exec`/`logs`
* `network.go` - Network management via `docker network inspect`/`create`
* `ports.go` - `CheckPortConflicts()`: before `create` (unless `--no-start`), fails if a requested host port is held by a running container (named as an sda service when owned) or, when docker is local (no tcp/ssh `DOCKER_HOST`), by a host listener (bind probe). The container being recreated is ignored. `NewWithRunner` leaves the host probe off so tests don't depend on the machine
* `transformations.go` - Helper transformations (ports, versions, etc.)
* `shellwords.go` - `splitArgs()`, a small quote-aware tokenizer used to turn a `cliConnectCommand` string into `docker exec` argv
* `types.go` - Type definitions (`ServiceInfo`, `LogsOptions`)

### Utilities

Located in `internal/utils/`:

* `output.go` - Message, Error, and JSON output functions
* `prompts.go` - Confirmation prompts
* `commands.go` - `OpenURL` (opens a browser for web-connect services)
* `customFlags.go` - Custom flag types (`Enum`, validates `list --format`)

### Build Tools

Located in `bin/` (not included in the shipped binary):

* `gendocs/main.go` - Standalone documentation generator
  * Uses Cobra's doc generation
  * Supports `-output` flag
  * Generates markdown and man pages
* `increment_version/main.go` - Creates the next semver git tag (patch by default)

### Testing

Located in `test/` and `internal/*/`:

* Config, docker, utils, and `cmd` helper tests live next to the code (`*_test.go`)
* Fixtures in `test/fixtures/`
* Run `task test` for current coverage numbers (do not hardcode them here)

## Build and Run

### Prerequisites

* Go 1.27 (see `go.mod`)
* Docker CLI ≥ 23.0 (running) - sda shells out to `docker`, it does not vendor a Docker SDK
* Docker Compose v2 plugin (`docker compose`), for compose services
* `task` (optional, for convenience)

### Commands (using `task`)

The project uses a `Taskfile.yaml` for common tasks:

* **Build:** `task build` (outputs to `publish/sda.exe` or `publish/sda`)
* **Run:** `task run -- [command]` (runs the built binary)
* **Build and Run:** `task runb` (builds then runs)
* **Test:** `task test` (runs `go test -v ./...` with coverage)
* **Build All Platforms:** `task build-all` (cross-compiles for Windows/Linux/Darwin AMD64/ARM64)
* **Generate Docs:** `task docs` (runs `bin/gendocs/main.go`)
* **Clean:** `task clean`
* **Version Increment:** `task increment -- [--major | --minor] [--dry-run] [--yes]` (creates git tag; default bump is patch)

### Commands (standard Go)

* **Build:** `go build -o publish/sda main.go`
* **Run:** `go run main.go [command]`
* **Test:** `go test -v ./...`
* **Generate Docs:** `go run bin/gendocs/main.go [-output docs]`

## Configuration

### Config File Location

`$HOME/.config/sda/sda.yaml`

### Config Structure

```yaml
# Shipped defaults from cmd/defaultConfig.yaml
defaultNetwork: simple-docker-apps
defaultPassword: Start123++
prefix: sda

services:
  # Docker service example
  - name: postgres
    outputName: PostgreSQL
    defaultVersion: latest
    hasPassword: true
    docker:
      imageName: postgres
      portMappings:
        - host: 5432
          container: 5432
          # hostIp: 127.0.0.1  # optional: bind to one host interface (default: all)
      volumes:
        - source: '{{.NAME}}'
          target: /var/lib/postgresql
          isNamed: true
          # options: ro   # optional docker mount options (ro, rw, z, ...)
      envVars:
        - POSTGRES_PASSWORD={{.PASSWORD}}
    hasCliConnect: true
    cliConnectCommand: psql 'postgresql://postgres:{{.PASSWORD}}@localhost:5432'
    hasWebConnect: false
    # optional; printed by create, show and url (see "Connection Strings" below)
    connectionString: 'postgresql://postgres:{{.PASSWORD}}@{{.HOST}}:{{port 5432}}/postgres'

  # Compose service example
  - name: dagu
    outputName: Dagu
    compose: ./dagu/docker-compose.yml  # Relative to ~/.config/sda/
```

### Service Types

**Docker Service:**

* Has `docker` section with image, ports, volumes, env vars
* Managed as individual containers named `{prefix}-{serviceName}` (default `sda-postgres`)
* Full customization via CLI flags

**Compose Service:**

* Has `compose` field pointing to docker-compose file
* Managed as compose stack using service name as project name
* Path can be:
  * Relative to `~/.config/sda/` (e.g., `./myapp/docker-compose.yml`)
  * Absolute path (e.g., `/home/user/projects/app/docker-compose.yml`)
  * Directory (searches for `docker-compose.yaml` or `docker-compose.yml`)
  * File path (used directly)
* **Validation:** Folder containing compose file MUST match service name

### Config Initialization

* On first run, if config doesn't exist, creates default config from embedded `cmd/defaultConfig.yaml`
* Users can specify custom config with `--config` flag

## Command Reference

### Unified Commands (Work with Both Service Types)

**create** - Create and start service

```bash
sda create [service] [flags]   # no service: lists available services (same JSON as list -a)
  --build           # Build images before starting (compose only)
  --recreate        # Recreate if exists
  --volumes         # Remove volumes when recreating
  --no-start        # Create but don't start
  --pull            # Pull the image even if present locally (compose: docker compose pull); runs before --recreate removes anything
  --port [IP:]HOST:CONTAINER  # Override port mapping (docker only); IP binds one interface, IPv6 bracketed ([::1]:5432:5432); ports 1-65535
  --volume SRC:TGT[:OPTS]  # Override volume mapping (docker only); SRC may be C:\path, OPTS e.g. ro, rw, z
  --env KEY=VALUE   # Override environment variable (docker only)
  --network NAME    # Override network (docker only)
  --password PASS   # Override password (docker only)
  --version VER     # Override version (docker only)
```

**start** - Start existing service

```bash
sda start [service|--all|--running|--stopped]
```

**stop** - Stop running service

```bash
sda stop [service|--all|--running|--stopped]
```

**restart** - Restart service (`docker restart` / `docker compose restart`)

```bash
sda restart [service|--all|--running]   # --stopped is rejected (use start)
```

**remove** - Remove service

```bash
sda remove [service|--all|--running|--stopped]
  --volumes         # Also remove volumes
  -y, --yes         # Skip confirmation
```

**logs** - View service logs

```bash
sda logs [service]
  -f, --follow      # Follow log output
  --tail N          # Show last N lines
  --timestamps      # Show timestamps
```

**list** - List services

```bash
sda list [flags]
  -a, --available   # List all available services
  -c, --created     # List created services
  -r, --running     # List running services (default)
  -s, --stopped     # List stopped services
  --compose         # List only compose services
  --no-color        # Disable colored output
  -f, --format FORMAT  # Output format (table|json)
```

**update** - Pull the latest image and recreate the service, preserving volumes

```bash
sda update [service]
  -n, --network NAME  # Network to recreate on (docker only, default from config)
  -p, --password PASS # Password to recreate with (docker only, default from config)
```

Docker: keeps the container's current image tag, recreates only if the pulled image ID differs
from the container's, and leaves a stopped service stopped. `--port`/`--volume`/`--env` overrides
from `create` are not carried over. Compose: `docker compose pull` then `up` (or `create` if the
stack is stopped), which recreates only changed containers.

**config** - Inspect and maintain the config file (does not load/validate the config first, so it works on a broken file)

```bash
sda config path                # print the active config file path
sda config edit                # open it in $VISUAL / $EDITOR (notepad on Windows, vi elsewhere), then validate
sda config validate            # YAML, unknown keys, templates, compose paths, names, ports; exit 1 on errors
sda config diff                # compare with the embedded defaults: missing / changed / custom services
sda config reset               # add default services the config lacks (custom services untouched)
sda config reset <service>...  # restore these services to their default definition
sda config reset --all         # replace the whole file with the defaults
```

Host ports shared by several services are validation warnings, not errors (the defaults
themselves share 3306, 8080, ...). `reset` always writes `sda.yaml.bak` and asks first unless `-y`.

**url** - Print the service's connection string (DSN / URL)

```bash
sda url [service]
  -p, --password PASS  # Password to render with (default: customPassword, then defaultPassword)
```

Prints only the rendered `connectionString` (or `{"name", "connectionString"}` with `--json`).
Docker services must exist (running or stopped); ports come from the container's
`HostConfig.PortBindings`, so a `create --port` override is honoured.

### Docker-Only Commands

**show** - Show service information (includes `Connection String` / `connectionString` when configured)

```bash
sda show [service]
  -p, --password PASS  # Password for the connection string
```

**connect** - Connect to service

```bash
sda connect [service]
  --password PASS   # Override password
  --web             # Force web connection
```

**exec** - Run a command inside a running service container

```bash
sda exec <service> -- <command...>   # e.g. sda exec postgres -- psql -U postgres -c '\l'
```

`docker exec -i` (plus `-t` when stdin and stdout are terminals, so piping works). The
container must be running. sda exits with the command's exit code without adding output.

### Global Flags

* `--config string` - Custom config file path
* `--json` - Output as JSON
* `-y, --yes` - Skip confirmation prompts

## Development Conventions

### Project Structure

```text
sda/
├── cmd/                    # CLI commands
│   ├── root.go            # newRootCmd(), config init, Execute()
│   ├── root_test.go
│   ├── errors.go          # handleError, errCancelled/errReported, test seams
│   ├── commands_test.go   # End-to-end command tests (fake runner + temp config)
│   ├── helpers.go         # requireContainer, bulk helpers, list-mode flags
│   ├── helpers_test.go
│   ├── create.go          # Create command
│   ├── start.go           # Start command
│   ├── stop.go            # Stop command
│   ├── restart.go         # Restart command
│   ├── remove.go          # Remove command
│   ├── list.go            # List command
│   ├── table.go           # ANSI/width-aware table renderer
│   ├── logs.go            # Logs command
│   ├── show.go            # Show command
│   ├── connect.go         # Connect command
│   ├── exec.go            # Exec command (ad-hoc command in a container)
│   ├── url.go             # Url command (connection string)
│   ├── update.go          # Update command (pull + recreate)
│   └── config*.go         # config path/edit/validate/diff/reset
├── internal/
│   ├── config/            # Configuration management
│   │   └── config.go      # Config structs and methods
│   ├── docker/            # Docker/Compose operations (shells out to the `docker` CLI)
│   │   ├── api.go         # New(cfg) / NewWithRunner(cfg, runner)
│   │   ├── runner.go      # Runner interface + ExecRunner (the only os/exec call site)
│   │   ├── exec.go        # capture/run/runInteractive + daemon-down classification
│   │   ├── dockertest/    # FakeRunner for tests
│   │   ├── create.go      # docker create argv builder + image pull
│   │   ├── compose.go     # docker compose CLI wrapper
│   │   ├── operations.go  # CRUD + list/logs/connect operations
│   │   ├── network.go     # Network management
│   │   ├── ports.go       # Host port conflict detection
│   │   ├── transformations.go  # Helper functions
│   │   ├── shellwords.go  # cliConnectCommand -> argv tokenizer
│   │   └── types.go       # Type definitions
│   └── utils/             # Utility functions
│       ├── output.go      # Output formatting
│       ├── prompts.go     # User prompts
│       ├── commands.go    # OpenURL (browser launch)
│       └── customFlags.go # Custom flag types
├── bin/                   # Build-time tools (not shipped)
│   ├── gendocs/main.go    # Documentation generator
│   └── increment_version/main.go  # Semver git tag helper
├── test/                  # Shared test fixtures
│   ├── helpers.go
│   └── fixtures/
├── publish/               # Build output (gitignored)
├── docs/                  # Generated docs (gitignored)
├── main.go                # Entry point
├── Taskfile.yaml          # Task runner config
└── go.mod                 # Go module definition
```

### Code Patterns

**Service Type Detection:**

```go
service := config.CONFIG.GetServiceByName(name)
if service != nil && service.IsComposeService() {
    // Handle as compose service
    client.ComposeUp(*service, build, recreate)
} else {
    // Handle as Docker service
    client.Start(name)
}
```

**Error Handling:**

Commands use `RunE` and return errors; nothing in `cmd/` or `internal/` calls `os.Exit`
except `Execute()`. `handleError()` prints the error once (stderr in text mode, a
`{"error": ...}` document on stdout in JSON mode) and returns exit code 1. Usage errors
(bad args/flags, before `PersistentPreRunE` ran) also get a `Run 'sda X --help'` hint in text mode.

```go
if err != nil {
    return fmt.Errorf("Failed to start service '%s': %v", name, err)
}
```

Return `errReported` when the command already printed its own failure output (bulk JSON documents).

**Confirmation Prompts:**

Use `confirmOrCancel` (or `confirm` when "no" is not a cancellation). Declining returns
`errCancelled`: exit 0 silently in text mode. In JSON mode `utils.Confirm` refuses to prompt
and returns a `--json requires -y` error.

```go
if !yes {
    if err := confirmOrCancel("Are you sure? (Y/n): "); err != nil {
        return err
    }
}
```

**Flag Binding:**

```go
cmd.Flags().BoolP("follow", "f", false, "Follow log output")
follow, _ := cmd.Flags().GetBool("follow")
```

### Testing Conventions

* Use standard `testing` package
* Table-driven tests where appropriate
* Test files located alongside implementation (`*_test.go`)
* Fixtures in `test/fixtures/`
* Target: 70%+ coverage on core logic
* Run `task test` for current coverage; do not hardcode percentages here

### Formatting and Style

* Standard Go formatting (`gofmt`)
* No emojis in code (only in output where appropriate, e.g., status icons)
* Clear, descriptive error messages
* Consistent command descriptions

## Completed Features (Phases 1-5)

### Phase 1: Foundation & Polish

* ✅ Test infrastructure
* ✅ Code cleanup and consistency

### Phase 2: User-Facing Improvements

* ✅ Enhanced list output (colors, status icons, table formatting)
* ✅ `--recreate` flag for create command
* ✅ `logs` command with follow, tail, timestamps

### Phase 3: Bulk Operations & Customization

* ✅ Bulk actions (`--all`, `--running`, `--stopped`)
* ✅ CLI customization flags (`--port`, `--volume`, `--env`, `--network`)

### Phase 4: Documentation

* ✅ Standalone `bin/gendocs/main.go` tool
* ✅ Auto-generated man pages and CLI reference
* ✅ `task docs` command
* ✅ Not included in shipped binary

### Phase 5: Docker Compose Support

* ✅ Unified interface for Docker and Compose services
* ✅ Compose CLI integration (`docker compose`)
* ✅ Path resolution (relative/absolute, file/directory)
* ✅ Folder name validation
* ✅ `--compose` filter for list command
* ✅ `--build` flag for compose services
* ✅ Service name used as compose project name

## Current State

### Version

`GitTag` in `cmd/root.go` is injected at build time (`-X github.com/stefanjarina/sda/cmd.GitTag=…` in `Taskfile.yaml`). The source of truth is the latest git tag (`git describe --tags --abbrev=0` or `git tag --sort=v:refname`). Do not hardcode a version number here.

### Container Naming

* **Docker services:** `{prefix}-{serviceName}` (default prefix `sda` → `sda-postgres`). The hyphen is added by `containerName()`, not stored in the prefix.
* **Labels:** `docker create` stamps `sda.managed=true`, `sda.service=<name>` and `sda.prefix=<prefix>` (`managedLabels()` in `operations.go`). Listing still narrows `docker ps` by the `^{prefix}-` name filter (docker ANDs filters of different keys, so a label filter can't be OR-ed with the fallback), then `isOwned()` rejects labelled containers whose `sda.prefix` differs (e.g. prefix `sda` no longer claims `sda-dev-postgres`). Unlabelled containers created by older sda versions are still matched by name prefix.
* **Compose services:** Managed by compose using service name as project name

### Supported Services (Default Config)

See the README service table and `cmd/defaultConfig.yaml`. Do not maintain a third copy here.

### Service Lifecycle

**Docker Service:**

1. `create` → creates and starts container
2. `stop` → stops container (preserves state)
3. `start` → restarts stopped container
4. `remove` → removes container (optionally volumes)

**Compose Service:**

1. `create` → runs `docker compose up` (creates and starts)
2. `stop` → runs `docker compose stop` (preserves state)
3. `start` → runs `docker compose start` (restarts)
4. `remove` → runs `docker compose down` (removes stack)

Open work is tracked in the README `## TODO` section.

## Important Implementation Details

### Compose Path Resolution

**Relative Paths:**

```yaml
compose: ./myapp/docker-compose.yml
# Resolves to: ~/.config/sda/myapp/docker-compose.yml
```

**Absolute Paths:**

```yaml
compose: /home/user/projects/myapp/docker-compose.yml
# Used as-is
```

**Directory Paths:**

```yaml
compose: ./myapp
# Searches for: docker-compose.yaml or docker-compose.yml in ~/.config/sda/myapp/
```

**Validation:**

* Folder containing compose file MUST match service name
* Example: Service `myapp` requires folder `myapp/docker-compose.yml` ✓
* Example: Service `myapp` with `different/docker-compose.yml` ✗ (fails)

### Connection Strings

`Service.ConnectionString` is a Go template rendered by `internal/docker/connection.go`:

* `{{.PASSWORD}}` - resolved password (`--password`, then `customPassword`, then `defaultPassword`)
* `{{.HOST}}` - `localhost`, or the host of a `tcp://`/`ssh://` `DOCKER_HOST`
* `{{port N}}` - host port container port N is published on (prefer this for multi-port services)
* `{{.PORT}}` - host port of the service's first configured mapping
* `{{.NAME}}` - container name (`{prefix}-{service}`), for other containers on the network

`create` renders it from the ports it is about to publish; `show`/`url` read them back with
`docker inspect` (`ServiceConnectionString`). Compose services have no known ports, so only
`PASSWORD`/`HOST`/`NAME` work there. A render failure in `create`/`show` is a stderr warning,
not an error. `config validate` renders every template against the configured mappings, so
`{{port N}}` must name a published container port. The password is inserted unescaped.

### Compose vs Docker Detection

The application automatically detects service type and routes to appropriate handler:

```go
// In internal/config/config.go
func (s *Service) IsComposeService() bool {
    return s.Compose != ""
}

// In cmd/*.go
service := config.CONFIG.GetServiceByName(name)
if service != nil && service.IsComposeService() {
    // Use compose operations
} else {
    // Use docker operations
}
```

### Flag Behavior

**Flags that work with both:**

* `--recreate` (create command)
* `--volumes` (remove command)
* `--yes` (all commands)

**Compose-only flags:**

* `--build` (create command) - Shows warning if used with Docker service

**Flags that work with both (create):**

* `--pull` - `docker pull <image>:<version>` for Docker, `docker compose pull --ignore-buildable` for Compose

**Docker-only flags:**

* `--port`, `--volume`, `--env`, `--network`, `--password`, `--version` (create command)
* Ignored for compose services

### Output Format

**Commands support two output modes:**

1. **Table** (default) - Human-readable with colors and icons
2. **JSON** (via `--json`) - Machine-readable for scripting

**Status Icons:**

* ● (green) - Running
* ✗ (red) - Stopped
* ○ (yellow) - Created (or, with `--compose`, not created yet)

Compose services use the same icons; their CONTAINER column shows `(compose)` and
their `Compose` field is `true` in JSON output.

## Development Workflow

### Adding a New Command

1. Create `cmd/{command}.go` with a `new{Command}Cmd() *cobra.Command` constructor (Use, Short, Long, Args, `RunE`) that also registers its flags
2. Add it to the `AddCommand` list in `newRootCmd()` (no `init()` registration, so every test can build a fresh tree)
3. Get the client with `newDockerClient()` and prompts via `confirm`/`confirmOrCancel`, never `docker.New`/`utils.Confirm` directly
4. Implement service type detection
5. Call appropriate Docker or Compose method; return errors instead of exiting
6. Add a test in `cmd/commands_test.go` using `newHarness(t)`: it writes a temp config, swaps in a `dockertest.FakeRunner`, scripts prompt answers (`.answer(...)`) and returns exit code + stdout/stderr
7. Regenerate docs: `task docs`

### Adding a New Docker Operation

1. Add method to `internal/docker/operations.go` or `internal/docker/compose.go`
2. Use receiver `*Api` for methods; read config from `d.cfg`, not `config.CONFIG`
3. Construct clients with `docker.New(cfg)` which returns `(*Api, error)`
4. Handle errors appropriately
5. Return meaningful error messages
6. Add tests in `internal/docker/*_test.go` — construct `&Api{cfg: &config.Config{...}}` rather than assigning the package global. For anything that invokes docker, use `docker.NewWithRunner(cfg, &dockertest.FakeRunner{})` (see `runner_test.go`, package `docker_test`) and assert on the recorded argv

### Adding a New Config Field

1. Update struct in `internal/config/config.go`
2. Add `mapstructure` tag
3. Update `cmd/defaultConfig.yaml` with default value
4. Add tests in `internal/config/config_test.go`
5. Update AGENTS.md (this file)

## Versioning and Releases

* **Version Location:** `cmd/root.go` - `GitTag` variable set via build flags
* **Version Management:** Manual semver git tags
* **Build Script:** `bin/increment_version/main.go` for automated tag creation
* **Task Command:** `task increment -- [--major | --minor] [--dry-run] [--yes]` (default bump is patch)
* **Reading the latest tag:** `git describe --tags --abbrev=0` or `git tag --sort=v:refname` — not `git tag | tail` (lexicographic; `v0.0.9` sorts after `v0.0.10`)
* **Release Process:**
  1. Create git tag manually or via `task increment`
  2. GitHub Actions automatically builds and publishes release
  3. Binaries for all platforms uploaded to GitHub Releases

## Dependencies

### Runtime Dependencies

* `github.com/spf13/cobra` - CLI framework
* `github.com/spf13/viper` - Configuration management
* `github.com/erikgeiser/promptkit` - Interactive prompts
* `go.yaml.in/yaml/v3` - YAML node tree for `config reset` (already pulled in by viper)
* `github.com/go-viper/mapstructure/v2` - strict decoding for unknown-key detection in `config validate` (already pulled in by viper)

No Docker SDK dependency: `internal/docker` shells out to the `docker` binary via `os/exec`
instead (see `internal/docker/exec.go`). This was a deliberate simplification - sda is a thin
CLI wrapper, and pulling in `github.com/docker/docker` + `github.com/docker/compose/v5` dragged
in ~150 indirect packages (buildx, buildkit, containerd, OpenTelemetry, gRPC, ...) to make a
dozen API calls.

### Dev Dependencies

* `github.com/spf13/cobra/doc` - Documentation generation
* Standard testing packages

### Notes

* No testing framework dependencies (uses standard `testing` package)
* Compose operations require the `docker compose` CLI plugin to be installed
* All dependencies managed via `go.mod`

## File References

### Key Files to Know

* `cmd/root.go` - `GetRootCommand()` exports root for docs generation
* `internal/config/config.go` - `IsComposeService()` service type detection
* `internal/docker/compose.go` - `resolveComposePath()` path resolution logic, `composeArgs()` shared `docker compose -f ... -p ...` argv, `ComposeUp()` etc.
* `internal/docker/create.go` - `buildCreateArgs()` translates a `config.Service` into `docker create` argv
* `internal/docker/exec.go` - `capture`/`run`/`runInteractive`, which send every `docker` invocation through `Api.runner`
* `internal/docker/runner.go` - `Runner`/`ExecRunner`, the only `os/exec` call site for the `docker` binary
* `cmd/errors.go` - `handleError()`, `errCancelled`, `newDockerClient`/`confirm` test seams
* `cmd/helpers.go` - `requireContainer()`, bulk selection, list-mode helpers
* `cmd/create.go` - Compose create path (`ComposeUp` after `requireRecreateForVolumes`)
* `cmd/start.go` - Compose start path (`lookupConfiguredService` + `ComposeStart`)

### Important Patterns

**Container Prefix:**

```go
// In internal/docker/operations.go — Api method, prefix comes from d.cfg
func (d *Api) containerName(name string) string {
    return fmt.Sprintf("%s-%s", d.cfg.Prefix, name)
}
```

**Service Lookup:**

```go
service, err := lookupConfiguredService(name)
if err != nil {
    return err
}
```

**Compose Project Name:**

```go
// Service name is used as the compose project name (docker compose -p <name>)
args, err := d.composeArgs(service)
// -> ["compose", "-f", composePath, "-p", service.Name]
```

## Notes for Future Development

* Compose integration shells out to the `docker compose` CLI plugin - it inherits Docker's own
  progress rendering and log formatting for free, and needs no SDK dependency
* All commands route through unified interface - no separate compose commands
* Service type is transparent to users - detected automatically
* Path resolution is deterministic - relative to config directory
* Folder naming is enforced - prevents confusion and errors
* Documentation is auto-generated - keep command descriptions up to date
* Tests must pass before commits - CI enforces this
* Manual versioning is preferred - gives control over release timing
