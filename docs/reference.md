# Rıhtım Reference

The `rihtim.yaml` file, every CLI command and the export formats. How the app works is in the [guide](guide.md).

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

## CLI Reference

| Command | Description |
|---|---|
| `rihtim import <path\|zip>` | Import a Compose project or `.zip` bundle into a workspace (`--link`, `--in-place`, `--fresh`, `--dry-run`, `--json`) |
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

## Export

| Command | Output |
|---|---|
| `rihtim export zip <file.zip> [--with-env]` | Portable bundle with all workspace files. `.env` is excluded by default and replaced with an empty `.env.example` (`.rihtim/`, `.git`, `node_modules`, `target` excluded). Open anywhere with `rihtim import <file.zip>`. |
| `rihtim export compose <folder>` | Standalone Compose project (`rihtim-compose.yaml` with relative paths, gateway config, switch, and files) that runs with plain `docker compose -f rihtim-compose.yaml up -d` — no Rıhtım required. |
