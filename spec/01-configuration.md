# 01 — Configuration

## Config directory

Default: `$HOME/.config/sda/` on every OS (v1 behaviour). `--config <file>` points at a different
global `sda.yaml`; the **config directory is the directory of that file**, and everything below is
resolved relative to it.

```text
~/.config/sda/
├── sda.yaml                     # global settings
├── catalog.lock.json            # manifest of materialized shipped files (sda-owned, do not edit)
├── backups/                     # created by `config reset`
│   └── 20261205-142233/
│       └── services/postgres/...
└── services/
    ├── postgres/
    │   ├── compose.yaml         # shipped
    │   ├── sda.yaml             # shipped (metadata)
    │   └── override.env         # local: written by `up --port/--password/...`
    ├── supabase/
    │   ├── compose.yaml         # shipped (upstream, adaptations listed in its header)
    │   ├── sda.yaml             # shipped
    │   ├── .env                 # shipped (upstream defaults)
    │   ├── volumes/db/roles.sql # shipped companion file
    │   └── compose.override.yaml# local: user customization
    └── myapp/                   # custom service, not in the catalog
        └── compose.yaml
```

Service discovery: every direct subdirectory of `services/` whose name is a valid service name
and that contains `compose.yaml` (or `compose.yml`, `docker-compose.yaml`, `docker-compose.yml`,
searched in that order) is a service. Other subdirectories are ignored, with a warning from
`config validate`. Symlinks/junctions to directories are followed.

### Service names

- Must match `^[a-z0-9][a-z0-9_-]*$` (Compose project-name rules, so `<prefix>-<name>` is valid).
- Reserved (rejected by discovery with a warning, and an error in `config validate`): `ls`,
  `rm` (they collide with `sda forward ls|rm`).
- Max length 48, so `<prefix>-<name>-<member>-<n>` stays readable. (Docker itself has no hard
  limit here; this is a sanity bound.)
- A name given on the command line is a service only if it names a direct, non-hidden folder of
  `services/` (or a catalog service): `.`, `..`, hidden names and anything with `/` or `\` are
  `Unknown service`, so no command resolves a path outside its own service folder.

## Global `sda.yaml`

```yaml
# ~/.config/sda/sda.yaml
prefix: sda                         # project name prefix: <prefix>-<service>
defaultNetwork: simple-docker-apps  # shared network for entry members
defaultPassword: Start123++         # injected as SDA_PASSWORD unless overridden
portConflict: fail                  # fail | increment | random
```

| Key | Type | Default | Rules |
| :-- | :--- | :------ | :---- |
| `prefix` | string | `sda` | Same character rules as service names; must not end with `-`. |
| `defaultNetwork` | string | `simple-docker-apps` | Valid Docker network name. |
| `defaultPassword` | string | `Start123++` | Any string. Inserted unescaped into templates (v1 behaviour). |
| `portConflict` | enum | `fail` | See [02 › Ports](02-compose-engine.md#ports). |

- Unknown keys: error in `config validate`, warning (stderr, text mode only) on normal commands.
  Keys are case-sensitive: `portconflict` is an unknown key, not `portConflict`.
- A missing key takes its default. A missing file is created from the embedded default on first
  run (see below).
- Decoded with `go.yaml.in/yaml/v3` + `mapstructure` (no viper, no env overrides), which reports
  unknown keys by their exact path (`connect[1].clii`); the service `sda.yaml` uses the same decoder.

## Service metadata (`sda.yaml`)

Optional. Without it a service still works: its name is the folder name, its primary member is
the sole compose service (a multi-member stack without `sda.yaml` is an error for commands that
need a primary member), and it has no `connect` commands or endpoints.

```yaml
# services/postgres/sda.yaml
name: PostgreSQL                 # display name (v1: outputName). Default: folder name
description: Relational database # one line, shown by `ls -a` and `show`
category: sql                    # free-form grouping for `ls -a` (sql, nosql, cache, queue, search, tools, ...)
primary: postgres                # default: the sole compose service
entry: [postgres]                # default: [primary]. Members joined to the shared network
connect:
  - member: postgres             # default: primary
    cli: psql 'postgresql://postgres:{{.PASSWORD}}@localhost:5432'
endpoints:
  - name: db                     # default: "default"; first endpoint is the primary one
    member: postgres             # default: primary
    url: 'postgresql://postgres:{{.PASSWORD}}@{{.HOST}}:{{port 5432}}/postgres'
