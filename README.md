# ⚓ Rıhtım

[![Build](https://github.com/chtcngz/rihtim/actions/workflows/build.yml/badge.svg)](https://github.com/chtcngz/rihtim/actions/workflows/build.yml)
[![Release](https://img.shields.io/github/v/release/chtcngz/rihtim)](https://github.com/chtcngz/rihtim/releases/latest)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**A local workspace manager for Docker Compose projects — available as both a desktop app and a CLI.**

Point Rıhtım at any Docker Compose project and it spins up a self-contained workspace behind a Traefik gateway. When you start a service from your IDE, Rıhtım automatically routes traffic to your local process and stops the Docker container so they never collide. Export any workspace as a portable `.zip` bundle or a standalone Compose project.

---

## Features

- **NATS Studio** — Open **Extensions → NATS Studio** to inspect NATS and JetStream directly from the desktop app. Browse messages, consumers, KV history and objects, inspect the connected node, and opt into confirmed changes. See the [NATS Studio guide](docs/guide.md#nats-studio).

- **Native Docker Compose** — No conversion or proprietary format. Your Compose files remain the single source of truth (`include`, `extends`, anchors, `env_file`, `.env`, and profiles work identically to `docker compose up -d`).
- **Automatic IDE Switching** — Start a service locally in your IDE and Traefik routes requests to it within seconds while stopping the duplicate container (preventing Kafka consumer group or worker conflicts).
- **Full Docker Engine UI** — Monitor CPU/memory/disk usage, inspect containers, stream merged project logs, browse/edit container filesystems, open container terminals, run containers, search Docker Hub and private registries (Nexus, Harbor), push images, review builds, and manage Docker settings — all in one app.
- **Useful Without a Workspace** — Whatever already runs in Docker is listed by Compose project, each container with its page (logs, terminal, environment, ports), a `Ctrl+K` search that also does things (`web stop`), and one click to turn a running project into a workspace. See [the guide](docs/guide.md#without-a-workspace).
- **Local `.localhost` Domains** — Every running HTTP container automatically gets `<service>.<project>.localhost` via a built-in proxy without touching your `hosts` file.
- **Isolated & Derived Workspaces** — Import projects as safe copies (leaving your source repo untouched), derive variants with different database images or profiles, and run multiple workspaces side by side.
- **Built-in Extensions** — One-click **AKHQ** (Kafka UI) and **RedisInsight** (Redis UI) that auto-discover brokers/databases in your active workspace and follow workspace switches.
- **Service Explorers** — Open a running PostgreSQL or Redis in [datacc](https://hub.docker.com/r/getccapps/datacc), or a Kafka in Rıhtım Kafka (its own browser of topics, messages and consumer groups, built in), in a panel inside Rıhtım, from the workspace's service page: signed in automatically (Kafka SASL PLAIN/SCRAM too, with a login form when no password is found), works offline (both come inside Rıhtım), updates datacc on its own like a plugin, to the newest or to a version you choose, from the registry you `docker login`'d to (Nexus, Harbor…) or from a file, behind a loopback-only, token-checked proxy.
- **Portable Export** — Package a workspace into a secret-free `.zip` bundle for teammates, or export a standalone Compose project that runs without Rıhtım.

---

## Install

Download prebuilt binaries (`rihtim` + `rihtim-desktop`) for **Windows**, **macOS**, and **Linux** from [GitHub Releases](https://github.com/chtcngz/rihtim/releases/latest). The macOS file may be added to a new release a little later than the others.

Or install the CLI directly with Go 1.26+:

```bash
go install github.com/chtcngz/rihtim/cmd/rihtim@latest
```

**Requirements:** Docker with **Docker Compose ≥ 2.27**. On Linux, `rihtim-desktop` requires WebKitGTK 4.1 (`libgtk-3`, `libwebkit2gtk-4.1`).

---

## Quick Start

```bash
# Create a workspace from an existing Compose project
rihtim import ~/projects/golge-stack

# Start everything in Docker behind Traefik
rihtim -C golge-stack up

# Export as a portable zip bundle (secrets stripped)
rihtim -C golge-stack export zip golge.zip

# Import on another machine
rihtim import golge.zip
```

In the desktop app (`rihtim-desktop`), click **Workspaces → ＋ New workspace…** to import a folder, Compose file, `.zip` bundle, or derive a variant from an existing workspace.

---

## How It Works

1. **Compose stays in charge:** Rıhtım reads your project via `docker compose config` and runs `docker compose -f <your files> -f .rihtim/generated/override.yaml up -d`. The generated override holds only additions (disabled services, gateway config, `switch` container, env overrides, and branch builds).
2. **Non-destructive by default:** Importing copies your project into `Documents\Rihtim\<name>` (excluding `.git`, `node_modules`, etc.) so edits in Rıhtım never touch your original folder. Use `--link` (or **Open a ready project** in the app) for a project you already run with `docker compose up -d`: it is used from its own folder, nothing is copied or added there, its containers go on, and your edits go to its files. Use `--in-place` (or **This folder itself** in the app) if you want `rihtim.yaml` right next to your Compose file.
3. **Gateway & IDE switch:** If your project already has a `traefik` service, Rıhtım reuses it (keeping its entrypoints, mounts, dynamic files, and labels); otherwise it adds one. A lightweight `switch` container polls your `local_port` every 2 seconds and updates Traefik routes live with zero restarts. While a switched service runs in your IDE, the other containers still reach it by its name.

For deeper details on the desktop UI, Docker Engine view, extensions, tray behavior, local domains, Traefik internals, and migrating legacy workspaces, see the **[Detailed Guide](docs/guide.md)**.

---

## Configuration (`rihtim.yaml`)

Because services live in your Compose files, `rihtim.yaml` stays minimal and only holds settings that have no Compose equivalent:

```yaml
project: golge-stack
compose:
  files: [docker-compose.yml]       # docker compose -f ... (empty = default file)
  env_files: []                     # docker compose --env-file ... (empty = .env)
gateway:
  service: traefik                  # auto-detected by default; "none" uses Rıhtım's own gateway
  port: 80                          # default: port published to :80 on the traefik service
  dashboard_port: 8089
services:
  api:
    local_port: 8081                # port listened on when running in your IDE
    switch: true                    # stop the Docker container while running locally
    host_env: {DB_HOST: localhost}  # env vars exported via `rihtim env api`
  train-service:
    route: /api/train               # defaults to the service's Traefik PathPrefix router
    strip_prefix: false
    router: {entrypoints: [websecure], tls: true, middlewares: [simple-chain@file]}
  backoffice:
    enabled: false                  # excluded from stack until enabled in the app/CLI
    group: tools
    build: {repo: ../backoffice, context: app, ref: develop}
```

- **Profiles:** Standard Compose `profiles` are toggled from the sidebar or via `rihtim profile on|off <profile>` (a service's own enable/disable toggle takes precedence; `COMPOSE_PROFILES` is ignored).
- **Groups:** Automatically inferred from Compose files (`core` for the main file, filename for included files).
- **Variable expansion:** Supports `${VAR}`, `${VAR:-default}`, and `$$` (resolved from environment, then `.env`).

---

## Export

| Command | Output |
|---|---|
| `rihtim export zip <file.zip> [--with-env]` | Portable bundle with all workspace files. `.env` is excluded by default and replaced with an empty `.env.example` (`.rihtim/`, `.git`, `node_modules`, `target` excluded). Open anywhere with `rihtim import <file.zip>`. |
| `rihtim export compose <folder>` | Standalone Compose project (`rihtim-compose.yaml` with relative paths, gateway config, switch, and files) that runs with plain `docker compose -f rihtim-compose.yaml up -d` — no Rıhtım required. |

---

## CLI Reference

| Command | Description |
|---|---|
| `rihtim import <path\|zip>` | Import a Compose project or `.zip` bundle into a workspace (`--link`, `--in-place`, `--dry-run`, `--json`) |
| `rihtim export zip\|compose <target>` | Export workspace as a `.zip` bundle or standalone Compose project |
| `rihtim workspaces [home <folder>]` | List workspaces or configure the workspaces directory |
| `rihtim up [service...]` / `down` / `reset [-y]` | Start / stop (keeps data) / stop and wipe volumes |
| `rihtim status [--json]` | Show running state and routing targets |
| `rihtim start\|stop\|restart <service>` | Control an individual service |
| `rihtim watch [service...]` | Carry source changes into the containers (`develop.watch`) |
| `rihtim update [service...] [--ref <ref>]` / `build` | Rebuild repo services or pull updated images |
| `rihtim ref <service> [<ref> \| --reset]` / `branches <service>` | Switch or list Git branches for repo-built services |
| `rihtim enable\|disable <service>` | Include or exclude a service from the stack |
| `rihtim profiles` / `profile on\|off <profile>` | List or toggle Compose profiles |
| `rihtim local\|docker <service>` | Keep container stopped for local startup debugging / hand back to Docker |
| `rihtim env <service> [--intellij]` | Print environment variables for running in an IDE |
| `rihtim logs [-n N] [--no-follow] [service...]` | Stream service or `switch` logs |
| `rihtim trace <url or path>` | Trace a request through Traefik routes and middlewares |
| `rihtim traefik` | Print gateway routers, middlewares, certificates, and live Traefik state as JSON |
| `rihtim yaml <service> [--compose]` / `files <service>` | Inspect a service's YAML (`--compose` for merged output) or mounted/env files |
| `rihtim check` / `generate` | Validate configuration / write override and gateway configs |
| `rihtim migrate [-f <file>]... [--dry-run]` | Migrate a legacy `rihtim.yaml`-defined workspace to native Compose mode |

---

## Examples

- [`examples/compose-sample`](examples/compose-sample) — Multi-file Compose project with Traefik, `envs/`, `imports/`, and `ymls/` (`include` and `extends`). Try `rihtim import examples/compose-sample --dry-run`.
- [`examples/event-platform`](examples/event-platform) — 19-service Compose project behind Traefik: Kafka (+ Kafka UI), Redis, MinIO, Keycloak on Postgres, and workers that never stop writing logs (Kafka producers/consumers, Redis pub/sub, MinIO uploads, a log generator). Public images only, nothing to build: `rihtim -C examples/event-platform up`.
- [`examples/data-playground`](examples/data-playground) — PostgreSQL, Redis and Kafka that come full of data (60,000 orders, thousands of keys of every type, 60,000 messages and a lagging consumer group), to try datacc and the Kafka screen on: `rihtim -C examples/data-playground up`.
- [`examples/spring-vue`](examples/spring-vue) — Two Spring Boot services that call each other, a Vue UI, PostgreSQL and Kafka behind Traefik, with no service port open: to try the IDE switch on. See its [README](examples/spring-vue/README.md).
- [`examples/microservices`](examples/microservices) — Standalone `rihtim.yaml` example with repo-built services, IDE switching, Kafka/Postgres, and optional services.

---

## Building from Source

Requires **Go 1.26** (or the `golang:1.26` Docker image).

```bash
git clone https://github.com/chtcngz/rihtim.git
cd rihtim

# Build CLI
go build -o bin/rihtim ./cmd/rihtim

# Build Desktop App
go run ./tools/kafkaimage   # Rıhtım Kafka's image, which the desktop app carries inside
go run ./tools/dataccimage  # datacc's newest image, inside as well (needs internet; without it datacc is downloaded when needed)
go build -tags desktop,production -ldflags "-H windowsgui" -o bin/rihtim-desktop.exe ./cmd/rihtim-desktop  # Windows
go build -tags desktop,production,webkit2_41 -o bin/rihtim-desktop ./cmd/rihtim-desktop                      # Linux
CGO_LDFLAGS="-framework UniformTypeIdentifiers" go build -tags desktop,production -o bin/rihtim-desktop ./cmd/rihtim-desktop  # macOS
```

To run the tests, see [CONTRIBUTING.md](CONTRIBUTING.md#tests).

For Windows icons/manifest, run `go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --out rsrc` inside `cmd/rihtim-desktop`.

The app icon (the title bar's anchor) is drawn by [`cmd/rihtim-desktop/icons/make.py`](cmd/rihtim-desktop/icons/make.py): it writes the SVG sources, `winres/icon.ico` (Windows), `winres/icon.png` (Linux window), `winres/icon-tray.png` (the tray, painted in the state's color), `icons/icon.icns` (macOS) and `icons/png/` (Linux sizes). On macOS the release puts the desktop app in `Rihtim.app` with that icon.

---

## Contributing & License

Contributions are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

Licensed under the [MIT License](LICENSE).
