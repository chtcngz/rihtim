<p align="center">
  <img src="banner.png" alt="Rıhtım" width="100%">
</p>

# ⚓ Rıhtım

[![Build](https://github.com/chtcngz/rihtim/actions/workflows/build.yml/badge.svg)](https://github.com/chtcngz/rihtim/actions/workflows/build.yml)
[![Release](https://img.shields.io/github/v/release/chtcngz/rihtim)](https://github.com/chtcngz/rihtim/releases/latest)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

A workspace manager for your Docker Compose projects. Point Rıhtım at a Compose project and it creates a
**workspace**: all services run in Docker behind a single gateway (Traefik); when you start a service
you're working on from your IDE, requests automatically route to it while its Docker copy stops. You can
export a workspace as a zip to move it to another machine, or turn it into a plain Compose project that
runs without Rıhtım.

Two tools do the same job:

- **rihtim-desktop**: desktop application. Workspace list, import wizard, services, logs, environment
  variables and env files, builds, export; keeps running in the system tray when closed.
- **rihtim**: the CLI equivalent.

```bash
rihtim import ~/projects/golge-stack     # create a workspace from a Compose project (read via docker compose)
rihtim -C golge-stack up                 # everything in Docker, behind Traefik
rihtim -C golge-stack export zip golge.zip   # move to another machine
rihtim import golge.zip                  # ...and open it there
```

## Install

Download the prebuilt binaries (`rihtim` + `rihtim-desktop`) for **Windows**, **macOS**, or **Linux**
from [GitHub Releases](https://github.com/chtcngz/rihtim/releases/latest).

Or install the CLI directly with Go (1.26+):

```bash
go install github.com/chtcngz/rihtim/cmd/rihtim@latest
```

**Requirements:** Docker with Docker Compose ≥ 2.27. On Linux, `rihtim-desktop` requires WebKitGTK 4.1
(`libgtk-3`, `libwebkit2gtk-4.1`).

## Import: workspace from a Compose project

Run `rihtim import <folder | compose file | bundle.zip>` or click **Workspaces → ＋ New workspace…** in
the app.

Your project is **not converted**: the Compose files remain the single source of truth. Rıhtım lets
Docker Compose itself read the project via `docker compose config`, and runs it with
`docker compose -f <project files> -f .rihtim/generated/override.yaml up -d`. `rihtim.yaml` only names
the Compose files and holds a few settings that have no Compose equivalent. That means `include`,
`extends`, YAML anchors, `env_file`, `.env`, profiles, and relative paths all behave exactly as in
Docker Compose — opening a project in Rıhtım is identical to running `docker compose up -d`.

- **Compose files:** defaults to the main file (`compose.yaml`, `docker-compose.yml`, etc.); any files it
  pulls in via `include` or `extends` are read through it. If your project runs with
  `docker compose -f a.yml -f b.yml`, select them with `-f` (or from the table in the app).
- **Services:** all enabled by default; `--off <service>` (the checkbox in the app's service table)
  leaves a service out of the stack so you can enable it later. Services with `profiles` are in the stack
  whenever their profile is enabled.
- **Rıhtım's override** (`.rihtim/generated/override.yaml`) holds only additions: disabled services
  (`profiles: [rihtim-off]`), dropping `depends_on` references to disabled services, the gateway's static
  config and ports, the switch container, `host.docker.internal`, env vars overridden in the app, alternate
  image versions, and branch builds. Requires Docker Compose ≥ 2.27 (`!override`/`!reset`; versions
  2.24–2.26 misresolve `env_file` paths in included services and `extends`).
- `build:` → if the context is inside a Git repository, the working copy is built and you can pick a
  branch from the app (or `rihtim ref`); otherwise it's a plain build from the folder.
- **Traefik:** the project's `traefik` service (or the first service using a `traefik` image) becomes the
  gateway, keeping its own entrypoints, mounts, dynamic files, and labels while Rıhtım adds its static
  config and routes. If the project has no Traefik service, Rıhtım adds its own gateway. A plain
  `PathPrefix(`/x`)` router on a `:80`/`:443` entrypoint becomes a **route**: that service can be routed
  to your IDE.

Where it's written:

- **New workspace** (default): the project is copied into a new folder inside your workspaces directory
  (`Documents\Rihtim\<name>`; `<name>-2` if taken; or elsewhere with `--to <folder>`). Everything in the
  project is copied except `.git`, `node_modules`, `.idea`, `.gradle`, `.venv`, old `.rihtim/`, and
  `rihtim.yaml`. Every edit in the app goes to the copy — **the original project is untouched**. Because
  the copy has no `.git`, services whose build context is in a Git repo are built from that repo
  (`build.repo`).
- **In-place** (`--in-place`, **"This folder itself"** in the app): writes `rihtim.yaml` right next to
  the Compose file. From then on, edits in the app modify the project's own files.

`--dry-run` previews the `rihtim.yaml` that would be written; `--json` outputs the plan as JSON.

**On desktop, the first start preserves existing Docker volumes.** Workspaces sharing the same Compose
project name can reuse the same data. Choose a new project name for separate data. To intentionally wipe
data, use **Delete data…**.

On the CLI, the first start of a new workspace created with `rihtim import` may remove leftover project
volumes. Pass `--keep-volumes` when importing to keep them. An in-place re-import (`migrate`) preserves
existing data.

### Older workspaces: `rihtim migrate`

Earlier versions converted Compose files into `rihtim.yaml` on import (defining services directly inside
`rihtim.yaml`). Those workspaces continue to work as before; to switch them to reading the Compose files
directly, run `rihtim -C <workspace> migrate [-f <file>]... [--dry-run]` or click
**Older workspace: let docker compose read the project →** in the app sidebar. The workspace is re-imported
in place: the project name, disabled services, and build repo/branch settings are preserved, and the old
file is backed up as `rihtim.yaml.bak`. Settings that only existed in the old `rihtim.yaml` (manually
added env vars, volumes, etc.) are not carried over — add them to the Compose files if needed.

## A service in the app

Clicking a service opens these tabs:

| Tab | What's inside |
|---|---|
| Logs, Environment, Build/Image | Live logs (text filter, level filter, line timestamps; scroll up to load older lines), env vars (with which file each comes from), builds |
| **Files** | Like IntelliJ's project tree: all workspace files read by the service — the Compose file where it's defined, its `extends` base, `env_file`s, and bind mounts (`./imports/jasper/jasper.sh → /jasper.sh`, plus the contents of mounted folders). Expand/collapse folders and click any file to open it. Text files (yml, properties, sh, conf, sql, env, etc.) open in a syntax-highlighted editor with line numbers (Ctrl+S); files are saved in place and the container sees changes immediately. Binary files like zips can be swapped via **Replace…**. **＋** adds a new file into a mounted folder, as a new bind mount, or as a new env file (automatically added to the service's Compose file). Compose files are validated with `docker compose` before saving. Files outside the workspace are read-only |
| **YAML** | The service's section in its Compose file and its section in `rihtim.yaml`, editable separately (the rest of each file is untouched; the project is validated with `docker compose` before saving). Side-by-side with the final read-only view sent to `docker compose` (merged with Rıhtım's override) |

The gateway service (**traefik** in the sidebar) also has a **Traefik** tab: where each piece of config
comes from (static config, dynamic files, labels, routes, ports/mounts), Rıhtım's routes and where they
currently point, all live routers and entrypoints from the running Traefik instance (when a dashboard
port is configured), and **Apply** (recreates the gateway when static config changes).

One-shot services that exit with code 0 (such as `jasper-init`) show as **Completed**; when everything is
up, **Start all** is disabled.

CLI equivalents: `rihtim files <service>`, `rihtim yaml <service> [--compose]`, `rihtim traefik`.

## New workspace in the app

One button: **Workspaces → ＋ New workspace…**. It asks what to build from:

- **A folder:** if the folder (or a parent) contains `rihtim.yaml`, it's already a workspace and opens
  directly. Otherwise, the Compose project import screen opens.
- **A compose file or a bundle:** a single Compose file or a `.zip` bundle from another machine.
- **From `<open workspace>`:** see below.

On the import screen, the project name is the Compose project name used to name containers; give it a
different name if you want to run two instances of the same project. By default, the project is copied
into a new folder; choose **This folder itself** to turn the folder into a workspace in place.

## Deriving a workspace from another

You can derive a new workspace from the currently open one (the base): **＋ New workspace… → From `<name>`**.
Services, files, and gateway config belong to the base and are read from it every time (changes in the
base automatically appear in derived workspaces). The new workspace gets its own Compose project (its own
containers and volumes — i.e., its own data), its own profiles and environment (`.rihtim/state.json`),
and optional image version overrides. Its folder contains only a small `rihtim.yaml`:

```yaml
base: C:\work\shop
project: shop-pg17
images:
  postgres: postgis/postgis:17-3.5
```

A base workspace and its derived workspaces publish the same ports and cannot run at the same time.
Before starting, **Start all** lists any running containers holding those ports (regardless of which
project they belong to): **Stop those and start** stops them first and starts the workspace;
**Start anyway** starts the services whose ports are free.

## Switching workspaces

When you switch to another workspace while the current one is running, Rıhtım asks first: switching does
not stop the previous workspace — it keeps running in Docker (holding its ports and memory). If any
running containers (from any project) hold ports that the new workspace needs to publish, they are listed
as port conflicts. Options: **Stop … and switch** (stops the previous one with `compose stop` without
deleting containers, and optionally stops any other conflicting containers), **Switch, leave it running**,
or **Cancel**.

## Docker view

**Docker** in the bottom-left shows the entire Docker engine independently of workspaces, replacing the
need for Docker Desktop's UI:

- **Overview:** live CPU and memory (with a 3-minute history chart), container counts, network traffic,
  `docker system df` disk usage (images, containers, volumes, build cache) with reclaimable space for each
  and one-click cleanup, engine info, and top resource-consuming containers.
- **This computer:** host metrics — per-core CPU, memory and swap, network throughput, uptime, drive
  usage (including how much space Docker Desktop's disk image takes), and top memory-consuming processes.
- **Linux:** Docker Desktop is not required; plain Docker Engine is enough. Switch and Traefik discover
  the engine socket from `docker context` (including rootless setups). The partition holding the engine's
  data directory (e.g. `/var/lib/docker`) is also monitored for disk warnings. Services running in your IDE
  should listen on `0.0.0.0`.
- **Disk warnings:** when the system drive or the drive holding Docker's disk image is running low (under
  15% or 20 GB free), or when Docker has more than 10 GB reclaimable, a quiet notice appears in the
  sidebar on every screen; clicking it opens the relevant view. Thresholds (% and GB for warnings and
  errors) are configurable under **"⚙ Warnings"** (0 disables a check). Dismissing a warning with × hides
  it until it gets worse. The dot next to the Docker menu item always shows status: green ✓, amber, or red.
- **Containers:** every container, grouped by Compose project — start/stop/restart/pause/remove, clickable
  links for published ports, logs, and `inspect`. The project row starts, stops, restarts (like
  `compose restart`, including stopped ones), or removes all containers in the project after confirmation:
  just like `compose down`, even without a Compose file — containers are stopped, removed along with their
  anonymous volumes, and the project's networks are removed. Named volumes and images stay intact so
  `docker compose up` recreates the project cleanly. Removals are recorded in the audit log.
- **Logs:** a container's ≡ button opens its live log; the ≡ button on a project row merges all containers
  in that project into a single chronologically ordered stream (each line prefixed with a colored service
  name). Same controls as the service log view: Ctrl+F search filter (matches highlighted), level filter
  (all, info+, warnings & errors, errors only; stack trace lines inherit the level of their leading line),
  Docker timestamps, follow, word wrap, copy, save. In project logs, service chips toggle individual
  services on/off and double-clicking isolates one. If a container stops and restarts — or `compose up`
  recreates it — the log stream stays connected, inserting "stopped" and "started" markers and resuming
  where it left off. Loads the last 1,000, 5,000, or 20,000 lines on open.
- **Files:** a container's 📁 button opens its filesystem: folder tree on the left (name, size, modified
  time, permissions; sortable and filterable), breadcrumb path bar on top (click segments, Ctrl+L to type
  a path, Alt+↑ for parent directory). Files open on the right: text files open in a syntax-highlighted
  editor and save with Ctrl+S (preserving owner and permissions); binary files or files larger than 2 MB
  can be downloaded. Symlinks are followed, and symlinks to directories open as folders. You can also
  create new files or folders, upload files from your computer, download files or folders (folders as
  `.tar`), and delete items; writes, uploads, and deletions are recorded in the audit log. Each file shows
  where it lives: the container's writable layer (lost when the container is recreated), a volume, a host
  bind mount, or tmpfs. Files in stopped containers and distroless/shell-less images are read and written
  via the Engine archive API; only deletion requires a running container with a shell.
- **Local domains:** every running container that serves HTTP gets a `.localhost` hostname —
  `service.project.localhost` for Compose services (e.g. `http://api.shop.localhost:7080/`), and
  `container.localhost` for any container by its name. Browsers automatically resolve everything under
  `.localhost` to your machine, so the `hosts` file is never touched. A small built-in proxy in Rıhtım
  (listening only on `127.0.0.1`, default port 7080) forwards requests to the container's published port,
  preserving the `Host` header and WebSockets. When the Engine runs directly on this machine's Linux
  kernel (not Docker Desktop's VM, not rootless), even unpublished ports are reachable via the container's
  IP. When a container exposes multiple ports, the most web-like one is chosen (80, 8080, 3000…; never
  database ports), or you can pick one with the `rihtim.domain.port=8080` label; `rihtim.domain=shop` adds
  a `shop.localhost` alias. Hostnames are clickable on container rows and in Overview's **Quick Links**;
  `http://localhost:7080/` lists all of them. You can disable this or change the port in **Settings** (port
  80 gives the shortest URLs if your workspace gateway isn't using it).
- **Images:** total size, unique size, containers using each image; re-pull, remove, and prune dangling
  and unused images.
- **Volumes:** size, which containers use it, Compose project; prune unused volumes.
- **Networks:** connected containers; prune unused networks.
- **Terminal:** a real TTY inside the container (`bash` if available, otherwise `sh`) with tabbed sessions.
  Ctrl+Shift+C/V to copy/paste, right-click pastes from clipboard, selecting text copies automatically,
  Ctrl +/− changes font size, Ctrl+Tab switches sessions. Every service page also has a **Terminal** tab.
  The terminal connects directly to the Docker Engine API (named pipe on Windows, Unix socket elsewhere;
  respects `DOCKER_HOST` or the active `docker context`).
- **Settings:** mirrors Docker Desktop's settings window: start on login, open dashboard on startup,
  containerd image store, TCP 2375, Resource Saver, subnet, proxy, host networking, WSL integration,
  Kubernetes, notifications, usage statistics; WSL CPU/memory/swap (`.wslconfig`) and engine `daemon.json`.
  Start, stop, and restart Docker right from here.
  - Changes are batched and applied all at once with **Apply and restart…**: shows what will change and
    how many containers will stop, asks for confirmation, shuts down Docker, writes the config files,
    restarts Docker, and optionally restarts the previously running containers. Files are never written
    while Docker is running (Docker Desktop would overwrite them).
  - Changing CPU/memory/swap shuts down all of WSL (including other Linux distros); you're warned first.
  - Previous versions of modified files are backed up under `%APPDATA%\rihtim\docker-backups` (last 10
    changes).
  - Docker Desktop still needs to stay installed since it runs the engine. Actions that remain exclusive
    to Docker Desktop's window: signing in, moving the disk image, builders, installing Docker extensions,
    updates, and factory reset.
  - On Linux without Docker Desktop, only `daemon.json` and starting/stopping the service are shown.

## Extensions

The **Extensions** page in the sidebar installs shared services used across all workspaces. The first is
**AKHQ** (Kafka UI). Just click **Install**: its Compose file is bundled inside Rıhtım
(`internal/plugins/catalog/akhq/`), and it runs in the workspace-independent `rihtim-common` project at
`http://localhost:8085` (bound to `127.0.0.1` only). Its files live under `%APPDATA%\rihtim\common\`.

- **Kafka is discovered automatically.** Rıhtım looks in the open workspace's Compose project for a
  service running a Kafka image (apache, confluent, bitnami, redpanda) or defining
  `KAFKA_ADVERTISED_LISTENERS`. It picks the inter-container listener (`INTERNAL://kafka:29092`), not the
  host-facing `localhost:19092` (inside a container, `localhost` is the container itself), and attaches
  AKHQ to that service's Docker network.
- **If none is found, AKHQ doesn't start** and the card shows an address form. The address you enter
  belongs **only to that workspace**.
- **When you switch workspaces**, AKHQ disconnects from the old network, joins the new one, rewrites its
  config, and restarts (visible in Activity). If nothing changed, it doesn't restart.
- **Manually added brokers** (**Settings → Brokers added by hand**) persist across workspace switches.
  If you enter `localhost:9092`, it is passed to AKHQ as `host.docker.internal:9092`.
- When a workspace is stopped (Stop, Reset, Restart), AKHQ disconnects from its network first so Docker
  can remove the network cleanly, then reconnects when the workspace comes back up.

The second is **RedisInsight** (Redis UI, `http://localhost:5540`), which works the same way:

- **Redis is discovered automatically.** Every service in the open workspace using a `redis`,
  `redis-stack`, `valkey`, `keydb`, or `dragonfly` image is added as a database, connected via its service
  name and container port (`redis:6379`). Port is read from `--port`, and password from `--requirepass` or
  `REDIS_PASSWORD`.
- **Open** jumps straight into the workspace's database key browser — no license prompt or "add database"
  wizard (`RI_ACCEPT_TERMS_AND_CONDITIONS`).
- Rıhtım writes connections to `generated/databases.json` (`RI_PRE_SETUP_DATABASES_PATH`), which
  RedisInsight loads on every startup, pruning any removed entries. **When you switch workspaces**, the
  old workspace's databases disappear and the new one's appear. Manually added servers (Settings) and
  databases added inside RedisInsight's own UI are kept.
- If none is found, it doesn't start; host, user, password, database index, and TLS can be entered on the
  card and apply only to that workspace.

## System Tray

On Windows (and Linux desktops with a status area: KDE, Xfce, Cinnamon, GNOME with AppIndicator), Rıhtım
shows an icon in the notification area. Its status dot reflects state at a glance: blue when idle, green
when the workspace is running, amber when a container exited on its own, red when Docker isn't responding.
Hovering shows the same status as text.

- **Closing the window does not quit the app** — it minimizes to the tray so the watcher (crash
  notifications, bringing the stack back up after a Docker restart), auto-prune, scheduled backups, and
  crash webhooks keep running. Clicking the tray icon (or launching Rıhtım again) brings the window back.
  A notification explains this the first time you hide to tray.
- **Menu:** **Open Rıhtım**; open workspace status (`shop: 5 of 7 up, 1 stopped on its own`);
  **Start all** / **Stop all**; Docker status (with context name if not local); **Keep running when the
  window closes**; **Quit Rıhtım**. If other containers hold required ports when clicking **Start all**,
  the window opens and prompts just like in the app.
- To disable minimizing to tray, uncheck the menu item or **Keep in tray** in **Configuration**; closing
  the window will then quit immediately. SIGTERM / Ctrl+C always quits.
- While the window is hidden, service CPU/memory polling (`docker stats`) pauses and resumes when the
  window is shown again.
- macOS has no tray icon (the tray library overrides Wails's app delegate); closing the window quits. The
  same applies on Linux desktops without a status area.

## Appearance

The **◐** button at the bottom of the sidebar selects the theme and font size; preferences are saved on
this machine.

- **Theme:** dark (default), light, or **System** (follows your OS and updates live when it changes).
  Every screen, code editor syntax colors (IntelliJ Light in light mode), logs, and terminals switch
  together; already-open terminals pick up the new palette immediately. On Windows, the window title bar
  follows the theme as well and opens directly in the chosen theme with no flash of the opposite one.
- **Font size:** 12 to 16 px (default 13); UI text and code editor lines scale together. **Ctrl +**,
  **Ctrl −**, and **Ctrl 0** work everywhere; inside a terminal, they adjust the terminal's own font size.

## Export

| | |
|---|---|
| `rihtim export zip <file.zip> [--with-env]` | The workspace and every file it uses. `.env` is excluded (secrets) and replaced by a `.env.example` with empty values. `.rihtim/`, `.git`, `node_modules`, and `target` are excluded. On another machine, open with `rihtim import file.zip` (or **New workspace** in the app); use `--name` to install a second copy alongside an existing one. |
| `rihtim export compose <folder>` | A standalone Compose project that runs without Rıhtım: generated Compose file (`rihtim-compose.yaml` with relative paths), gateway config, switch, and workspace files. Run with `docker compose -f rihtim-compose.yaml up -d`. |

## Workspaces

New workspaces are created inside the **workspaces folder**. The default is `Documents\Rihtim` — wherever
Windows keeps your Documents folder (including OneDrive). To change it:

- in the app: **Workspaces → Change…**;
- in the CLI: `rihtim workspaces home <folder>` (`--default` to reset).

The `RIHTIM_WORKSPACES` environment variable overrides this setting. If the folder is in a cloud-synced
location like OneDrive, the app warns that mounted files should be kept "always available on this device".

Workspaces on the machine are tracked in the user config directory (`%APPDATA%\rihtim\workspaces.json`).
`rihtim workspaces` lists them, and `-C <name>` targets a workspace by name. Each workspace has its own
Compose project, gateway, state (`.rihtim/`), and env vars; multiple workspaces can run side by side as
long as their ports don't collide (`GATEWAY_PORT` etc. in `.env`).

## Gateway: Traefik

`gateway.kind`: `traefik` (default), `caddy` (legacy), or `none`.

- Rıhtım generates Traefik's static config (`.rihtim/generated/traefik/traefik.yml`): the project's own
  config + `gateway.static` + what Rıhtım needs (Docker provider, file provider for routes).
- Routes defined in `rihtim.yaml` are managed by the **switch** container: every 2 seconds it checks the
  service's port on your machine (`local_port`); if it's open, the route points to your host, otherwise
  to the container. Traefik watches the file so changes take effect immediately. The project's own dynamic
  config files are copied alongside it.
- For services with `switch: true`, the container is stopped while the local process is running (so they
  don't compete over Kafka consumer groups, outbox workers, etc.).
- If `dashboard_port` is set, the Traefik dashboard is available at `http://localhost:<port>/dashboard/`.
  Rıhtım adds its own entrypoint for this (`rihtim-api`, container port `:18080`, bound only to
  `127.0.0.1`) without touching the project's `api.insecure: false`. The Traefik tab reads live routers
  from here.
- If the project's Docker provider has no `constraints`, Rıhtım adds
  ``Label(`com.docker.compose.project`,`<project>`)`` so Traefik ignores containers from other Compose
  projects on your machine.
- A route's router can be configured with `router:`: entrypoints (e.g. `websecure`, required for projects
  without `:80`), TLS (`true`, or `certresolver` / `options`), and middlewares from the project's files
  (`simple-chain@file`). UI links reflect `https://` and the right port accordingly.

## `rihtim.yaml`

In a Compose project workspace, `rihtim.yaml` stays short — services live in the Compose files:

```yaml
project: golge-stack
compose:
  files: [docker-compose.yml]       # docker compose -f ...; empty means main file
  env_files: []                     # docker compose --env-file ...; empty means .env
gateway:
  service: traefik                  # gateway service (default: auto-detected); none: Rıhtım's own gateway
  port: 80                          # default: the port published to :80 on the traefik service
  dashboard_port: 8089
services:                           # only settings without a Compose equivalent
  api:
    local_port: 8081     # port listened on when running in IDE; gateway tries it first
    switch: true         # stops the container while running locally
    host_env: {DB_HOST: localhost}   # env vars for running in your IDE
  train-service:
    route: /api/train    # default: service's Traefik PathPrefix router; none: no route
    strip_prefix: false
    router: {entrypoints: [websecure], tls: true, middlewares: [simple-chain@file]}
  backoffice:
    enabled: false       # excluded from stack; can be enabled from the app
    group: tools
    build: {repo: ../backoffice, context: app, ref: develop}   # build from a Git branch
```

- **profiles**: defined in the Compose file with standard Compose semantics. Profile toggles in the
  sidebar (or `rihtim profile on train`) include/exclude services in that profile from the stack; enabling
  a profile doesn't automatically start its services — **Start all** (or the service's own **Start**)
  starts them. In a workspace with profiles, at least one profile is always active: the last one cannot be
  turned off, and if none are active the first one is enabled. A service's own enable/disable toggle takes
  precedence over profiles. `COMPOSE_PROFILES` is ignored — the app decides which services run.
- Opening a workspace never starts anything; changes made while the stack is stopped (profiles, disabling
  services, env vars) are only written to the generated override.
- Groups come from Compose files: services in the main file go into `core`, those in `ymls/train.yml` go
  into `train`.

Values expand just like in Compose: `${VAR}`, `${VAR:-default}`, `$$`. Variables are resolved from the
environment first, then `.env`.

Standalone `rihtim.yaml` files that define services directly (hand-written workspaces without Compose
files, like `examples/microservices`, and legacy imports) are also supported; in that format, `services`
accepts `image`, `build`, `env_files`, `env`, and `compose: {...}`. Legacy `devenv.yaml` workspaces are
supported too.

## Commands

| Command | What it does |
|---|---|
| `rihtim import ...` / `export ...` / `workspaces [home <folder>]` | See above |
| `rihtim migrate [-f <file>]... [--dry-run]` | Legacy workspace: switch from services in `rihtim.yaml` to reading Compose files |
| `rihtim up [service...]` / `down` / `reset [-y]` | Start / stop (keeps data) / stop and delete volumes |
| `rihtim status [--json]` | Show what is running and where |
| `rihtim start\|stop\|restart <service>` | Start, stop, or restart a service |
| `rihtim update [service...] [--ref <ref>]` / `build` | Rebuild (or pull if image-based) |
| `rihtim ref <service> [<ref> \| --reset]` / `branches <service>` | Manage branch for repo-built services |
| `rihtim enable\|disable <service>` | Include or exclude a service in the workspace |
| `rihtim profiles` / `profile on\|off <profile>` | Compose profiles: list active profiles and members / toggle on or off |
| `rihtim trace <url or path>` | Trace a request through routes and middlewares to see what path the service receives (`rihtim trace https://localhost/api/train/health`) |
| `rihtim traefik` | Gateway info as JSON: route routers, project middlewares and certs, live Traefik routers |
| `rihtim logs [-n N] [--no-follow] [service...]` | Stream logs (`switch` shows what was stopped and why, and where routes point) |
| `rihtim env <service> [--intellij]` | Print env vars for running in an IDE |
| `rihtim local\|docker <service>` | Keep container stopped (for startup debugging) / hand back to Docker |
| `rihtim check` / `generate` | Validate config / write override and gateway config |
| `rihtim yaml <service> [--compose]` / `files <service>` | Service's Compose and `rihtim.yaml` sections (`--compose`: final merged config) / files it reads |

## Examples

- `examples/compose-sample`: a sample Compose project with Traefik, `envs/`, `imports/`, and `ymls/`
  (using `include` and `extends`), along with an in-place imported `rihtim.yaml`. Try
  `rihtim import examples/compose-sample --dry-run`.
- `examples/microservices`: a general `rihtim.yaml` with repo-built services, IDE switching, Kafka/Postgres,
  and services that start disabled.

## Building

```bash
git clone https://github.com/chtcngz/rihtim.git
go install github.com/chtcngz/rihtim/cmd/rihtim@latest   # or install the CLI only
```

Requires Go 1.26. If you don't have Go installed locally, you can build with the `golang:1.26` Docker image.

```bash
go build -o bin/rihtim ./cmd/rihtim
go build -tags desktop,production -ldflags "-H windowsgui" -o bin/rihtim-desktop.exe ./cmd/rihtim-desktop   # Windows
go build -tags desktop,production,webkit2_41 -o bin/rihtim-desktop ./cmd/rihtim-desktop                       # Linux
CGO_LDFLAGS="-framework UniformTypeIdentifiers" go build -tags desktop,production -o bin/rihtim-desktop ./cmd/rihtim-desktop   # macOS
go test ./internal/...
```

Windows icon/manifest: run `go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --out rsrc`
inside `cmd/rihtim-desktop`. CI (`.github/workflows/build.yml`) runs tests on every push and builds
release zips for all three platforms on `v*` tags.

## License

MIT — see [LICENSE](LICENSE).