```

A multi-member example (the shipped one, see [04 › Flagship](04-catalog.md#flagship-multi-container-stacks)):

```yaml
# services/supabase/sda.yaml
name: Supabase
description: Postgres, Auth, REST, Realtime, Storage, Edge Functions and Studio
category: platform
primary: api-gw                  # Envoy: the APIs and Studio on one port
entry: [api-gw, supavisor]       # db, studio, auth, ... stay internal
connect:
  - member: db
    cli: psql -U postgres
  - member: api-gw
    web: 'http://{{.HOST}}:{{port 8000}}'
endpoints:
  - name: api
    url: 'http://{{.HOST}}:{{port 8000}}'
  - name: db
    member: supavisor
    url: 'postgresql://postgres.{{env "POOLER_TENANT_ID"}}:{{env "POSTGRES_PASSWORD"}}@{{.HOST}}:{{port 5432}}/{{env "POSTGRES_DB"}}'
  - name: pooler
    member: supavisor
    url: 'postgresql://postgres.{{env "POOLER_TENANT_ID"}}:{{env "POSTGRES_PASSWORD"}}@{{.HOST}}:{{port 6543}}/{{env "POSTGRES_DB"}}'
```

### Fields

| Field | Type | Required | Rules |
| :---- | :--- | :------- | :---- |
| `name` | string | no | Display name. |
| `description` | string | no | One line. |
| `category` | string | no | Lower-case word. |
| `primary` | string | if the stack has >1 member | Must name a member of the compose model. |
| `entry` | []string | no | Members of the compose model. `primary` is added if missing. |
| `connect[]` | list | no | Each item: `member` (default primary), and at least one of `cli`, `web`. At most one item per member. |
| `connect[].cli` | template | no | Command run inside the member's container via `docker compose exec`. Tokenized with the existing quote-aware `splitArgs()`. |
| `connect[].web` | template | no | URL opened in the browser by `connect --web`. |
| `endpoints[]` | list | no | Each item: `name` (default `default`, unique), `member` (default primary), `url` (template, required). |

- Unknown keys are errors in `config validate` and warnings otherwise (same as the global file).
- Members referenced by `primary`, `entry`, `connect[].member`, `endpoints[].member` must exist in
  the compose model, and `endpoints` / `web` templates may only use `{{port}}` on entry members
  (internal members publish nothing). Checked by `config validate`.
- Whether the service uses a password is **detected**, not declared: a service "has a password"
  when its raw compose files (any of the file set) or any template reference `SDA_PASSWORD` /
  `{{.PASSWORD}}`. Replaces v1 `hasPassword`. `hasCliConnect` / `hasWebConnect` are replaced by
  the presence of `cli` / `web`.
- Removed v1 fields: `defaultVersion` (now the default of `${SDA_VERSION:-...}` in the compose
  file), `customPassword` (now `SDA_PASSWORD` in `override.env`), `compose`, `docker.*`.

## Local files

Files that are never part of the catalog. `config diff` ignores them, `config reset` keeps them
(unless `--include-local`), backups include them.

| File | Written by | Purpose |
| :--- | :--------- | :------ |
| `override.env` | `up` flags, port auto-resolution, `config edit --env`, the user | `KEY=VALUE` lines read by sda and injected into compose as process environment. Highest priority after CLI flags (see [02 › Variables](02-compose-engine.md#variables)). |
| `compose.override.yaml` (or `compose.override.yml`) | the user | Standard compose override, added to the file set after `compose.yaml`. The place for volume, env, command, resource changes. |

`override.env` format: dotenv as Compose reads it (`KEY=VALUE`, `#` comments, optional quotes).
sda **must** preserve comments, order and unknown keys when it updates a key (rewrite the
matching line, append new keys at the end). A file sda creates starts with a header comment:

```text
# Written by sda. Edit freely; sda only updates the SDA_* keys it manages.
SDA_PORT_5432=5433
```

Anything else a user adds to a service folder (scripts, data) is treated as a **shipped-file
modification** if its path exists in the catalog and as an **extra file** otherwise; extra files
are reported by `config diff` and kept by `config reset`.

## Catalog materialization and upgrades

The catalog is `internal/catalog/services/**`, embedded with `//go:embed all:services` (the
`all:` prefix is required, otherwise `.env` and other dotfiles are silently dropped).

### Manifest

`catalog.lock.json`, owned by sda:

