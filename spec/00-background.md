# 00 — Background

Why sda v2 exists and where it sits among similar tools. Carried over from the ideation document
(`compose_only_tool_rewrite_idea.md`, removed once this spec was written). The design itself is in
[README.md](README.md) and the numbered documents; this file holds the reasoning and research
behind it.

## Motivation

Currently, `sda` maintains two parallel execution paths:

1. **Standalone Docker containers** — defined in a single 1,000+ line `sda.yaml`, translated into `docker create`/`start`/`stop`/`rm`/`logs`/`exec` invocations.
2. **Docker Compose stacks** — external `docker-compose.yml` files managed via `docker compose`, with reduced feature support (`connect`, `exec`, `show`, `list` ports/versions, and CLI overrides are limited or unsupported).

Rewriting `sda` to **always use Docker Compose** with a **folder of Compose files** as the default configuration would:

- **Simplify the codebase** by removing the dual Docker/Compose branching and all custom `docker create` argument building.
- **Unlock complex, multi-container default services** that cannot realistically be modeled as a single `docker run` (e.g., Supabase, Appwrite, LocalStack, Kafka + UI, Grafana + Loki + Prometheus, etc.), including companion config files, init scripts, healthchecks, and `depends_on`.
- **Make customization idiomatic** — users edit standard `compose.yaml` / `.env` / `compose.override.yaml` files rather than learning an `sda`-specific YAML schema.

## Tool niche

- **Main benefit** of this tool is the predefined services and applications that ship with the tool. They will be kept up to date and the catalog will grow over time.
- **Primary audience:** me. `sda` is written first and foremost as a personal tool; anyone else finding it useful is a bonus, not a design driver.
- **Hard requirement: a single `sda` executable.** One binary that owns the catalog, the lifecycle and the UX. I do not want to shuffle between folders of compose files and Makefiles by hand.

Local-only, no security enforcement and no complexity like HTTPS or certificates. No service building, always only Docker Compose (maybe Kubernetes/Helm in the future).

### Landscape (researched 2026-12)

Self-hosting platforms (Coolify, Dokploy, CapRover, Dokku, Yacht, Easypanel, YunoHost) are **not** real competitors: they target servers, are production/security driven and much more complex. The tools that actually overlap with `sda`:

| Category                                    | Tools                                                                                                                 | Relation to `sda`                                                                                                                                                                                                                                                                                       |
| :------------------------------------------ | :-------------------------------------------------------------------------------------------------------------------- | :------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **Docker catalog CLIs**                     | [Takeout](https://github.com/tighten/takeout) (Tighten), [spinme](https://github.com/tchaudhry91/spinme), [spinctl](https://github.com/ervivekumrao/SpinDB) | Closest to today's `sda`. Takeout: `takeout enable mysql`, one `docker run` per service, shared `takeout` network, maintained (v3.2.1, Jan 2026). But PHP/Composer install, no native Windows, single containers only, no connection strings / connect / exec / JSON. spinme (Go) looks abandoned. |
| **Compose catalog CLI, single domain**      | [Harbor](https://github.com/av/harbor) (LLM stacks only)                                                              | **Closest in spirit to v2 (CLI UX inspiration).** Compose-only, local-only, hundreds of services, `harbor up <svc>`, `harbor open`, `harbor ls`, `harbor eject` — but only for the LLM ecosystem. Its layout (flat `services/compose.<svc>.yml` + `compose.x.<a>.<b>.yml` cross-wiring files) is **not** adopted (D8 in the [decision log](README.md#decision-log): one folder per stack). |
| **Native installers (no Docker)**           | [SpinDB/Layerbase](https://github.com/robertjbass/spindb), DBngin (macOS), ServBay (paid), Laravel Herd Pro, Laragon (Windows), Devbox / devenv services (Nix + process-compose) | Same "Postgres in one command" promise, but host binaries. Lighter on RAM, but the catalog is mostly databases and cannot model multi-container stacks (Supabase, Kafka + UI, ...).                                                                                                                       |
| **Per-project dependency declarations**     | [getsentry/devservices](https://github.com/getsentry/devservices), DDEV add-ons, Lando, Laravel Sail, Testcontainers, Spring Boot / Quarkus Dev Services, .NET Aspire | Each repo declares its own deps. `sda` is the opposite model: a global, shared catalog of services available to every project.                                                                                                                                                                       |
| **Folders of compose files / Makefiles**    | [local-docker-stacks](https://github.com/wawanwidiantara/local-docker-stacks), [docker-catalog](https://github.com/lloliveiradev/docker-catalog) | Validate the demand, but **not enough**: no single executable, no unified UX, you manage the files yourself.                                                                                                                                                                                        |

### What makes `sda` different

Nothing found combines all of:

1. **Single Go binary**, native on Windows, macOS and Linux.
2. **General-purpose catalog** including multi-container stacks — not just databases (Takeout, DBngin) and not just LLMs (Harbor).
3. **Developer ergonomics around the catalog:** `url` / connection strings (`$(sda url postgres)`), `connect` / `exec`, `--json` everywhere, `config validate|diff|reset`, and `eject` to get the full plain compose file out.

### Ideas worth borrowing

- **Harbor:** the CLI UX only — `ls` / `open` / `eject`.
- **Coolify:** the user-written compose stays small and simple; the tool enhances it (network, labels, project name, port overrides) and lets you inspect the full resolved version (→ `sda eject`).

### Why the catalog is never fetched from the web

**No fetching from the web.** The catalog is embedded in the binary and updated only by releasing a new `sda`. Rejected: shipping catalog updates as Compose OCI artifacts (`docker compose -f oci://...`) — it would mean hosting a registry and taking responsibility for the security of remote content (cf. [CVE-2025-62725](https://www.enginyring.com/en/blog/cve-2025-62725-how-a-read-only-docker-compose-command-can-compromise-your-host)). Image pulls by Docker itself are of course still fine.

## Accepted assumptions

- **Breaking changes are fine:** `sda` is a pre-1.0 PoC / personal developer tool. No backwards-compatibility or automatic migration from v1 `sda.yaml` or legacy containers/volumes is required.
- **Hard dependency on `docker compose` (v2):** Acceptable as a baseline requirement; modern developer setups (Docker Desktop, Rancher Desktop, Colima, Docker Engine) include `docker compose` by default.
- **Converting all 40 default services:** Straightforward and mechanical — all required definitions already exist in `cmd/defaultConfig.yaml`.
- **Latency of `docker compose config`:** Slightly slower `up`/`validate` due to shelling out to `docker compose config` is acceptable.
