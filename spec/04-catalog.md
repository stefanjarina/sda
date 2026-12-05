# 04 — Catalog

The catalog is the product (see the ideation doc, "Tool niche"). This document fixes the
conventions every shipped service follows and how the 40 v1 services are converted.

## Location

```text
internal/catalog/
├── catalog.go            # //go:embed all:services ; FS, List(), Files(name)
├── default-sda.yaml      # global sda.yaml written on first run
└── services/
    ├── postgres/{compose.yaml, sda.yaml}
    └── ...
```

`cmd/defaultConfig.yaml` is deleted once the conversion is done.

## Conventions for shipped services

Checked by `internal/catalog` tests (see [05 › Testing](05-implementation.md#testing)), so a
violation fails CI.

### compose.yaml

1. File name `compose.yaml`. No top-level `name:` (sda passes `-p`). No `version:`.
2. **No `build:`**, no `container_name:`, no `profiles:` (sda would not activate them).
3. **Never mention the shared network** (D9). Members use the implicit `default` network unless
   the upstream file says otherwise.
4. **Image tag through `SDA_VERSION`** for single-member services:
   `image: postgres:${SDA_VERSION:-latest}`; the default is the v1 `defaultVersion`. Multi-member
   stacks pin their tags (upstream practice) and may skip `SDA_VERSION`.
5. **Passwords through `SDA_PASSWORD`** with the v1 default as fallback, so `eject`-ed or
   hand-run files still work: `POSTGRES_PASSWORD: ${SDA_PASSWORD:-Start123++}`.
6. **Published ports through variables:** `"${SDA_PORT_<CONTAINER>:-<HOST>}:<CONTAINER>"` for
   single-member services; `SDA_PORT_<MEMBER>_<CONTAINER>` (upper-case, `-` → `_`) in
   multi-member stacks. Short syntax, no host IP (D18). *As implemented:* the convention test
   requires these names in upstream stacks too (an earlier draft allowed keeping upstream's own
   variable, e.g. Supabase's `POSTGRES_PORT`, which upstream also uses as an internal port); the
   renaming is listed in the stack's header comment.
7. **Only entry members publish ports.** Internal members use `expose:` or nothing.
8. **Data in named volumes**, declared under top-level `volumes:` with short names (`data`,
   `config`), so `rm --volumes` (`down --volumes`) cleans everything. Bind mounts are allowed
   only for read-only companion files inside the service folder (`./init.sql:/docker-entrypoint-initdb.d/init.sql:ro`)
   and for host sockets (`/var/run/docker.sock`, Portainer).
9. **Healthchecks** for every entry member where the image has a usable probe (`pg_isready`,
   `redis-cli ping`, `mysqladmin ping`, HTTP `/health` with `wget`/`curl` if present in the
   image). `up` waits on them (D15). Where no probe exists, omit it: `--wait` then waits for
   the running state.
10. `restart:` is not set (v1 containers had no restart policy; dev services should not come back
    after a reboot unless the user wants it, which they can add in `compose.override.yaml`).
11. A short header comment: what the service is, the upstream source for multi-member stacks, and
    any one-time setup (e.g. Couchbase cluster init), carried over from v1 comments.

### sda.yaml

1. `name`, `description`, `category` always set.
2. `primary` set for multi-member stacks; omitted for single-member services.
3. Every service with a v1 `connectionString` has an `endpoints` entry; every service with a v1
   `cliConnectCommand` / `webConnectUrl` has a `connect` entry.
4. Templates render against the default resolved model (tested).

### Upstream stacks

Multi-member stacks taken from upstream (Supabase, Appwrite, ...) keep upstream's `compose.yaml`,
`.env` and companion files **byte-identical where possible**, so a catalog update is "drop in the
new upstream files". Adaptations that are unavoidable (removing `container_name:`, `restart:`,
`build:`, binding ports to sda variables, turning data bind mounts into named volumes, making the
remaining bind mounts read-only) are listed in the header comment of `compose.yaml` so they can
be reapplied on the next update. `sda.yaml` holds everything sda-specific. Upstream stacks keep
their own credentials in `.env` and need not use `SDA_PASSWORD` (so `up --password` does not
apply to them).

## Conversion of the v1 services

Mechanical mapping from a v1 `cmd/defaultConfig.yaml` entry to a folder:

| v1 field | v2 location |
| :------- | :---------- |
| `name` | folder name |
| `outputName` | `sda.yaml` `name` |
| (comment above the entry) | `compose.yaml` header comment |
| `defaultVersion` + `docker.imageName` | `image: <imageName>:${SDA_VERSION:-<defaultVersion>}` |
| `hasPassword`, `customPassword` | dropped (detected / `override.env`) |
| `docker.envVars` | `environment:` map; `{{.PASSWORD}}` → `${SDA_PASSWORD:-Start123++}`; `{{.NAME}}` → literal service name |
| `docker.portMappings` (`host`, `container`, `hostIp`) | `ports:` `"${SDA_PORT_<container>:-<host>}:<container>"` (`hostIp` kept as a literal prefix if set) |
| `docker.volumes` `isNamed: true` | named volume; `{{.NAME}}` / `{{.NAME}}-data` → `data`, `{{.NAME}}-<x>` → `<x>` (`config`, `apps`) |
| `docker.volumes` `isNamed: false` | bind mount (only the Docker socket in v1) |
| `docker.volumes[].options` | appended (`:ro`) |
| `docker.isPersistent` | dropped (implied by volumes) |
| `docker.additionalDockerArguments` | the matching compose key: `--ulimit nofile=262144:262144` → `ulimits: {nofile: {soft: 262144, hard: 262144}}`; `--hostname x` → `hostname: x` (`sda-rabbitmq` becomes `rabbitmq`); others case by case |
| `docker.customAppCommands` | `command:` as a list; v1 items that contain spaces (`--smp 1`, `redpanda start`) are split into separate list entries |
| `cliConnectCommand` | `sda.yaml` `connect[0].cli` |
| `webConnectUrl` | `sda.yaml` `connect[0].web`, rewritten as a template: `http://localhost:8888` → `http://{{.HOST}}:{{port 8080}}` |
| `connectionString` | `sda.yaml` `endpoints[0].url`; `{{.PORT}}` → `{{port <first container port>}}` |
| section comments (`# --- SQL ---`) | `sda.yaml` `category` |

Rules for the conversion work:

- Done by a throw-away generator (`bin/convert-catalog/main.go`, deleted after phase 3) that
  reads `cmd/defaultConfig.yaml` and writes the folders, followed by **manual review of each
  service** (healthchecks, comments, command splitting). The generator is not shipped.
- Behaviour parity check per service: v2 publishes the same host ports, uses the same image
  tag and the same password as v1, and its endpoint renders to the same string as v1
  `sda url <svc>`. Recorded as a checklist in `spec/phase_3-parity.md`, committed with phase 3.
  *As implemented:* `sda up` does not exist until phase 4, so the check compares v1 (rendered
  with v1's own code) against the real `docker compose config` of each folder prepared by
  `compose.Engine` (also environment, command argv and volume targets). Healthchecks were
  smoke-tested with `docker compose up --wait` for every service whose image was available;
  the results are part of the checklist.
- Header comment format: `# <name>: <description>.`, then the v1 comment (reworded where it
  named v1 container names or commands), then notes such as "in-memory only" or "the image
  declares its own healthcheck". Entry members without a healthcheck are listed, with the
  reason, in `withoutHealthcheck` in `internal/catalog/conventions_test.go`.
- v1 container names inside values become shared-network aliases: redpanda's advertised
  internal listener `sda-redpanda:9092` → `redpanda:9092`, rabbitmq `--hostname sda-rabbitmq`
  → `hostname: rabbitmq`.
- `adminer`: its v1 comment ("use the container name sda-postgres as the server") becomes "use
  the service name (`postgres`, `mysql`, ...) as the server", matching the shared-network aliases.

## Flagship multi-container stacks

Requirements (former README Q1): at least one ships before the v2 release; it has more than one
entry member, at least one internal member, and an endpoint that uses `{{env}}`, so the member
selector, endpoints, `forward` and template features are exercised by the catalog tests and a
manual smoke test.

**Shipped in phase 5: `supabase`** (D27), from upstream `supabase/docker` at commit `9140cc7`
(2026-12-04). That upstream version moved Logflare/Vector into an optional
`docker-compose.logs.yml` and uses Envoy as the default gateway, so the main file has 11 members:

| Member | Role | Notes |
| :----- | :--- | :---- |
| `api-gw` | entry, primary | Envoy; REST, Auth, Storage, Realtime, Functions and Studio (basic auth) on host port 8000 |
| `supavisor` | entry | Postgres pooler; session mode on host port **54322** (upstream: `POSTGRES_PORT`, 5432, which would clash with the `postgres` service), transaction mode on 6543 |
| `db`, `studio`, `auth`, `rest`, `realtime`, `storage`, `imgproxy`, `meta`, `functions` | internal | reached through `api-gw`, `forward`, `exec` or `connect supabase db` |

Adaptations (also in the `compose.yaml` header): no `name:` / `container_name:` / `restart:`;
ports through `SDA_PORT_API_GW_8000`, `SDA_PORT_SUPAVISOR_5432`, `SDA_PORT_SUPAVISOR_6543`; named
volumes `db-data`, `storage`, `snippets` instead of `./volumes/...` bind mounts; `:ro` on the db
init scripts and the functions folder; in `.env`, `COMPOSE_FILE` is commented out and
`SUPABASE_PUBLIC_URL` / `API_EXTERNAL_URL` follow `${SDA_PORT_API_GW_8000:-8000}`, so a remapped
gateway port reaches Studio and Auth. Not shipped: the optional `docker-compose.*.yml` files, the
Kong/logs/proxy configs and upstream's shell scripts. The `.env` secrets are upstream's sample
values; its sample API keys (`ANON_KEY`, `SERVICE_ROLE_KEY`: JWTs signed with `JWT_SECRET`)
expire on 2027-01-09 23:00 UTC. Kept as upstream ships them (decided 2026-12-05); a newer
upstream `.env` is expected to bring fresh ones.