```json
{
  "version": 1,
  "sdaVersion": "v2.0.0",
  "services": {
    "postgres": {
      "files": {
        "compose.yaml": "sha256:…",
        "sda.yaml": "sha256:…"
      }
    }
  }
}
```

It records, per service, the hash of each shipped file **as sda last wrote it**. Hashes are over
the file bytes with line endings normalized to `\n` (so a Git checkout with CRLF or an editor
switching endings does not count as a modification).

### Per-service state

Computed by comparing three things: the embedded catalog (C), the manifest (M), the disk (D).

| State | Condition | Meaning |
| :---- | :-------- | :------ |
| `current` | D = M = C | Up to date, untouched. |
| `outdated` | D = M ≠ C | Untouched, a newer sda ships a different version. Safe to upgrade. |
| `modified` | D ≠ M, M = C | User edited shipped files. |
| `conflict` | D ≠ M, M ≠ C | User edited *and* the catalog changed. |
| `new` | in C, not in M, not on disk | Never installed: added to the catalog by a newer sda. |
| `removed` | in C, in M, not on disk | Installed once, then deleted by the user. |
| `retired` | in M, not in C, on disk | Shipped by an older sda, dropped from the catalog. Left alone. |
| (dropped) | in M, not in C, not on disk | Nothing to show; the manifest entry is deleted on the next manifest write. |
| `custom` | on disk, not in C or M | User's own service. |
| `current` / `modified` | in C, on disk, not in M | Manifest lost or folder created by hand: `current` when D = C, else `modified`, so it is never overwritten silently. |

"D = M" compares only the files listed in M; local files and extra files are ignored. A shipped
file deleted by the user counts as a modification. A file a newer catalog adds (in C, not in M)
counts only when the disk already has a different file at that path (the user's own file, which
an upgrade would overwrite: `conflict`); absent on disk, the service stays `outdated` and the
upgrade adds it.

The manifest **keeps the entry of a service whose folder the user deleted**; that is what
separates `removed` (you deleted it, sda leaves it deleted) from `new` (you have never seen it).

**Installed** means "has a folder on disk" (`current`, `outdated`, `modified`, `conflict`,
`retired`, `custom`). Only installed services count as services for discovery, `ls`, bulk
operations and every command except the ones listed under *Installing* below. The catalog-only
states (`new`, `removed`) are visible through `ls --catalog`, `show` and `config diff`.

### Lifecycle

1. **First run** (no global `sda.yaml` *and* no manifest): write the default global `sda.yaml`,
   materialize every catalog service, write the manifest. **Silently**: nothing is printed, so a
   fresh CI container behaves exactly like a configured machine (D26). `sda config path` shows
   where the config lives.
2. **Installing** a `new` or `removed` catalog service (D14, D25) happens only on an explicit,
   named request; sda never re-creates a folder the user deleted on its own:
   - `sda up <service>`: installs, then creates and starts. Its normal
     output on stdout starts with `Installed 'qdrant' from the catalog` (`"installed": true` in
     JSON): it is part of what the requested command did, not a notice.
   - `sda config reset <service>`: installs without starting.
   - `sda config edit <service>`: installs, then opens the editor.
   Every other command on a catalog-only service fails with
   `Service 'qdrant' is not installed (sda ls --catalog; install with sda up qdrant)`, except
   `show`, which describes it from the embedded catalog, and `config path` / `config diff`, which
   report where it would go and its state; none of them writes anything.
3. **Upgrades** are explicit: `config reset` (no arguments) upgrades every `outdated` service and
   materializes nothing else (see [03 › config reset](03-commands.md#config-reset)).
4. **No upgrade notices.** sda never announces a new catalog on its own (D26). The information
   is where the user looks for it:
   - `sda ls -a` (text mode) ends with a summary line when there is something to report, e.g.
     `2 new services in the catalog (sda ls --catalog), 2 can be upgraded (sda config reset), 1 has conflicts (sda config diff)`.
     "Can be upgraded" counts only `outdated` services, the ones `config reset` upgrades;
     `conflict` services are counted apart, since reset skips them. `removed` services are not
     counted: deleting them was the user's choice.
   - `sda ls --catalog` marks `new` services; `sda config diff` lists `outdated` / `conflict`.
   The manifest's `sdaVersion` is informational only (written whenever the manifest is).

A running stack whose shipped files change on disk keeps running with what it was started with;
the next `up` / `update` applies the new files. sda does not restart anything on
upgrade.
