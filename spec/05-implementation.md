# 05 — Implementation

## Package layout

```text
cmd/                         # Cobra commands (same structure as v1, one file per command)
  root.go errors.go helpers.go table.go
  up.go start.go stop.go restart.go rm.go update.go logs.go ls.go
  show.go connect.go open.go exec.go url.go forward.go eject.go
  config.go config_validate.go config_diff.go config_reset.go
internal/
  catalog/                   # embedded service folders + default global sda.yaml
    catalog.go               # FS, List(), Files(name), Hash(name)
    services/<name>/...
  config/                    # global sda.yaml, service discovery, service sda.yaml
    global.go                # Global{Prefix, Network, Password, PortConflict}
    service.go               # Service{Name, Dir, Meta, ComposeFile, OverrideFile, ...}, Discover(configDir)
    meta.go                  # Meta{Name, Description, Category, Primary, Entry, Connect, Endpoints}
    names.go                 # service name / prefix / network name rules
    decode.go                # strict YAML + mapstructure decoding (unknown keys)
    dotenv.go                # read/update override.env, preserving comments and order
    manifest.go              # catalog.lock.json, per-service State(), materialize, backup
  compose/                   # was internal/docker
    api.go runner.go exec.go dockertest/   # kept: Runner seam, capture/run/runInteractive, daemon-down mapping
    project.go               # composeArgs(), generated override, resolved environment
    model.go                 # config --format json (+ --no-interpolate) parsing
    status.go                # docker ps grouping, stack state, compose ps parsing (NDJSON + array), volumes
    lifecycle.go             # Up, Start, Stop, Restart, Down, Pull, Logs, Exec, EnsureNetwork (was network.go)
    ports.go                 # CheckPortConflicts (kept), port variables, strategies
    forward.go               # forward run/ls/rm
    templates.go             # was connection.go
    shellwords.go            # kept
  utils/                     # unchanged: output, prompts, OpenURL, Enum flag
```

Phase 2 built `internal/compose` as a new package next to v1's `internal/docker`, copying the
pieces it keeps (runner seam, `capture`/`run`, daemon-down mapping, port parsing, `shellwords.go`)
and its own `dockertest`, so v1 keeps working untouched until phase 4 deletes `internal/docker`
as a whole.

## Removed

