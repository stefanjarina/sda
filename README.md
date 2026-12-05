# sda (Simple Docker Apps)

A cli application for simply creating various servers or apps in a docker containers

This tool is not really meant to be robust, but rather a quick way to get a server up and running in a docker with
already set up volumes and ports as well as sitting in the same network as other services.

It is meant only for development purposes as it does not provide any security or performance optimizations needed for use in production.

It replaces for me a workflow of going to docker hub, finding an image, reading the docs, and running it via `docker run` every time I need it.
Instead I add it to config file and it is ready to go wherever I need it.

I provide a hefty list of already supported servers, but you can easily add your own by editing the `sda.yaml` file
in `$HOME/.config/sda` directory.

## Disclaimers

**This is PoC, a rewrite of a [powershell module](https://github.com/stefanjarina/SimpleDockerApps) I've used for a long time**
**The API might still be changing**

**This is also project written while learning language and because I use it often
when I need some dirty server in docker**

The config file (`~/.config/sda/sda.yaml`) stores `defaultPassword` and any
`customPassword` values. New installs write that directory as `0700` and
the file as `0600`. Passwords are also passed through to Docker as `docker create
--env …=…` and `docker exec` arguments, so they are visible in the process
table and in `docker inspect` output. That is acceptable for a local
development tool and is not a secret-storage mechanism.

## Requirements

`sda` is a thin wrapper around the Docker CLI - it shells out to `docker` rather than talking
to the daemon directly, so you need:

- [Docker CLI](https://docs.docker.com/get-docker/) ≥ 23.0, available on `PATH`
- The Docker Compose v2 plugin (`docker compose`), for compose-based services

## Installation

- Download linux or windows binary from [Releases](https://github.com/stefanjarina/sda/releases/latest)

- Using Golang

```powershell
go install github.com/stefanjarina/sda@latest
```

## Usage

```bash
# list all running services
sda list   # -or- sda list -r
# list all available services
sda list -a
# list all stopped services
sda list -s
# list all created services (running + stopped)
sda list -c

# Create a new service with defaults
sda create mssql
# Create a new service with custom password
sda create mssql -p mypassword
# Create a new service with custom password and do not start it immediately
sda create mssql -p mypassword --no-start
# Recreate a service with a freshly pulled image (volumes are kept)
sda create mssql --recreate --pull

# Pull the latest image and recreate the service only if it changed
sda update mssql

# Start a service
sda start mssql

# Stop a service
sda stop mssql

# Restart a service (or all running ones)
sda restart mssql
sda restart --running

# Remove a service
sda remove mssql
# Remove a service and all volumes
sda remove mssql --volumes

# Show service info
sda show mssql
# Show service info in json
sda show mssql --json

# Config file: show its path, edit it, check it for errors
sda config path
sda config edit
sda config validate
# After upgrading sda: see what changed in the built-in defaults, then add new
# default services (your own services and edits are kept, a .bak is written)
sda config diff
sda config reset
# Restore one service to its built-in definition
sda config reset postgres

# Connect to a service (if supported)
sda connect mssql
# Connect to a service with custom password
sda connect mssql -p mypassword
# Open in browser (if supported)
sda connect ravendb --web

# Run a one-off command inside a running service (exits with its exit code)
sda exec postgres -- psql -U postgres -c '\l'
# Pipe input in (a TTY is only allocated when attached to a terminal)
sda exec postgres -- psql -U postgres < dump.sql
# Print the connection string (DSN / URL) of a created service
sda url postgres
# ...e.g. straight into an env var
export DATABASE_URL=$(sda url postgres)
```

`sda create` and `sda show` print the same connection string. It comes from the service's
`connectionString` template in `sda.yaml`, which can use `{{.PASSWORD}}`, `{{.HOST}}`,
`{{.PORT}}` (first mapped port), `{{port 5432}}` (host port for container port 5432) and
`{{.NAME}}` (container name):

```yaml
  - name: postgres
    connectionString: 'postgresql://postgres:{{.PASSWORD}}@{{.HOST}}:{{port 5432}}/postgres'
```

Existing configs pick up the new default templates with `sda config reset <service>` (or
add the line yourself; `sda config diff` shows what differs).

## Supported Services

### Relational (SQL)

| name | Description | Website | Image |
|------|-------------|---------|-------|
| mssql | Microsoft SQL Server (Developer edition) | [MS SQL](https://www.microsoft.com/en-us/sql-server) | [Docker HUB](https://hub.docker.com/r/microsoft/mssql-server) |
| postgres | SQL database | [PostgreSQL](https://www.postgresql.org/) | [Docker HUB](https://hub.docker.com/_/postgres) |
| pgvector | PostgreSQL with vector similarity search | [pgvector](https://github.com/pgvector/pgvector) | [Docker HUB](https://hub.docker.com/r/pgvector/pgvector) |
| timescaledb | PostgreSQL with time-series extension | [TimescaleDB](https://www.timescale.com/) | [Docker HUB](https://hub.docker.com/r/timescale/timescaledb) |
| mariadb | SQL database, MySQL fork | [MariaDB](https://mariadb.org/) | [Docker HUB](https://hub.docker.com/_/mariadb) |
| mysql | SQL database | [MySQL](https://www.mysql.com/) | [Docker HUB](https://hub.docker.com/_/mysql) |
| firebird | SQL database | [Firebird](https://firebirdsql.org/) | [Docker HUB](https://hub.docker.com/r/firebirdsql/firebird) |
| cockroachdb | Distributed SQL database, PostgreSQL wire protocol | [CockroachDB](https://www.cockroachlabs.com/) | [Docker HUB](https://hub.docker.com/r/cockroachdb/cockroach) |
| crate | Distributed SQL database for search and analytics | [CrateDB](https://cratedb.com/) | [Docker HUB](https://hub.docker.com/_/crate) |

### Analytics / time-series

| name | Description | Website | Image |
|------|-------------|---------|-------|
| clickhouse | Column-oriented analytics database | [ClickHouse](https://clickhouse.com/) | [Docker HUB](https://hub.docker.com/r/clickhouse/clickhouse-server) |
| trino | Distributed SQL query engine | [Trino](https://trino.io/) | [Docker HUB](https://hub.docker.com/r/trinodb/trino) |
| influxdb | Time-series database | [InfluxDB 2](https://www.influxdata.com/) | [Docker HUB](https://hub.docker.com/_/influxdb) |

### Document / multi-model (NoSQL)

| name | Description | Website | Image |
|------|-------------|---------|-------|
| mongodb | Document database | [MongoDB](https://www.mongodb.com/) | [Docker HUB](https://hub.docker.com/_/mongo) |
| ravendb | Document database | [RavenDB](https://ravendb.net/) | [Docker HUB](https://hub.docker.com/r/ravendb/ravendb) |
| couchbase | Document database with key-value cache | [Couchbase](https://www.couchbase.com/) | [Docker HUB](https://hub.docker.com/_/couchbase) |
| rethinkdb | Realtime document database | [RethinkDB](https://rethinkdb.com/) | [Docker HUB](https://hub.docker.com/_/rethinkdb) |
| surrealdb | Multi-model database (in-memory) | [SurrealDB](https://surrealdb.com/) | [Docker HUB](https://hub.docker.com/r/surrealdb/surrealdb) |
| dynamodb | Local AWS DynamoDB emulator | [DynamoDB Local](https://aws.amazon.com/dynamodb/) | [Docker HUB](https://hub.docker.com/r/amazon/dynamodb-local) |

### Wide-column

| name | Description | Website | Image |
|------|-------------|---------|-------|
| cassandra | Wide-column NoSQL database | [Cassandra](https://cassandra.apache.org/) | [Docker HUB](https://hub.docker.com/_/cassandra) |
| scylladb | Cassandra-compatible wide-column database | [ScyllaDB](https://www.scylladb.com/) | [Docker HUB](https://hub.docker.com/r/scylladb/scylla) |
| aerospike | Key-value / wide-column NoSQL database | [Aerospike](https://aerospike.com/) | [Docker HUB](https://hub.docker.com/r/aerospike/aerospike-server) |

### Graph

| name | Description | Website | Image |
|------|-------------|---------|-------|
| neo4j | Graph database (Cypher) | [Neo4j](https://neo4j.com/) | [Docker HUB](https://hub.docker.com/_/neo4j) |
| arangodb | Graph, document and key-value database | [ArangoDB](https://arangodb.com/) | [Docker HUB](https://hub.docker.com/_/arangodb) |

### Caches / key-value

| name | Description | Website | Image |
|------|-------------|---------|-------|
| redis | In-memory key-value store (no persistence) | [Redis](https://redis.io/) | [Docker HUB](https://hub.docker.com/_/redis) |
| redispersistent | Key-value store persisted to a volume | [Redis (AOF persistence)](https://redis.io/) | [Docker HUB](https://hub.docker.com/_/redis) |
| valkey | Open-source Redis fork, in-memory key-value store | [Valkey](https://valkey.io/) | [Docker HUB](https://hub.docker.com/r/valkey/valkey) |
| memcached | In-memory cache | [Memcached](https://memcached.org/) | [Docker HUB](https://hub.docker.com/_/memcached) |
| etcd | Distributed key-value store | [etcd](https://etcd.io/) | [GCR (see releases)](https://github.com/etcd-io/etcd/releases) |

### Messaging / streaming

| name | Description | Website | Image |
|------|-------------|---------|-------|
| redpanda | Kafka-compatible event streaming | [Redpanda](https://www.redpanda.com/) | [Docker HUB](https://hub.docker.com/r/redpandadata/redpanda) |
| rabbitmq | Message broker (AMQP) with management UI | [RabbitMQ](https://www.rabbitmq.com/) | [Docker HUB](https://hub.docker.com/_/rabbitmq) |
| nats | Messaging system with JetStream | [NATS](https://nats.io/) | [Docker HUB](https://hub.docker.com/_/nats) |

### Object storage

| name | Description | Website | Image |
|------|-------------|---------|-------|
| rustfs | S3-compatible object storage | [RustFS](https://rustfs.com/) | [Docker HUB](https://hub.docker.com/r/rustfs/rustfs) |

### Search / vector

| name | Description | Website | Image |
|------|-------------|---------|-------|
| elasticsearch | Full-text search engine | [Elasticsearch](https://www.elastic.co/elasticsearch) | [Docker HUB](https://hub.docker.com/_/elasticsearch) |
| solr | Full-text search engine | [Solr](https://solr.apache.org/) | [Docker HUB](https://hub.docker.com/_/solr) |
| meilisearch | Instant search engine | [Meilisearch](https://www.meilisearch.com/) | [Docker HUB](https://hub.docker.com/r/getmeili/meilisearch) |
| qdrant | Vector database | [Qdrant](https://qdrant.tech/) | [Docker HUB](https://hub.docker.com/r/qdrant/qdrant) |

### Dev utilities

| name | Description | Website | Image |
|------|-------------|---------|-------|
| adminer | Web admin UI for SQL databases | [Adminer](https://www.adminer.org/) | [Docker HUB](https://hub.docker.com/_/adminer) |
| mailpit | SMTP test server with web inbox | [Mailpit](https://mailpit.axllent.org/) | [Docker HUB](https://hub.docker.com/r/axllent/mailpit) |
| keycloak | Identity provider (OIDC, SAML) | [Keycloak](https://www.keycloak.org/) | [Quay](https://quay.io/repository/keycloak/keycloak) |
| portainer | Web UI for managing Docker | [Portainer CE](https://www.portainer.io/) | [Docker HUB](https://hub.docker.com/r/portainer/portainer-ce) |
### Notes

- **Drop-in alternatives share a host port** on purpose, so an app's connection string does not change.
  Run one at a time: 5432 postgres / pgvector / timescaledb / crate, 3306 mysql / mariadb,
  6379 redis / redispersistent / valkey, 9042 cassandra / scylladb.
- **Other port clashes** (move one with `--port` if you run both): 8080 ravendb / rethinkdb,
  8000 dynamodb / surrealdb, 9000 clickhouse / rustfs.
- **postgres, pgvector, timescaledb** mount `/var/lib/postgresql`, the layout of Postgres 18+ images.
  With `--version 17` or older the data lands in an anonymous volume, because those images use
  `/var/lib/postgresql/data`.
- **couchbase** needs a one-time cluster setup in the web UI (`sda connect couchbase --web`,
  http://localhost:8091) before `cbq` works. The Administrator password is chosen there.
- **influxdb** creates user `admin`, org `sda` and bucket `default` on the first start only.
  To change the password later, recreate it with `--volumes`.
- **rustfs** (S3) uses access key `admin` and the service password as secret key.
- **redpanda** advertises `localhost:19092` to the host and `sda-redpanda:9092` to containers on the
  sda network. If you change `prefix`, update `--advertise-kafka-addr` in your config.
- **adminer** reaches every SQL service on the sda network: use the container name
  (`sda-postgres`, `sda-mysql`, ...) as the server.
- **portainer** is published over plain HTTP on http://localhost:9080 (container port 9000). Its
  self-signed HTTPS port 9443 is not published.

## TODO

- [ ] Improve installation instructions
  - [ ] create windows installer
  - [ ] investigate scoop, chocolatey, winget
  - [ ] create deb + rpm packages
  - [ ] investigate snap
  - [ ] investigate AUR

