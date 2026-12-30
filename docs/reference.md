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

- **The Switch tab:** what you set there (`switch`, `local_port`, `host_env`) is kept in Rıhtım's own `.rihtim/state.json` and goes over `rihtim.yaml`, which the app does not write. Only what differs is kept, so an edit of `rihtim.yaml` still counts for the rest; **Back to what rihtim.yaml says** on the tab drops it.
- **Services opened by a host name:** A service whose Traefik labels are more than one plain `PathPrefix` rule (`Host(...)`, several routers, middlewares of its own labels) needs no `route`: give it a `local_port` and `switch: true`, and its routers lead to your machine while it runs there. A Vite dev server also has to allow the name (`server.allowedHosts`).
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
| `rihtim why [service...] [--json]` | Why a service does not work: the cause, the log line that shows it, what to do |
| `rihtim mcp` | Lets an AI tool ask the same over MCP ([guide](guide.md#asking-from-an-ai-tool)); read-only |
| `rihtim report [<folder>]` | Write a problem report: Rıhtım's errors with what led to them, and the state of the computer and Docker. Every word that is not a technical one is hidden, the workspace's files stay out (default: Downloads) |
| `rihtim check` / `generate` | Validate configuration / write override and gateway configs |
| `rihtim migrate [-f <file>]... [--dry-run]` | Migrate a legacy `rihtim.yaml`-defined workspace to native Compose mode |

## Export

| Command | Output |
|---|---|
| `rihtim export zip <file.zip> [--with-env] [--leave-out <id>] [--keep <id>]` | The project's own files, without their passwords and keys ([below](#what-a-bundle-leaves-out)). `.git`, `node_modules` and `target` are excluded. `--with-env` puts everything in as it is, `.env` and passwords included. Open with `rihtim import <file.zip>`, or unpack it and use it without Rıhtım. |
| `rihtim export compose <folder>` | The project's own files as they are, in a new folder. The command to run them is printed (`docker compose up -d`, with `-f` where the compose files have names of their own). Your `.env` and passwords are in it. |

Neither has anything of Rıhtım's in it: no `rihtim.yaml`, no `.rihtim/`, no gateway or switch, and not what you set in the app (environment overrides, services turned off, the Switch tab). A service that is only reached through a route of `rihtim.yaml` has no route in the exported project. An older workspace, whose services are written in `rihtim.yaml` itself, is the exception: its bundle has that file, and `export compose` writes a generated `rihtim-compose.yaml`.

### What a bundle leaves out

`export zip` (in the app: **Configuration → Export → Export .zip bundle…**) takes the passwords and keys out of the files that go into the bundle. The app shows the list before anything is written, the command prints it; both give names only, never a value.

- **Taken out of the text:** values under a password's, key's or token's name (`DB_PASSWORD`, `apiKey`, `SIFRE`, `GIZLI_ANAHTAR`…), the password in an address (`postgres://app:…@db/shop`), in a command (`--requirepass …`), in a default (`${DB_PASSWORD:-…}`), known token forms, private keys, and the same passwords wherever else they are written. A word such as `FILL_IN_DB_PASSWORD` is put in their place. The same password gets the same word everywhere, so a database and its clients still agree and the workspace starts without filling it in.
- **Files left out:** `.env` (`.env.example` goes in its place, with its other values), private keys and key stores, `.docker/config.json`, `.netrc` and other logins, secret files of several lines.
- **Not certain:** values that only look like a password or a key, passwords written out in code, certificates without their key, files that are not text or are over 8 MB. The app has a box to tick for each. On the command line each has an id in brackets: `--leave-out <id>` takes it out, `--keep <id>` keeps it.

A password under a name that says nothing about it, or in the middle of a sentence, cannot be recognised: read the list, and the files you are not sure of, before you send the bundle.

Opening a bundle in the app asks for the values that were taken out. One left empty keeps its `FILL_IN_…` word; **Configuration** lists those still waiting. `rihtim import` prints them with their files.
