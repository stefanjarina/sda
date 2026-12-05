# 03 — Commands

Conventions for every command, unchanged from v1 unless stated:

- `RunE` + returned errors; `handleError()` prints once; exit code 1 on error, 0 on cancel.
- **Output streams (D26).** stdout carries the result of the command the user ran, including its
  informational lines (`Installed ...`, `Port 5432 is in use, publishing on 5433 instead`,
  summary lines). stderr carries only errors and **warnings about something wrong or degraded
  in this invocation** (an unknown config key, a template that failed to render, Docker not
  running for `ls -a`, `url` showing configured instead of actual ports). sda never prints
  unsolicited notices on either stream: no first-run message, no "new version" / "catalog
  updated" banners, no tips. A command that succeeds on a healthy config writes nothing to
  stderr.
- Global flags: `--config <file>`, `--json`, `-y/--yes`.
- `--json` prints exactly one JSON document on stdout. Prompts are refused in JSON mode without
  `-y`.
- `<service>` is an **installed** service (a folder on disk). A catalog service that is not
  installed is accepted only by `up`, `show`, `config edit` and `config reset` (which may install
  it) and by `config path` and `config diff` (which only report on it); everything else
  fails with `Service 'x' is not installed (sda ls --catalog; install with sda up x)` (see
  [01 › Lifecycle](01-configuration.md#lifecycle)).
  Unknown names fail with `Unknown service 'x'` plus up to three close matches.
- `[member]` is a compose service inside the stack. Default: the primary member. Unknown members
  fail with the list of members.
- Bulk flags (`--all`, `--running`, `--stopped`) follow the [status model](02-compose-engine.md#status-model).
  In bulk mode each service is processed in turn; one failure does not stop the rest; the exit
  code is 1 if any failed. JSON output is an array of `{name, ok, error?}`.
- Every lifecycle command regenerates the [generated override](02-compose-engine.md#generated-override)
  and passes the [resolved variables](02-compose-engine.md#variables).
- **Always detached (D23).** No sda command runs a stack in the foreground. Every `docker compose
  up` gets `--detach`, and no command has an `--attach` / foreground option for stacks. Output is
  followed with `sda logs -f`. (The only foreground mode in sda is `forward --attach`, which runs a
  helper container, not a stack.)
- **Short command names (D21).** `ls` and `rm` are the command names; there is no `list` or
  `remove` and no alias mechanism. The same names are used for `forward ls` / `forward rm`.
  `ls` and `rm` are therefore reserved service names (see
  [01](01-configuration.md#service-names)).

Summary of v1 → v2 changes:

| Command | Change |
| :------ | :----- |
| `create` | **Removed**, replaced by `up` (D22). |
| `up` | New: create if needed, then start; takes all former `create` flags incl. `--no-start`. `--build` and `--volume` removed; `--port` sets port variables; `--random-port`, `--no-wait` added; overrides persist in `override.env`. |
| `list` | **Renamed to `ls`**; `--compose` removed; new columns; `partial` state. |
| `remove` | **Renamed to `rm`**. |
| `start`, `stop`, `restart`, `rm` | Same flags; always compose; `stop`/`rm` also remove forwards. |
| `update` | `--network`/`--password` removed (use `up --recreate`); always `compose pull` + `up`/`create`. |
| `logs` | Optional `[member]`. |
| `show`, `connect`, `exec`, `url` | Work for every service; optional `[member]` / `[endpoint]`. |
| `config edit` | Optional `<service>`, `--meta`, `--env`. |
| `config validate` | Optional `<service>`; runs `docker compose config`. |
| `config diff`, `config reset` | Folder- and file-based, manifest-aware. |
| `forward`, `eject`, `open` | New. |

---

## up

```text
sda up [service] [flags]
```

The everyday command, modelled on `docker compose up` (D22). It brings a service to "running"
from any state, so it is safe to run repeatedly. Without a service: prints the installed services
(same output as `ls -a`, including its summary line), as v1 `create` did.

| Flag | Meaning |
| :--- | :------ |
| `--no-start` | Create (or update) the containers without starting them: `docker compose create`. Skips the port check. Error if the stack is running. |
| `--recreate` | Recreate every container even if nothing changed (`--force-recreate`). No effect on a stack that does not exist yet. |
| `--volumes` | With `--recreate`: run `down --volumes` first, so data is lost. Prompts unless `-y`. Error without `--recreate`. |
| `--no-wait` | Do not pass `--wait`. |
| `--pull` | `docker compose pull` first (runs before `--recreate` removes anything). |
| `--port [IP:]HOST:CONTAINER[@member]` | Repeatable. See [02 › --port](02-compose-engine.md#--port). |
| `--random-port` | Use the `random` port strategy for this run. |
| `-e, --env KEY=VALUE` | Repeatable. Sets a **compose variable** in `override.env`. It reaches a container only if the compose file references `${KEY}`. Help text must say so (v1 set container env directly). |
| `-n, --network NAME` | Persists `SDA_NETWORK`. |
| `-p, --password PASS` | Persists `SDA_PASSWORD`. |
| `--version VER` | Persists `SDA_VERSION`. Warning if the raw model does not reference `SDA_VERSION`. |

What happens depends on the current state:

| Current state | `up` | `up --no-start` |
| :------------ | :--- | :-------------- |
| not created | creates and starts | creates |
| stopped / created | starts, applying config changes | applies config changes, stays stopped |
| partial / running | starts the stopped members and recreates only members whose image or config changed (e.g. after editing `compose.yaml` or `override.env`); otherwise nothing | error: `Service 'postgres' is running; stop it first or drop --no-start` |

Steps:

1. Resolve the service; install it if it is a `new` or `removed` catalog service (prints
   `Installed 'qdrant' from the catalog`).
2. Validate flags (format of `--port`/`--env`, `--volumes` needs `--recreate`).
3. Query status (decides the messages and the `--no-start` check).
4. Write flag values to `override.env` (only the keys given; others untouched).
5. Ensure the shared network.
6. `--pull` → `docker compose pull`.
7. `--recreate --volumes` on an existing stack → confirm
   (`Recreate service 'postgres' and delete its volumes (sda-postgres_data)? (Y/n): `), then
   `docker compose down --volumes --remove-orphans`.
8. Unless `--no-start`: resolve the model, run the port check / strategy (may update
   `override.env` and re-resolve). The check ignores this stack's own containers, so a running
   stack never clashes with itself.
9. `docker compose up --detach --remove-orphans [--wait] [--force-recreate]`, or
   `docker compose create --remove-orphans [--force-recreate]` with `--no-start`.
10. Print the result and every endpoint, rendered from the resolved model (skipped with
    `--no-start`).

Text output, by outcome:

```text
Service 'postgres' created and started
Service 'postgres' started
Service 'postgres' started (recreated: postgres)      # was stopped/partial and changed
Service 'postgres' updated (recreated: postgres)
Service 'postgres' is up to date
Service 'postgres' created (not started)
Service 'postgres' updated, not started (recreated: postgres)   # --no-start on an existing stack
Service 'postgres' is up to date (not started)
```

followed by the endpoints:

```text
  db: postgresql://postgres:Start123++@localhost:5432/postgres
```

"Recreated" members are found by comparing container IDs from the status query before and
after. JSON:
`{"name", "installed": bool, "created": bool, "started": bool, "recreated": [member], "ports": [{member, host, container, remapped}], "endpoints": [{name, url}], "warnings"?: [string]}`
(`installed`: this run installed it from the catalog; `warnings`: e.g. the unused `--version`,
also printed on stderr in text mode).

- Single service only; bulk flags are not supported (use `start --all`).
- Persisted flags mean a later `up --recreate` without flags reuses the earlier choices. To drop
  them: `sda config edit <service> --env`, or `config reset <service> --include-local`.
- `start` remains the "start exactly what exists, change nothing" command:

| Command | Not created | Exists |
| :------ | :---------- | :----- |
| `up` | creates + starts | starts / applies changes |
| `start` | error | starts, applies nothing |

## start / stop / restart / rm

```text
sda start   [service] | --all | --running | --stopped
sda stop    [service] | --all | --running | --stopped
sda restart [service] | --all | --running            # --stopped rejected: use start
sda rm      [service] | --all | --running | --stopped  [--volumes] [-y]
```

| Command | Compose call | Notes |
| :------ | :----------- | :---- |
| `start` | `start` | Ensures the shared network first. Error if the stack does not exist ("use sda up"). |
| `stop` | `stop` | Then removes the stack's forwards. |
| `restart` | `restart` | Ensures the shared network first. |
| `rm` | `down --remove-orphans [--volumes]` | Confirms unless `-y`, naming volumes when `--volumes`. Then removes the stack's forwards. Keeps the service folder and `override.env`. |

A single named service that is already in the target state is a no-op success with a message
(`Service 'postgres' is already running`), as in v1. Success messages: `Service 'postgres'
started` / `stopped` / `restarted` / `removed`. `start`, `stop` and `restart` of a stack that
does not exist fail with `Service 'postgres' is not created (sda up postgres)`; `rm` of one is a
no-op success: `Service 'postgres' is not created; nothing to remove`.

`rm` prompts `Remove service 'postgres'? (Y/n): `, or with `--volumes`
`Remove service 'postgres' and its volumes (sda-postgres_data)? (Y/n): `. Bulk mode (all four
commands and `update`) confirms once, as v1 did: `Stop all running services (postgres, redis)?
(Y/n): `, then prints one `Service 'x' stopped` line per service; with nothing selected it prints
`No services to stop`.

## update

```text
sda update [service] | --all | --running
```

1. `docker compose pull` (all members; Compose skips members with `build:`, which the catalog
   does not use).
2. Running/partial → `docker compose up --detach --remove-orphans --wait` (Compose recreates only
   members whose image or config changed). Stopped/created → `docker compose create` so the stack
   stays stopped. Not created → error.
3. Report which members were recreated, by comparing container IDs from the status query before
   and after: `Service 'postgres' updated (recreated: postgres)` or `Service 'postgres' is up to
   date`. JSON: `{"name", "recreated": [member]}`.

The v1 image-ID diffing in `internal/docker/create.go` is removed; Compose does this natively.

## logs

```text
sda logs <service> [member] [-f] [--tail N] [--timestamps]
```

`docker compose logs [--follow] [--tail N] [--timestamps] [member]`. Without a member, all
members (Compose's prefixed output). `--tail` default 100 (v1). `--json` behaves as in v1 (logs
are a raw stream, not a JSON document).

## ls

```text
sda ls [-a | -c | -r | -s] [--no-color] [-f table|json]
```

| Flag | Shows |
| :--- | :---- |
| `-r, --running` (default) | `running` and `partial` stacks |
| `-c, --created` | every created stack |
| `-s, --stopped` | `stopped` and `created` stacks |
| `-a, --available` | every **installed** service (folder on disk), with state (`not created` when it has no containers) |
| `--catalog` | every service **shipped in the binary**, with its install status (see below). Mutually exclusive with the flags above. |

Table columns: icon, `NAME`, `STATE`, `CONTAINERS` (`2/3` running/total), `PORTS` (published host
ports of entry members, `5432→5432` form, max 4 then `+N`), `IMAGE` (primary member's
`image:tag`). `-a` adds `DESCRIPTION` and sorts by category, then name. `-a` never shows
catalog-only services: a service the user deleted stays out of sight there. In text mode the
last line of `-a` output is a summary on stdout when there is something to report:
`2 new services in the catalog (sda ls --catalog), 2 can be upgraded (sda config reset), 1 has conflicts (sda config diff)`.
It counts `new`, `outdated` (what `config reset` upgrades) and `conflict` services separately,
never `removed` ones; each part is left out when its count is zero, the line when all are and in JSON (see [01 › Lifecycle](01-configuration.md#lifecycle)).

JSON item:

```json
{
  "name": "supabase", "displayName": "Supabase", "state": "partial", "statusIcon": "◐",
  "containers": {"running": 2, "total": 3},
  "ports": [{"member": "api-gw", "host": 8000, "container": 8000, "hostIp": ""}],
  "image": "envoyproxy/envoy:v1.39.6", "category": "platform", "installed": true
}
```

`--compose` is removed. `ls -a` must work when Docker is not running: it then shows state
`unknown` and prints a stderr warning (all other modes still fail with "Docker is not running").

### ls --catalog

Discoverability of everything the binary ships (D25), including services the user deleted and
services added by a newer sda. Reads only the embedded catalog, the manifest and the disk, so it
needs neither Docker nor a valid compose file.

Columns: `NAME`, `CATEGORY`, `DESCRIPTION`, `STATUS`, sorted by category, then name.

| `STATUS` | [State](01-configuration.md#per-service-state) | Display |
| :------- | :--------------------------------------------- | :------ |
| `installed` | `current`, `outdated`, `modified`, `conflict` | normal |
| `new` | `new` | highlighted (green), so services added by an upgrade stand out |
| `removed` | `removed` | dimmed |

- `--catalog --new` shows only `new` services; `--catalog --not-installed` shows `new` and
  `removed` (the services that could be added).
- Custom and retired services are not in the binary and never appear here; `ls -a` shows them.
- Footer (text mode): `Install with: sda up <name>  (or sda config reset <name> to install without starting)`.
- JSON item: `{"name", "displayName", "category", "description", "status"}`.

### Orphaned projects

A `<prefix>-<name>` project whose folder no longer exists (the user deleted a catalog or custom
service while it still had containers) still exists in Docker. `ls -c/-r/-s` show it with state from Docker and `(folder removed)` after
the name, so it is not forgotten; `sda rm <name>` removes it with `docker compose -p <prefix>-<name>
down` (Compose needs no files for `down`), with `--volumes` as usual. No other command accepts it.

## show

```text
sda show <service> [-p PASSWORD]
```

For a catalog service that is not installed, `show` prints the display name, description,
category, members and endpoint names from the embedded catalog plus `Not installed (sda up
<name>)`, and nothing else; no Docker call. JSON adds `"installed": false`.

For an installed service, text output: display name, description, project name, state, folder path, local files present
(`override.env` keys with `SDA_PASSWORD` masked as `****`, `compose.override.yaml` yes/no), a
member table (member, container, state, health, image, ports, entry/internal), and all endpoints
rendered. `-p` renders templates with another password (v1). JSON returns the same data with
the password unmasked only in endpoints:
`{"name", "displayName", "description", "category", "installed", "project", "state", "folder",
"overrideEnv"?: {KEY: value}, "composeOverride": bool, "members": [{member, container, state,
health, image, ports, role}], "endpoints": [{name, url}], "warnings"?: [string]}`, where `role`
is `entry`, `internal` or `entry, primary` / `internal, primary`.

## connect

```text
sda connect <service> [member] [-w|--web] [-p PASSWORD]
```

1. Pick the `connect[]` item for `member` (default: the first item, with `--web` the first item
   that has `web`; with a `member` argument, the item for that member). None → error
   `No connect command for supabase/auth (try: sda exec supabase auth -- sh)`.
2. `--web`, or item has only `web` → render and open with `utils.OpenURL`.
3. Otherwise render `cli`, tokenize with `splitArgs()`, run
   `docker compose ... exec <member> <argv...>` interactively (stdin/stdout/stderr attached).
   The member must be running.

## open

```text
sda open <service> [endpoint] [-p PASSWORD]
```

Opens a service in the browser (Harbor-style shortcut, D24), with `utils.OpenURL`.

- Without `endpoint`: exactly `sda connect <service> --web`, so the first `connect[]` item that
  has `web`. None → falls back to the first endpoint whose rendered URL is `http://` or
  `https://`. Neither → error `Service 'redis' has nothing to open`.
- With `endpoint`: renders that endpoint's `url` and opens it. It must be `http://` or
  `https://`, else error `Endpoint 'db' of supabase is not a web URL (postgresql://...); use sda url supabase db`.
  Unknown endpoint → error listing the web endpoints.
- Ports come from the running stack, as for `url`. The stack must be running (a URL to a
  stopped service opens an error page); error `Service 'supabase' is not running (sda up supabase)`.
- Text mode prints `Opening http://localhost:3000`. `--json` prints `{"name", "endpoint", "url"}`
  and still opens the browser.
- `connect --web` stays; `open` is the short form.

## exec

```text
sda exec <service> [member] -- <command...>
```

`docker compose ... exec [-T] <member> <command...>`. `-T` when stdin or stdout is not a
terminal (`stdioIsTerminal` seam, v1). The `--` is required; arguments before it are service and
optional member (`cmd.ArgsLenAtDash()`). Exit code of the command is passed through
(`exitCodeError`), no extra output.

## url

```text
sda url <service> [endpoint] [-p PASSWORD]
```

Prints the rendered `url` of the endpoint (default: the first) and nothing else, so
`$(sda url postgres)` works. `--json`: `{"name", "endpoint", "url"}`. Without endpoints: error
`Service 'redis' defines no endpoints`. Unknown endpoint: error listing the endpoint names.
Ports come from the running stack; see [02 › Templates](02-compose-engine.md#templates) for the
not-created fallback.

## forward

Temporary access from the host to a member's port, without touching compose files (D7).

```text
sda forward <service> <member> <port>[:<hostPort>] [-a|--attach]
sda forward ls
sda forward rm <service> [member] [port] | --all
```

`sda forward <service> <member> <port>`:

1. The stack must be running and `member` must be running.
2. Network: the first network of the member's container (`docker inspect`) that is not the shared
   network; normally `<project>_default`. (Using the member's own network instead of assuming
   `_default` makes forwards work for stacks with custom networks.)
3. Host port: `<hostPort>` if given, else `<port>`; on a clash, the global `portConflict`
   strategy applies (`fail` → error suggesting `<port>:<other>`); nothing is persisted.
4. Run:

   ```text
   docker run -d --rm
     --name <prefix>-forward-<service>-<member>-<port>
     --label sda.forward=true
     --label sda.forward.service=<service>
     --label sda.forward.member=<member>
     --label sda.forward.port=<port>
     --network <network>
     -p 127.0.0.1:<hostPort>:<port>
     <SOCAT_IMAGE>
     tcp-listen:<port>,fork,reuseaddr tcp-connect:<member>:<port>
   ```

   `<SOCAT_IMAGE>` is a constant in the binary, `alpine/socat:<tag>@sha256:<digest>`, bumped
   with sda releases (`compose.SocatImage`; `alpine/socat:1.8.1.3` as of 2026-12).
5. Detached (default): print `Forwarding 127.0.0.1:5433 -> supabase/db:5432 (sda forward rm supabase db)`
   and exit. `-a`: run without `-d`, attached; Ctrl+C stops and (`--rm`) removes it.
6. A forward with the same name already running → error naming it.

Note printed once in help: tools running in Docker reach a forward through
`host.docker.internal:<hostPort>`.

`sda forward ls`: one `docker ps --filter label=sda.forward=true --format json`, keeping only
containers named `<prefix>-forward-*` (forwards of another prefix are not ours). Columns:
`SERVICE`, `MEMBER`, `FORWARD` (`127.0.0.1:5433 -> db:5432`), `AGE`. JSON: an array of
`{"service", "member", "port", "hostPort", "container", "age"}`, the `FORWARD` column split into
its parts (`forward rm --json` and `forward --json` use the same object).

`sda forward rm`: removes matching forwards (`docker rm -f`). Filters narrow by service, member,
port; `--all` removes every forward. No match → `No matching forwards.`, exit 0. `stop` and `rm` of a stack
call this for the stack.

`ls` and `rm` as service names are reserved (see [01](01-configuration.md#service-names)).

## eject

```text
sda eject <service> [-o FILE]
```

Prints `docker compose ... config` (YAML, interpolated, all files merged including the generated
override, with `name: <prefix>-<service>`) to stdout or `FILE`. The output runs without sda
(`docker compose -f FILE up -d`) as long as the shared network exists. The YAML starts with a
comment instead of a stderr warning:
`# Generated by sda eject <service>. Contains the resolved password and absolute paths.`
`--json` wraps it: `{"name", "compose": "<yaml>"}`.

## config

`config` subcommands replace the root `PersistentPreRunE` with one that only resolves the config
directory, so they work on a broken config (v1 rule).

### config path

```text
sda config path [service]
```

Prints the global `sda.yaml` path, or the service folder path. A catalog service that is not
installed is accepted: the path is where it would be installed (nothing is written). `--json`:
`{"path", "exists"}`.

### config edit

```text
sda config edit [service] [--meta | --env]
```

| Invocation | Opens |
| :--------- | :---- |
| `config edit` | global `sda.yaml` |
| `config edit <service>` | `services/<service>/compose.yaml` |
| `config edit <service> --meta` | `services/<service>/sda.yaml` (created with a commented skeleton if absent) |
| `config edit <service> --env` | `services/<service>/override.env` (created with the header if absent) |

Editor: `$VISUAL`, `$EDITOR`, else `notepad` on Windows, `vi` elsewhere (v1). Missing catalog
service → materialized first. After the editor exits, runs `config validate` for the edited
scope and prints the report (exit code 1 on errors, file kept as is).

### config validate

```text
sda config validate [service]
```

Collects every problem (no early exit), as v1 `validationReport`. Services are checked in
parallel, at most `runtime.NumCPU()` at a time (each runs `docker compose config`).

Errors:

- Global `sda.yaml`: YAML syntax, unknown keys, invalid values.
- Service folder name invalid or reserved.
- `docker compose ... config --quiet` fails (Compose's message included).
- Service `sda.yaml`: YAML syntax, unknown keys, references to non-existent members, missing
  `primary` in a multi-member stack, duplicate endpoint names, template parse errors, template
  render errors against the resolved model (e.g. `{{port 5433}}` not published, `{{port}}` on an
  internal member, `{{env "X"}}` unset).
- A shipped compose file declares a network named like the shared network (it must be added by
  sda only, D9).

Warnings:

- An internal member publishes host ports.
- A member uses `build:` (sda never builds).
- Two services publish the same default host port (the catalog itself does this; info level).
- Entry member names collide across services on the shared network.
- Orphaned `<prefix>-*` projects, i.e. without a folder (only when Docker is reachable; validation otherwise works
  offline except for the `docker compose config` step, which needs the CLI but not the daemon).
- Subdirectories of `services/` that are not services.

Output: grouped by service, `error:` / `warning:` lines, final count. JSON:
`{"ok": bool, "errors": [{service, message}], "warnings": [...]}`. Exit 1 if any error.

### config diff

```text
sda config diff [service...]
```

Lists every service whose [state](01-configuration.md#per-service-state) is not `current`, with
file-level detail:

```text
outdated   redis         compose.yaml (changed in catalog)
modified   postgres      compose.yaml (changed)
conflict   supabase      compose.yaml (changed by you and in catalog), volumes/db/init.sql (new in catalog)
new        qdrant
removed    cassandra
custom     myapp
retired    oldthing
```

`--all` also lists `current` services. JSON: array of `{name, state, files: [{path, change}]}`
with `change` one of `changed`, `deleted`, `extra`, `added-in-catalog`, `removed-in-catalog`,
`changed-in-catalog` (the `outdated` case: only the catalog changed it) and `changed-by-both`
(the `conflict` case). The text form annotates every file the same way, so the `outdated` line
above reads `compose.yaml (changed in catalog)`. Local files never appear.

### config reset

```text
sda config reset                      # upgrade outdated services
sda config reset <service>...         # restore these services from the catalog
sda config reset --all                # restore every installed catalog service and the global sda.yaml
  [--include-local] [-y]
```

| Mode | Touches | Leaves alone |
| :--- | :------ | :----------- |
| no arguments | `outdated` services (safe: untouched by the user) | `modified`, `conflict` (listed with a hint to run `reset <service>`), `new`, `removed`, `custom`, `retired` |
| `<service>...` | those services' shipped files: rewritten from the catalog, shipped files the catalog no longer has are deleted. `new` / `removed` ones are installed. | extra files, local files, other services |
| `--all` | every **installed** catalog service as above, plus the global `sda.yaml` | `new` and `removed` services (listed with the hint `sda ls --catalog`), `custom` and `retired` services, local files |

- Before writing, the affected folders (and `sda.yaml` with `--all`) are copied to
  `backups/<YYYYMMDD-HHMMSS>/`, mirroring the config layout. The backup path is printed.
- Confirmation prompt listing what will change, unless `-y` (JSON requires `-y`).
- `--include-local` also deletes `override.env` and `compose.override.yaml` of the affected
  services (after the backup).
- The manifest is updated for every service written.
- A running stack is not touched; the output reminds the user to `sda update <service>` /
  `up` to apply the new files.

## Removed commands and flags

| Removed | Replacement |
| :------ | :---------- |
| `create` | `up` |
| `list` | `ls` |
| `remove` | `rm` |
| `create --build` | none (no building) |
| `create --volume` | `compose.override.yaml` |
| `update --network`, `update --password` | `up --recreate --network/--password` |
| `list --compose` | none (everything is compose) |
| v1 `compose:` service field | service folders |
