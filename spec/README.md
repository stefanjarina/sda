# sda v2 — Compose-Only Rewrite: Specification

Status: **Accepted** (2026-12-05). Background, motivation and landscape research: [00-background.md](00-background.md).

## Documents

| File | Contents |
| :--- | :------- |
| [00-background.md](00-background.md) | Motivation, tool niche, landscape research (2026-12), why the catalog is never fetched from the web, accepted assumptions |
| [README.md](README.md) | Goals, non-goals, glossary, decision log, open questions (this file) |
| [01-configuration.md](01-configuration.md) | Config directory layout, global `sda.yaml`, service folders, service `sda.yaml` metadata, local files, catalog materialization and upgrades |
| [02-compose-engine.md](02-compose-engine.md) | How sda drives `docker compose`: project naming, file set, generated override, variables, shared network, ports, templates, status model, errors |
| [03-commands.md](03-commands.md) | Every CLI command: arguments, flags, behaviour, output |
| [04-catalog.md](04-catalog.md) | Catalog conventions and the conversion of the 40 v1 services |
| [05-implementation.md](05-implementation.md) | Package layout, what is removed, phases, testing, docs |

Normative words: **must** / **must not** are requirements; **should** is the default unless there is a stated reason; **may** is optional.

## Summary

sda v2 manages **every** service as a Docker Compose project. The single 1,000-line `sda.yaml`
is replaced by a folder per service (`services/<name>/compose.yaml` + a small companion
`sda.yaml`), embedded in the binary and materialized into `~/.config/sda/` on first run. The
dual Docker/Compose code paths, the `docker create` argv builder and the v1 schema are removed.

What the user keeps: one binary, mostly the same verbs (`start`, `stop`, `restart`, `update`,
`logs`, `show`, `connect`, `exec`, `url`, `config ...`), `--json` everywhere, connection strings,
bulk operations. `create` becomes `up`, `list` becomes `ls`, `remove` becomes `rm`.

What is new: multi-container stacks as first-class catalog entries, a service selector for
`connect` / `exec` / `logs`, named endpoints for `url`, automatic host-port conflict resolution,
`sda forward` (temporary access to internal ports), `sda eject` (the fully resolved compose file),
`sda up` (create-or-start, like `docker compose up`, replacing `create`), `sda open` (open in
browser), and safe catalog
upgrades. Stacks always run detached.

## Goals

1. **Single execution path:** every lifecycle operation is a `docker compose` invocation.
2. **Standard compose files:** a service's `compose.yaml` is plain Compose, copy-pasteable from
   upstream, with no sda-specific keys. sda adds what it needs (project name, shared network,
   aliases, variables) at run time.
3. **Multi-container stacks** (Supabase, Kafka + UI, Grafana + Loki + Prometheus, ...) work with
   the same UX as single-container services.
4. **Idiomatic customization:** users edit `compose.yaml`, `.env`, `compose.override.yaml`, not an
   sda schema.
5. **Catalog upgrades are safe:** a new sda release updates services the user has not touched and
   never overwrites the ones they have.
6. **Same ergonomics as v1:** `$(sda url postgres)`, `sda connect postgres`, `--json`, prompts,
   exit codes, "Docker is not running" detection.

## Non-goals

