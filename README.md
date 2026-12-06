# sda (Simple Docker Apps)

> [!WARNING]
> **A personal project, still unstable.** sda is a tool I wrote for my own use. Commands, config
> layout and the catalog can change between releases without a migration path.
>
> **Local development only, never production.** By design, sda does not deal with the security of
> the containers it runs: services use well-known default passwords, publish their ports on all
> interfaces, and get no TLS, secrets management or hardening.

A CLI that spins up local development servers in Docker with one short command: databases,
caches, queues, search engines and whole stacks such as Supabase.

```bash
sda up postgres                       # pulls, creates, starts, waits until healthy
export DATABASE_URL=$(sda url postgres)
sda connect postgres                  # psql inside the container
```

Every service is a plain **Docker Compose** project. sda ships a catalog of ready-made service
folders (a `compose.yaml` plus a little metadata) and gives them consistent commands: ports,
passwords, connection strings, shell access, logs and upgrades work the same way for a
one-container cache and for a ten-container platform.

## Requirements

sda shells out to the Docker CLI rather than talking to the daemon directly, so you need:

- [Docker](https://docs.docker.com/get-docker/) Engine 23 or newer, with the `docker` CLI on `PATH`
- the Docker Compose v2 plugin (`docker compose`), version 2.21 or newer

## Installation

- Download a binary from [Releases](https://github.com/stefanjarina/sda/releases/latest), or
- install with Go:

```powershell
go install github.com/stefanjarina/sda@latest
```

### Upgrading from 0.0.14 or older

Older versions kept every service in one big `~/.config/sda/sda.yaml` and created plain
containers (`sda-postgres`). This version reads neither: it does not migrate the old file and
does not see the old containers or volumes. Without cleanup, every command warns
`unknown keys (typo?): services` and no service is installed.

1. **Before upgrading**, remove the old services with the old binary, or they keep holding
   their host ports: `sda remove --all --volumes -y` (drop `--volumes` to keep the data volumes,
   which the new version will not reuse).
2. **Move the old config away**, e.g. rename `~/.config/sda/sda.yaml` to `sda.yaml.old`. The
   next command writes the new layout. Copy `prefix`, `defaultNetwork` or `defaultPassword` back
   into the new `sda.yaml` if you had changed them.
3. **Compose services** you had added with `compose:` become your own services: copy the folder
   with the compose file to `~/.config/sda/services/<name>/` (see [Your own services](#your-own-services)).

## How it works

- **One folder per service.** `services/<name>/compose.yaml` is standard Compose, copy-pasteable
  from upstream. A companion `sda.yaml` holds what Compose cannot express: display name,
  primary member, connect commands and named endpoints.
- **One compose project per service**, named `<prefix>-<service>` (`sda-postgres`). Containers
  keep Compose's names (`sda-postgres-postgres-1`); sda never sets `container_name`.
- **A shared network.** The *entry* members of every service join one external network
  (`simple-docker-apps`), so stacks reach each other by alias: `postgres`, `redis`,
  `supabase` (the primary member) or `supabase-<member>`. Internal members (a stack's own
  database, workers) stay on the stack's private network. sda adds the network in a generated
  override at run time, so shipped compose files never mention it.
- **Variables, not a schema.** Ports, password, image tag and network are compose variables
  (`SDA_PORT_5432`, `SDA_PASSWORD`, `SDA_VERSION`, `SDA_NETWORK`). Flags of `sda up` save them
  to the service's `override.env`.
- **Always detached.** `sda up` waits until health checks pass, then returns.
- **No surprises on stderr.** Successful commands write only to stdout; `--json` prints exactly
  one JSON document for every command.

## Configuration

Everything lives in one directory, `~/.config/sda/` on every OS (`--config <file>` points
elsewhere; the directory of that file is the config directory). The first run writes it
silently: the global `sda.yaml` plus a folder for every catalog service.

```text
~/.config/sda/
├── sda.yaml                     # global settings
├── catalog.lock.json            # hashes of the shipped files sda wrote (sda-owned)
├── backups/<timestamp>/         # written by `sda config reset`
└── services/
    ├── postgres/
    │   ├── compose.yaml         # shipped
    │   ├── sda.yaml             # shipped metadata
    │   └── override.env         # local: saved `up --port/--password/...` values
    ├── supabase/
    │   ├── compose.yaml, sda.yaml, .env, volumes/...   # shipped (upstream files)
    │   └── compose.override.yaml                       # local: your customization
    └── myapp/
        └── compose.yaml         # your own service
```

Global `sda.yaml`:

```yaml
prefix: sda                         # compose project name prefix: <prefix>-<service>
defaultNetwork: simple-docker-apps  # shared network for entry members
defaultPassword: Start123++         # injected as SDA_PASSWORD unless a service overrides it
portConflict: increment             # a host port is taken: increment | random | fail
```

`sda config path [service]` prints where things are, `sda config edit [service] [--meta|--env]`
opens a file in your editor, and `sda config validate` checks everything.

## Usage

```bash
# Lifecycle
sda up postgres                       # create if needed, then start (safe to repeat)
sda up postgres -p secret --port 5433:5432 --version 17   # saved to override.env
sda up postgres --recreate --pull     # fresh image, keep the data
sda up postgres --recreate --volumes  # start over, data is lost (asks first)
sda up postgres --no-start            # create only
sda start postgres | stop postgres | restart postgres
sda rm postgres [--volumes]
sda update postgres                   # pull newer images and apply them
sda stop --running                    # bulk: --all, --running, --stopped

# What is there
sda ls                                # running services (-c created, -s stopped, -a installed)
sda ls --catalog [--new|--not-installed]
sda show postgres                     # members, images (configured before up), ports, endpoints

# Access
sda url postgres                      # postgresql://postgres:Start123++@localhost:5432/postgres
sda url supabase db                   # a named endpoint
sda connect postgres                  # the service's CLI (psql, redis-cli, mongosh, ...)
sda connect supabase db               # ... of a specific member
sda open rabbitmq                     # web UI in the browser
sda exec postgres -- psql -U postgres -c '\l'
sda exec postgres -- psql -U postgres < dump.sql
sda logs supabase auth -f --tail 100

# Temporary access to an internal member (127.0.0.1 only)
sda forward supabase db 5432:15432
sda forward ls
sda forward rm supabase

# The fully resolved compose file, runnable without sda
sda eject postgres -o postgres.compose.yaml

# Which sda is this
sda --version                         # sda v0.0.18
sda version                           # plus the Go version and platform (--json too)
```

Global flags: `--config <file>`, `--json`, `-y/--yes`. Every command has `--help`; the full
reference is generated by `task docs` into `docs/cli` (markdown) and `docs/man`.

### Shell completion

`sda completion bash|zsh|fish|powershell` prints a completion script (`sda completion <shell> --help`
says where to put it). For PowerShell, add this to your `$PROFILE`:

```powershell
sda completion powershell | Out-String | Invoke-Expression
```

Service names complete from what fits the command: `up` offers installed and catalog services,
`stop` / `connect` / `exec` / `open` / `forward` running ones, `start` created ones that are not
fully running, `restart` / `rm` / `logs` / `update` created ones, the rest every installed
service. The second argument completes members (`connect`, `logs`, `exec`, `forward`) or
endpoints (`url`, `open`). Without Docker, every installed service is offered.

### Ports

Before `up`, sda checks that the host ports a service publishes are free. With
`portConflict: increment` (default) a clash takes the next free port, `random` any free port,
and the choice is saved to `override.env`, so the service keeps it; `fail` makes a clash an
error. `--port` and `--random-port` do the same for one run.

A service can set its own `portConflict` in its `sda.yaml`, for example `portConflict: fail`
for one whose port your apps hard-code, so it never starts silently on another port.

### Connection strings and templates

`connect`, `url` and `open` render templates from the service's `sda.yaml`:

```yaml
endpoints:
  - name: db
    member: supavisor
    url: 'postgresql://postgres.{{env "POOLER_TENANT_ID"}}:{{env "POSTGRES_PASSWORD"}}@{{.HOST}}:{{port 5432}}/postgres'
```

`{{.PASSWORD}}`, `{{.HOST}}`, `{{.NAME}}` (the member's alias on the shared network),
`{{port N}}` / `{{port "member" N}}` (the host port actually published for container port N)
and `{{env "VAR"}}` (a resolved compose variable). The first endpoint is the default one.

## Customizing a service

Prefer local files to editing shipped ones, so catalog upgrades stay automatic:

- **`override.env`**: compose variables (`KEY=VALUE`). `sda up -e KEY=VALUE`, `--port`,
  `--password`, `--version` and `--network` write it; `sda config edit <service> --env` opens
  it. A variable reaches a container only where the compose file references `${KEY}`.
- **`compose.override.yaml`**: a standard Compose override, merged after `compose.yaml`. The
  place for extra volumes, environment, commands, resource limits:

  ```yaml
  # ~/.config/sda/services/postgres/compose.override.yaml
  services:
    postgres:
      command: ["postgres", "-c", "max_connections=500"]
      volumes:
        - ./init.sql:/docker-entrypoint-initdb.d/init.sql:ro
  ```

Editing shipped files (`compose.yaml`, `sda.yaml`, a stack's `.env`) works too; sda then marks
the service `modified` and never overwrites it on upgrade.

## Your own services

Any folder under `services/` with a `compose.yaml` is a service; the folder name is its name.

```text
~/.config/sda/services/myapp/compose.yaml
```

```yaml
services:
  web:
    image: nginx:alpine
    ports:
      - "${SDA_PORT_80:-8081}:80"
```

```bash
sda up myapp && sda ls
```

Add an `sda.yaml` next to it for a display name, connect commands and endpoints. It is
required only for a stack with more than one member, to name the primary one:

```yaml
name: My app
description: Web front end and worker
category: tools
primary: web                 # the member connect/exec/logs/url use by default
entry: [web]                 # members on the shared network (default: [primary])
portConflict: fail           # overrides the global portConflict for this service
connect:
  - cli: sh                  # sda connect myapp
    web: 'http://{{.HOST}}:{{port 80}}'
endpoints:
  - url: 'http://{{.HOST}}:{{port 80}}'
```

Publish ports through `${VAR:-default}` and sda can detect clashes and remap them.

## Catalog upgrades

The catalog is compiled into the sda binary; nothing is ever downloaded except images.
`catalog.lock.json` remembers the hash of every shipped file sda wrote, so after you install a
newer sda:

```bash
sda ls -a                 # the last line says what is new or can be upgraded
sda ls --catalog          # every shipped service: installed / new / removed
sda config diff           # per-file: outdated, modified by you, conflict, ...
sda config reset          # upgrade every service you have not touched
sda config reset redis    # restore one service from the catalog (backup first)
sda up qdrant             # install a new catalog service and start it
```

`config reset` backs up the affected folders to `backups/<timestamp>/` first and keeps
`override.env` and `compose.override.yaml` unless `--include-local`. Running stacks keep running
with their old files until the next `sda up` / `sda update`. A service you delete is never
re-created on its own.

## Catalog

Generated from the catalog's `sda.yaml` and `compose.yaml` files (host ports are the defaults).

<!-- catalog:start (generated by go test ./internal/catalog -update; do not edit) -->

### Relational (SQL)

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `cockroachdb` | CockroachDB | Distributed SQL database (single node, insecure) | `cockroachdb/cockroach:latest` | 8089, 26257 |
| `crate` | Crate | Distributed SQL database for time series and search | `crate:latest` | 4200, 5432 |
| `firebird` | Firebird | Relational database | `firebirdsql/firebird:latest` | 3050 |
| `mariadb` | MariaDB | Relational database, MySQL fork | `mariadb:latest` | 3306 |
| `mssql` | MS SQL | Microsoft SQL Server, Developer edition | `mcr.microsoft.com/mssql/server:latest` | 1433 |
| `mysql` | MySQL | Relational database | `mysql:latest` | 3306 |
| `pgvector` | PostgreSQL + pgvector | PostgreSQL with the pgvector extension | `pgvector/pgvector:pg18` | 5432 |
| `postgres` | PostgreSQL | Relational database | `postgres:latest` | 5432 |
| `timescaledb` | TimescaleDB | PostgreSQL with the TimescaleDB extension | `timescale/timescaledb:latest-pg18` | 5432 |

### Analytics / time-series

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `clickhouse` | Clickhouse | Column-oriented analytics database | `clickhouse/clickhouse-server:latest` | 8123, 9000 |
| `influxdb` | InfluxDB | Time-series database | `influxdb:2` | 8086 |
| `trino` | Trino | Distributed SQL query engine | `trinodb/trino:latest` | 8088 |

### Document / multi-model

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `couchbase` | Couchbase | Document database with SQL++ queries | `couchbase:community` | 8091, 8092, 8093, 8094, 8095, 8096, 8097, 9123, 11207, 11210, 11280, 18091, 18092, 18093, 18094, 18095, 18096, 18097 |
| `dynamodb` | Dynamodb | Amazon DynamoDB local | `amazon/dynamodb-local:latest` | 8000 |
| `mongodb` | MongoDB | Document database | `mongo:latest` | 27017 |
| `ravendb` | Ravendb | Document database | `ravendb/ravendb:latest` | 8080, 38888 |
| `rethinkdb` | RethinkDB | Realtime JSON document database | `rethinkdb:latest` | 8080, 28015 |
| `surrealdb` | SurrealDB | Multi-model database | `surrealdb/surrealdb:latest` | 8000 |

### Wide-column

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `aerospike` | Aerospike | Key-value and document database | `aerospike/aerospike-server:latest` | 3000, 3001, 3002 |
| `cassandra` | Cassandra | Wide-column database | `cassandra:latest` | 9042 |
| `scylladb` | ScyllaDB | Cassandra-compatible wide-column database | `scylladb/scylla:latest` | 9042 |

### Graph

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `arangodb` | ArangoDB | Multi-model graph and document database | `arangodb:latest` | 8529 |
| `neo4j` | Neo4j | Graph database | `neo4j:latest` | 7474, 7687 |

### Caches / key-value

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `etcd` | etcd | Distributed key-value store | `gcr.io/etcd-development/etcd:v3.7.2` | 2379 |
| `memcached` | Memcached | In-memory cache | `memcached:latest` | 11211 |
| `redis` | Redis | In-memory key-value store | `redis:latest` | 6379 |
| `redispersistent` | Redis Persistent | Redis with append-only persistence | `redis:latest` | 6379 |
| `valkey` | Valkey | In-memory key-value store, Redis fork | `valkey/valkey:latest` | 6379 |

### Messaging / streaming

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `nats` | NATS | Messaging system with JetStream | `nats:latest` | 4222, 8222 |
| `rabbitmq` | RabbitMQ | Message broker with management UI | `rabbitmq:management` | 5672, 15672 |
| `redpanda` | Redpanda | Kafka-compatible streaming platform | `redpandadata/redpanda:latest` | 9644, 19092 |

### Object storage

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `rustfs` | RustFS (S3) | S3-compatible object storage | `rustfs/rustfs:latest` | 9000, 9001 |

### Search / vector

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `elasticsearch` | Elasticsearch | Search and analytics engine (security disabled) | `elasticsearch:9.5.3` | 9200, 9300 |
| `meilisearch` | Meilisearch | Search engine | `getmeili/meilisearch:latest` | 7700 |
| `qdrant` | Qdrant | Vector database | `qdrant/qdrant:latest` | 6333, 6334 |
| `solr` | Solr | Search platform | `solr:latest` | 8983 |

### Platforms (multi-container stacks)

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `supabase` | Supabase | Postgres, Auth, REST, Realtime, Storage, Edge Functions and Studio | 11 containers | 6543, 8000, 54322 |

### Dev tools

| Service | Name | Description | Image | Host ports |
| :------ | :--- | :---------- | :---- | :--------- |
| `adminer` | Adminer | Web UI for SQL databases | `adminer:latest` | 8888 |
| `dagu` | Dagu | Workflow engine and cron alternative with a web UI | `ghcr.io/dagucloud/dagu:latest` | 8090 |
| `keycloak` | Keycloak | Identity and access management (dev mode) | `quay.io/keycloak/keycloak:latest` | 8180 |
| `mailpit` | Mailpit | SMTP mail catcher with web UI | `axllent/mailpit:latest` | 1025, 8025 |
| `portainer` | Portainer | Docker management web UI | `portainer/portainer-ce:latest` | 9080 |

<!-- catalog:end -->

### Notes

- **Drop-in alternatives share a host port** on purpose, so an app's connection string does not
  change. By default (`portConflict: increment`) the second one started simply gets the next free
  port: 5432 postgres / pgvector / timescaledb / crate, 3306 mysql / mariadb, 6379 redis /
  redispersistent / valkey, 9042 cassandra / scylladb.
- **Other port clashes**: 8080 ravendb / rethinkdb, 8000 dynamodb / surrealdb / supabase,
  9000 clickhouse / rustfs.
- **postgres, pgvector, timescaledb** mount `/var/lib/postgresql`, the layout of Postgres 18+
  images. With `--version 17` or older the data lands in an anonymous volume, because those
  images use `/var/lib/postgresql/data`.
- **couchbase** needs a one-time cluster setup in the web UI (`sda open couchbase`) before `cbq`
  works. The Administrator password is chosen there.
- **influxdb** creates user `admin`, org `sda` and bucket `default` on the first start only.
  To change the password later, recreate it with `--volumes`.
- **dagu** creates user `admin` with the service password on the first start only. It mounts the
  Docker socket and runs as root for container steps. Set the schedule timezone with
  `sda up dagu -e SDA_DAGU_TZ=Europe/Prague`.
- **rustfs** (S3) uses access key `admin` and the service password as secret key.
- **redpanda** advertises `localhost:19092` to the host and `redpanda:9092` to containers on the
  shared network.
- **adminer** reaches every SQL service on the shared network: use the service name
  (`postgres`, `mysql`, ...) as the server.
- **portainer** is published over plain HTTP on http://localhost:9080 (container port 9000).
- **supabase** is upstream's self-hosted stack (`supabase/docker`) with sda's ports and named
  volumes. Studio and the APIs are on http://localhost:8000 (sign in with `DASHBOARD_USERNAME` /
  `DASHBOARD_PASSWORD` from the service's `.env`); Postgres is reached through the Supavisor
  pooler on 54322 (session) and 6543 (transaction), `sda url supabase db`. Its secrets are
  upstream's public sample values: change them in `.env` (`sda config path supabase` shows the
  folder) before showing the stack to anyone. `ANON_KEY` and `SERVICE_ROLE_KEY` are the stack's
  own API keys (JWTs signed with `JWT_SECRET`, checked only by its containers); the sample ones
  expire on 2027-01-09, after which API calls with them return "JWT expired". sda's `--password` does not apply to it.

## Development

See [AGENTS.md](AGENTS.md) for the code map.

```bash
task build              # publish/sda(.exe)
task test               # unit tests (no Docker needed)
task test-integration   # tests against a real Docker
task docs               # CLI reference into docs/ and the catalog table above
```