| Removed | Reason |
| :------ | :----- |
| `cmd/defaultConfig.yaml`, `cmd/defaultconfig_test.go` | Replaced by `internal/catalog/services/` |
| `internal/docker/create.go` (`buildCreateArgs`, image pull, `ImageID` / `ContainerImageID`) | Compose creates and diffs |
| `internal/docker/compose_status.go` (`docker compose ls`, merging into lists) | Replaced by the label-grouped `docker ps` status model |
| `internal/docker/operations.go` container operations (`start`/`stop`/`rm`/`volume rm` per container, `isOwned`, `managedLabels`) | All lifecycle goes through compose |
| `internal/docker/transformations.go` (port/volume/version string transforms) | Compose syntax is used directly; keep only what `--port` parsing needs |
| `config.Docker`, `PortMapping`, `Volume`, `Service.Compose`, `IsComposeService()`, `ResolvePassword()` | v1 schema |
| `config_reset.go` `mergeDefaults()` YAML-node surgery, `config_diff.go` `diffFields()` | Folder/file-based diff and reset |
| `config.CONFIG` package global | Pass `*config.Global` / services explicitly (already the direction in v1 `Api.cfg`) |
| `create`, `list`, `remove` commands; `create --build`, `create --volume`, `update --network/--password`, `list --compose` | See [03](03-commands.md#removed-commands-and-flags) |
| `test/helpers.go`, `test/fixtures/*_config.yaml` | v1 config fixtures (`test/fixtures/compose/` stays) |

`go.yaml.in/yaml/v3` stays a direct dependency: config decoding, compose member discovery and the
catalog convention tests use it.

## Phases

All work is committed directly to the `feature/compose_only_rewrite` branch; there are no
per-phase PRs. A phase may take as many commits as it needs, and each commit title starts with
its phase:

```text
phase_1 - add service discovery and metadata parsing
phase_1 - add catalog manifest and per-service state
phase_2 - generate compose override for entry members
```

Work that belongs to no phase (spec edits, tooling) uses a plain title. The end of every phase
leaves `go test ./...` green and the binary buildable; intermediate commits should, but may break
tests when a change is too large to split. v1 behaviour may break between phases; `main` only
receives the finished branch.

### Phase 1 — Config and catalog foundations

- `internal/config`: global file, discovery, `sda.yaml` metadata, name rules, dotenv
  read/update, manifest and per-service state.
- `internal/catalog`: embed FS with `all:`, two hand-written services (`postgres`, `redis`) as
  fixtures for later phases.
- First-run materialization and lazy materialization.

Done when: unit tests cover discovery (valid, invalid, reserved names, missing compose file),
metadata defaults and validation, `override.env` round-trip preserving comments, every manifest
state in the table of [01](01-configuration.md#per-service-state).

### Phase 2 — Compose engine

- File set and generated override, resolved environment.
- Resolved / raw model parsing, port variable discovery, conflict strategies.
- Status model (`docker ps` grouping, `compose ps` parsing in both JSON shapes).
- Lifecycle wrappers, templates (`port`, `env`, `NAME`), forward.

Done when: `FakeRunner` tests assert the exact argv and environment of every compose call,
the generated override content for single- and multi-member stacks, state aggregation including
`partial` and one-off containers, port remapping writing `override.env`.

### Phase 3 — Catalog conversion

- Generator + manual review of all 40 services (see [04](04-catalog.md#conversion-of-the-v1-services)).
- Catalog convention tests.

Done when: all 40 folders exist, convention tests pass, the parity checklist is complete.

### Phase 4 — Commands

- Rewire every command to the engine; replace `create` with `up`; rename
  `list` / `remove` to `ls` / `rm`; add `forward`, `eject`, `open`; rework `config *`.
- Delete everything in [Removed](#removed).

Done when: `cmd/commands_test.go` covers every command and flag in [03](03-commands.md) through
`newHarness(t)` (temp config dir with fixture services + `FakeRunner`), including bulk mode,
JSON output, prompts, and the error messages quoted in the spec.

### Phase 5 — First stack, docs, release

- At least one flagship multi-container stack (README Q1).
- README rewrite (service table generated from the catalog's `sda.yaml` files, or checked by a
  test), AGENTS.md rewrite, `task docs`.
- Manual smoke test on Windows and Linux (macOS if available): first run, up/connect/url for
  postgres, the multi-member stack end to end incl. `forward`, `config reset` after a simulated
  catalog change.

*As implemented:* the stack is `supabase` (D27, [04](04-catalog.md#flagship-multi-container-stacks)).
The README service table is generated by `internal/catalog/readme_test.go` (`task docs` runs it
with `-update`; without it the test fails when the table is stale). `cmd` tests run on a fixed
test catalog (`shippedCatalog` seam, eight real service folders copied from the embedded
catalog), so adding a catalog service changes no `cmd` test or golden file. The smoke test ran
on Windows 11 (Docker 29.10, Compose 5.8); Linux and macOS are still open.

## Testing

| Level | What | How |
| :---- | :--- | :-- |
| Unit | config, dotenv, manifest, templates, port variable parsing, status aggregation | Standard `testing`, table-driven, `t.TempDir()` config dirs |
| Engine | argv + env of every docker / compose call | `dockertest.FakeRunner` (extended to record env and stub `config --format json` / `ps` output from fixtures in `test/fixtures/compose/`) |
| Commands | CLI behaviour, output, exit codes | `newHarness(t)` in `cmd/commands_test.go` |
| Catalog conventions | rules in [04](04-catalog.md#conventions-for-shipped-services) for every shipped service | Go test parsing `compose.yaml` with `go.yaml.in/yaml/v3` (no Docker needed) |
| Catalog integration | `docker compose config --quiet` for every shipped service, with sda's generated override and environment | Test behind the `integration` build tag; run in CI where Docker is available (`task test-integration`) |

`FakeRunner` gains: recorded environment per call, and an `OnEnv` / fixture helper for JSON
outputs. Golden files for `ls` / `show` table output, as today's `table_test.go` does.

Coverage target unchanged (70%+ on core logic).

## Documentation updates

- `AGENTS.md`: rewrite Architecture, Config, Command Reference, Code Patterns, Important
  Implementation Details for v2; drop every Docker-vs-Compose branch description.
- `README.md`: new config layout, customization guide (`override.env`, `compose.override.yaml`,
  adding a custom service), `forward` / `eject`, catalog upgrade flow, service table.
- `bin/gendocs` output regenerated.
- `spec/` stays as the design record; update it when the implementation deviates.