- Backwards compatibility with v1 `sda.yaml`, v1 containers (`sda-postgres`) or v1 volumes. No
  migration tool. (v1 containers are simply not listed; see [02](02-compose-engine.md#ownership).)
- Building images. sda never passes `--build` and the catalog contains no `build:` sections.
- Fetching anything from the web other than image pulls done by Docker itself. The catalog ships
  only inside the binary.
- Security features: TLS, certificates, secrets management, auth. Local development only.
- Kubernetes / Helm (possible future, not designed for here).
- Compose files living outside `~/.config/sda/services/` (v1 allowed absolute `compose:` paths).
  A service folder may be a symlink/junction if a user wants that.

## Glossary

| Term | Meaning |
| :--- | :------ |
| **service** / **stack** | One sda-managed unit = one folder in `services/` = one compose project. Used interchangeably; "stack" emphasises multiple containers. The folder name is the service name. |
| **compose service** | A `services:` entry inside a `compose.yaml` (e.g. `db` inside the `supabase` stack). Called a *member* in this spec to avoid ambiguity. |
| **project** | The compose project, named `<prefix>-<service>` (e.g. `sda-postgres`). |
| **primary member** | The member that `connect`, `exec`, `logs`, `url` target when no member is given. |
| **entry member** | A member attached to the shared network and allowed to publish host ports. The primary member is always an entry member. |
| **internal member** | Any non-entry member: only on the project's private network, no published ports. |
| **shared network** | The external Docker network all entry members join (`simple-docker-apps` by default). |
| **catalog** | The service folders embedded in the binary (`internal/catalog/services/`). |
| **shipped files** | Files of a service folder that come from the catalog. |
| **local files** | Files sda or the user create that are never in the catalog: `override.env`, `compose.override.yaml`. |
| **sda variables** | `SDA_*` variables sda injects into every compose invocation (see [02](02-compose-engine.md#variables)). |

## Decision log

Decisions **D1–D8** come from the ideation document. **D9 onwards were made while writing this
spec** and were accepted on 2026-12-05; each says why and, where relevant, what the alternative
was.

| # | Decision | Where |
| :- | :------- | :---- |
| D1 | Metadata lives in a companion `services/<name>/sda.yaml`; `compose.yaml` stays standard (no `x-sda:`). | [01](01-configuration.md#service-metadata-sdayaml) |
| D2 | `create` (now `up`, D22) overrides persist per service and map to compose variable interpolation; port clashes are resolved by the `portConflict` strategy (`fail` default, `increment`, `random`). | [02](02-compose-engine.md#ports) |
| D3 | Project name `<prefix>-<name>`, default prefix `sda`. | [02](02-compose-engine.md#project-naming) |
| D4 | `connect` / `exec` / `logs` take an optional member selector; `url` supports named endpoints with a primary one. | [03](03-commands.md) |
| D5 | `config edit [service] [--meta]`, `config validate [service]`, `config reset` with the three v1 modes on whole folders, backups first. | [03](03-commands.md#config) |
| D6 | Keep the host-port pre-check, fed by `docker compose config --format json`. | [02](02-compose-engine.md#ports) |
| D7 | `forward`: detached by default, `-a/--attach`, `forward ls` / `forward rm` (were `list` / `stop`, D21), socat image pinned by tag + digest. | [03](03-commands.md#forward) |
| D8 | One folder per stack; only entry members join the shared network; no cross-stack wiring files; no web fetching of the catalog. | [01](01-configuration.md), [02](02-compose-engine.md#shared-network) |
| **D9** | **sda generates a compose override file at run time** that attaches entry members to the shared network and adds aliases. Shipped compose files must not mention the shared network. *Why:* keeps upstream compose files (Supabase etc.) untouched and makes the "only entry members on the shared network" rule true by construction instead of by validation. *Alternative:* every shipped compose file declares the external network itself (as the ideation table sketched). | [02](02-compose-engine.md#generated-override) |
| **D10** | **sda-managed overrides go into `services/<name>/override.env`, not `.env`.** `.env` is a shipped file (upstream stacks ship one). *Why:* `config diff` / `reset` can compare and restore shipped files without touching user state. sda reads `override.env` itself and injects the values as process environment, which Compose ranks above `.env`. | [01](01-configuration.md#local-files) |
| **D11** | **Keep `--port`, drop `--volume`** (closes the last sub-question of ideation Q2). `--port HOST:CONTAINER[@member]` sets the variable that publishes that port, found by reading the uninterpolated compose model, so it works for any compose file whose published port is a `${VAR}`. Volume changes go into `compose.override.yaml`. *Why:* `--port` is cheap once auto-resolution exists (same mechanism); a generic `--volume` would need a generated `!override` and is rarely needed. | [02](02-compose-engine.md#ports), [03](03-commands.md#up) |
| **D12** | **Port variables are discovered, not named by convention.** sda reads `docker compose config --no-interpolate` and takes the variable name from `${VAR:-default}` in each published port. Catalog files still follow the `SDA_PORT_<container>` naming convention for readability. A literal published port works but cannot be auto-remapped. | [02](02-compose-engine.md#ports) |
| **D13** | **Catalog manifest (`catalog.lock.json`)** records the hash of every shipped file sda wrote. It lets `config diff` tell *modified by you* from *updated in the catalog*, and lets `config reset` (no args) upgrade untouched services automatically. | [01](01-configuration.md#catalog-materialization-and-upgrades) |
| **D14** | **Install on explicit request only:** after the first run, a catalog service without a folder is installed only when named in `up`, `config edit` or `config reset`. New catalog services from a later release need no extra step to use, and a service the user deleted never comes back on its own. | [01](01-configuration.md#lifecycle) |
| **D15** | `up` uses `docker compose up --wait` by default (waits for healthchecks / running state), `--no-wait` opts out. *Why:* connection strings printed after `up` should be usable immediately. | [03](03-commands.md#up) |
| **D16** | Templates gain `{{env "VAR"}}` (resolved compose variables) and `{{port "member" N}}`; `{{.PORT}}` is dropped; `{{.NAME}}` becomes the member's alias on the shared network. Web URLs are templates too (v1 hard-coded `http://localhost:8888` and broke when the port changed). | [02](02-compose-engine.md#templates) |
| **D17** | Compose's default container naming is kept (`sda-postgres-postgres-1`); sda does not set `container_name`. Other containers reach a service by its shared-network alias (`postgres`, `supabase-studio`). | [02](02-compose-engine.md#shared-network) |
| **D18** | Ports keep v1 behaviour: published on all interfaces unless a compose file says otherwise. | [04](04-catalog.md) |
| **D19** | The global `sda.yaml` keeps v1 key names (`prefix`, `defaultNetwork`, `defaultPassword`) and adds `portConflict`. | [01](01-configuration.md#global-sdayaml) |
| **D20** | Minimum versions: Docker Engine 23, Docker Compose **2.21**. | [02](02-compose-engine.md#requirements) |
| D21 | `list` and `remove` are renamed to `ls` and `rm`, with no long-name aliases; `forward list` / `forward stop` become `forward ls` / `forward rm`; `ls` and `rm` are reserved service names. (Requested by the user.) | [03](03-commands.md) |
| D22 | `create` is replaced by `sda up <service>`: create if needed, then start, applying config changes to an existing stack via `compose up`; safe to repeat. Takes all former `create` flags, incl. `--no-start` (`compose create`). `start` stays "change nothing". (Requested by the user.) | [03](03-commands.md#up) |
| D23 | Stacks always run detached; no foreground mode for `up` / `start`. (Requested by the user.) | [03](03-commands.md) |
| D24 | `sda open <service> [endpoint]` opens a service in the browser: no endpoint = `connect --web`, falling back to the first http(s) endpoint; with an endpoint, that endpoint's URL. `connect --web` stays. (Answers former Q2, requested by the user.) | [03](03-commands.md#open) |
| D25 | **Installed vs. shipped are separate views.** `ls -a` shows only installed services (folders on disk), so pruned services stay hidden. `ls --catalog` shows everything the binary ships with status `installed` / `new` / `removed`. The manifest keeps deleted services' entries to tell `removed` from `new`. `show` works on not-installed catalog services, every other command except `up` / `config edit` / `config reset` refuses them. A project whose folder was deleted shows as orphaned in `ls` and can be removed with `rm`. (Requested by the user.) | [01](01-configuration.md#per-service-state), [03](03-commands.md#ls---catalog) |
| D26 | **No unsolicited output.** stdout is the command's result (incl. informational lines); stderr is only for errors and warnings about something wrong in this invocation; a successful command on a healthy config writes nothing to stderr. No first-run message, no upgrade/"catalog updated" notices (dropped the earlier once-per-version hint), no tips. Upgrade information lives in the `ls -a` summary line, `ls --catalog` and `config diff`. `eject`'s warning becomes a YAML comment. *Why:* unexpected stderr breaks CI pipelines (cf. the .NET first-run banner). (Requested by the user.) | [03](03-commands.md), [01](01-configuration.md#lifecycle) |
| D27 | **Supabase is the first flagship stack** (answers former Q1, decided in phase 5). The spec examples were written around it; it has two entry members, nine internal ones and `{{env}}` endpoints, so it exercises the member selector, endpoints and `forward`. Appwrite, LocalStack, Kafka + UI, Grafana + Loki + Prometheus can follow later. | [04](04-catalog.md#flagship-multi-container-stacks) |

## Open questions

Q1 (which flagship stacks ship) was answered by D27.

| # | Question | Notes |
| :- | :------- | :---- |
| Q3 | Should `config diff` print line-level diffs (`--patch`)? | **Deferred** until the implementation exists, to see whether file-level output is enough. Spec requires file-level only; a line diff needs a small diff implementation or a dependency. |
