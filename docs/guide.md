# Rıhtım Detailed Guide

This guide covers the desktop application, Docker Engine management, extensions, gateway internals, and advanced workspace workflows in detail.

---

## Installing on Windows

A release has two Windows files with the same app and CLI inside:

- **Installer** (`rihtim-windows-amd64-setup.exe`): installs into `%LOCALAPPDATA%\Programs\Rihtim` for your user only, without administrator rights. Adds a Start menu entry, puts the `rihtim` command on your `PATH` (can be unticked) and, if you want, a desktop shortcut.
- **Portable** (`rihtim-windows-amd64.zip`): unzip anywhere and run `rihtim-desktop.exe`. Nothing is installed.

**Updating:** run the newer installer over the installed one, or unzip the newer portable version over the old one. Quit Rıhtım first (tray icon → **Quit Rıhtım**); the installer asks for it if you forget. Rıhtım does not update itself.

**Switching between the two:** both use the same settings and workspaces (`%APPDATA%\rihtim`), so you can move from one to the other. Only one runs at a time.

**Uninstalling:** Windows **Settings → Apps → Rıhtım**. Your settings, workspaces, containers and volumes stay.

---

## Importing & Workspaces

### Workspace Location & Copy Semantics

New workspaces are created inside the **workspaces folder** (default: `Documents\Rihtim`, following your OS Documents folder including OneDrive). You can change it via:

- **Desktop:** **Workspaces → Change…**
- **CLI:** `rihtim workspaces home <folder>` (`--default` to reset)
- **Env override:** `RIHTIM_WORKSPACES`

If the folder is inside a cloud-synced directory (such as OneDrive), Rıhtım warns you to keep mounted files *"always available on this device"*.

- **New workspace (default):** Copies the project into `<workspaces>/<name>` (`<name>-2` if taken, or `--to <folder>`), excluding `.git`, `node_modules`, `.idea`, `.gradle`, `.venv`, old `.rihtim/`, and `rihtim.yaml`. Edits in the app only affect the copy — the original project is untouched. Services whose build context is inside a Git repository are built from that repo (`build.repo`).
- **From its own folder (`--link` / "Open a ready project"):** For a project you already have, running or not. Nothing is copied and nothing is written into its folder: `rihtim.yaml` (with `compose.dir` naming the folder) and `.rihtim/` are kept under the workspaces folder. The project keeps the name, compose files (`COMPOSE_FILE` and `*.override.yml` too) and profiles `docker compose up` runs it with, so its running containers are recognised and go on; *Start all* starts only what does not run and leaves them as they are (with everything running there is nothing to start), and *Restart* of the stack makes them again with the gateway, their volumes kept. Edits in the app are saved to the project's own files. Deleting such a workspace never deletes a file of the project (its containers and volumes are deleted, as the question says).
- **In-place (`--in-place` / "This folder itself"):** Writes `rihtim.yaml` next to your Compose file. Edits in the app modify the project's own files directly.

Workspaces are tracked in `%APPDATA%\rihtim\workspaces.json` (on Windows) or your user config directory. Use `rihtim workspaces` to list them and `-C <name>` to target one by name.

### Volumes on First Start

The first start keeps the Docker volumes the project already has, in the app and in the terminal. Workspaces sharing the same Compose project name can reuse the same data: choose a different project name for isolated data.

- **Deleting them instead:** Use **Delete data…** in the app or `rihtim reset` in the terminal. `rihtim import --fresh` makes a new workspace whose first start from the terminal deletes the volumes left from before.
- **Older versions:** Up to v0.48.1, `rihtim import` without `--keep-volumes` deleted them on the first start. The flag is still accepted and changes nothing.
- **In-place migration (`migrate`):** Always preserves existing data.

### Deriving a Workspace from Another

You can derive a new workspace from the currently open one (**＋ New workspace… → From `<name>`**). Services, files, and gateway configuration stay in the base workspace and are read from it on every run, while the derived workspace gets its own Compose project (containers and volumes), profiles, state (`.rihtim/state.json`), and optional image overrides:

```yaml
base: C:\work\shop
project: shop-pg17
images:
  postgres: postgis/postgis:17-3.5
```

Because derived workspaces publish the same ports as their base, **Start all** detects any running containers holding those ports (across any project) and offers **Stop those and start** or **Start anyway**.

### Switching Workspaces

Switching workspaces does not stop the currently running one. If the newly selected workspace has port conflicts with running containers, Rıhtım lists them and offers:

- **Stop … and switch** — stops the previous workspace with `compose stop` (preserving containers) and optionally stops other conflicting containers.
- **Switch, leave it running** — leaves existing containers running.
- **Cancel**

### Migrating Older Workspaces (`rihtim migrate`)

Earlier versions of Rıhtım converted Compose files into `rihtim.yaml`. Legacy workspaces continue to work, or you can migrate them to native Compose mode with:

```bash
rihtim -C <workspace> migrate [-f <file>]... [--dry-run]
```

Or click **Older workspace: let docker compose read the project →** in the sidebar. Your project name, disabled services, and build repo/branch settings are preserved, and the previous file is backed up as `rihtim.yaml.bak`. Settings that only existed in the old `rihtim.yaml` (manually added env vars or volumes) should be moved to your Compose files if needed.

---

## Desktop App: Service Tabs

Clicking any service opens:

| Tab | Description |
|---|---|
| **Logs** | Live log stream with text filter (`Ctrl+F`), level filter (all / info+ / warn+ / errors, inheriting stack trace levels), timestamps, follow, word wrap, copy, and save. Scroll up to load older lines. When the container stops and starts again, the lines, **Pause** and the place you read stay, and a line marks each new start with the exit code before it; one that keeps restarting has a **Stop it** button over its log. A JSON line is colored; the arrow at its start opens it as a tree, to fold by depth and copy as a whole or in part. |
| **Errors** | The errors and the warnings of the log, the same one once with how often it came, its stack trace and the five lines around it. See [Errors and the AI](#errors-and-the-ai). |
| **Performance** | Its CPU, memory, connections to PostgreSQL and requests a minute, its longest operation, and the queries that took the most time. See [Performance](#performance). |
| **Environment** | Resolved environment variables with source attribution (which `.env` or `env_file` each value comes from). |
| **Build / Image** | Rebuild, pull, or switch Git branch for repo-backed services. |
| **Files** | IDE-style project tree of every workspace file the service reads: its Compose file, `extends` base, `env_file`s, and bind mounts (`./imports/jasper/jasper.sh → /jasper.sh` and mounted folders). Edit text files with syntax highlighting and line numbers (`Ctrl+S`), swap binaries with **Replace…**, or add new files/mounts/env files with **＋**. Compose files are validated with `docker compose` before saving. Files outside the workspace are read-only. |
| **YAML** | Edit the service's section in its Compose file and `rihtim.yaml` independently (validated before saving), side-by-side with the final merged Compose output. |
| **Terminal** | Interactive TTY (`bash` or `sh`) directly inside the container. |
| **Spring** *(Spring Boot services)* | Health, memory, requests and scheduled jobs; log levels changed while the service runs; its settings and threads. See [Spring services](#spring-services). |
| **Frontend** *(services with a web page)* | Errors, failed requests and what makes the page slow while it is open in your browser, each once, with the line of your source; and checks of how it was built and is served. See [Frontend services](#frontend-services). |
| **Traefik** *(gateway only)* | Inspect static config, dynamic files, labels, Rıhtım routes (live host vs. container target), all live Traefik routers/entrypoints (via dashboard port), and **Apply** to recreate the gateway after static config changes. |

**A start that hangs:** when a service never gets ready, Docker Compose waits for it with no limit. **Stop** works during a start: it ends the start, then stops the stack. A service's page and the bar at the bottom also have a button that ends only the start. Rıhtım says which container it waits for, and ends the start by itself after 5 minutes in which nothing moves (no output, no new log line from that container; a container that keeps restarting does not count as moving), or after 30 minutes of waiting for the same container. A longer `start_period` in its healthcheck is respected. Pulls and builds have no limit. What runs is left running.

One-shot init containers that exit with code `0` display as **Completed** and do not keep **Start all** enabled. A server (it publishes a port, has a healthcheck, or its image listens on one) that was stopped and exited with `0` displays as **Stopped**.

---

### Spring services

A service that runs Spring Boot gets a **Spring** tab, whether it runs in Docker or in your IDE.

**Overview** shows its health and which check fails, its heap, database connections and threads, the requests it answered since it started (how many, how long, how many failed with a 4xx or 5xx), and its scheduled jobs with their last and next run. It is read again every few seconds while you look at it. What the service does not measure is left out: a longest time, for one, is only of the last few minutes, and scheduled jobs tell their last run from Spring Boot 3.4 on.

In **Log levels** you give a package or a class another log level, and turn the logs of SQL queries, web requests and Kafka on or off. It takes effect at once and lasts until the service starts again; A package takes along everything under it, also what has a level of its own in your settings; only the whole app (`ROOT`) leaves those as they are. **Undo** gives each back what it was. A click on a class name in **Logs** opens the same choice for that class or its package.

**SQL** turns the logs of a service's queries on, also where the project turns them off in Docker. It is kept for this service on this computer and takes one restart; your files do not change, and no Actuator is needed. Rıhtım looks at the libraries in the service's program:

- **p6spy with its Spring Boot starter:** the switch sets `decorator.datasource.enabled`. p6spy itself cannot leave out a class. If your project has a setting of its own for that (a list of class or package names, such as `myapp.p6spy.excluded-class-prefixes`), write its name, or its beginning (`myapp.p6spy`), once: the packages and classes of the service are listed, and what you turn off is kept for that setting. What your `application.yml` already leaves out comes switched off, and can be switched on. Rıhtım reads the files in the program and beside it, with the active profiles; a list that comes from a config server shows only when the Actuator tells the values (**Settings**). With Spring Cloud, and live changes allowed under Settings, the list also changes without a restart.
- **No p6spy:** the switch turns on the logs of Hibernate and Spring's `JdbcTemplate`, with their values. They do not tell which class asked, so single classes cannot be left out.

With the mouse on a query in **Logs**, **Run in datacc** opens it in a console and runs it. A query that changes data is only written there. Values that Hibernate or `JdbcTemplate` log after the query take the places of its question marks. The PostgreSQL is found by the address in the log or in the service's settings; where neither tells, you are asked once.

With the mouse on an error of the database (its first line or its stack trace), **Show its SQL** goes to the query that failed, and **Open in datacc** writes it into a console without running it. It is the last query of the error's own thread, of the minute before, that fits what the error names. Where none fits, or the log format has no thread, nothing is shown.

**Settings** lists what the service runs with: each setting once, with the value that counts and the file or variable it comes from. Click a value to change it, or write the name of a setting that is not there yet.

- Where a service takes settings from a Spring Cloud Config server, its address (and which service of the workspace that is) and how many came from it are told on top. **From the config server** lists only those, each with the file it is in; where a variable or something else outranks one, both values are shown. A service that is set to use one and got nothing says so. A config server itself is named as one on its own Spring tab.
- **Save and restart** (and **Make permanent** beside a log level you changed) keeps the setting for this service on this computer, in its `SPRING_APPLICATION_JSON` variable, which outranks its files. Your files do not change; **Remove** takes it out again. A service that sets this variable itself, or runs in the IDE, is changed in the project.
- Spring hides the values until you choose **Show them and restart the service**. Passwords stay covered on the screen until you click **Show**. While this is on, other containers of the workspace could read the values too.
- With Spring Cloud in the service, its own settings can also change while it runs (**Allow it and restart the service**, then **Apply now**). `@ConfigurationProperties` classes with setters and `@RefreshScope` beans take the new value; `@Value` fields, records and pool sizes only with a restart, and so do the settings of Spring itself. While this is on, other containers of the workspace could change settings too, and take the service over where its Spring Cloud is older than the fix of [CVE-2026-59284](https://spring.io/security/cve-2026-59284).
- Both are offered only where the Actuator has a port of its own that the workspace leads nobody to. **Close again** takes back these too.

**Threads** shows what each thread does now: working, waiting for a lock (and which thread holds it), sleeping, waiting for the network, or idle. Threads of a pool are together, and those that wait for a lock or run your own code come first, with the line they are at. A click shows a thread's calls. Threads that wait for each other for good are named at the top as a deadlock. **Read again** takes a new look; what stays at the same place is slow or stuck there.

**Try requests**, on the service's page, opens its requests in datacc's API client: a collection made of the service's Swagger (its OpenAPI document), with a folder for each controller and an example of each body. Nothing is sent until you press **Send**. What stands in the way is asked about first:

- **Its Swagger is closed** (`springdoc.api-docs.enabled: false`): Rıhtım opens it in this workspace alone, by the container's environment, and restarts the service. Your files do not change, and the **Spring** tab closes it again. Whoever reaches the service can see its Swagger meanwhile.
- **It asks for a login:** a user name and password, or a token. It is also given to the collection, and kept in memory until Rıhtım closes.
- **It has no Swagger:** **Add and restart** adds springdoc to the container, the version that goes with its Spring Boot (2.x to 4.x), as it adds an Actuator: neither the project nor the image changes, and a service that does not start with it goes back to how it was. With an open Actuator you can also take **Only the addresses**: paths and methods, without bodies and query parameters.
- **It runs in your IDE:** Rıhtım does not start it, so it tells what to add to the run configuration or to the project.

**Update from the service**, in the collection's menu in datacc, adds what is new in the service. Requests you changed stay as they are.

How it works:

- It works through the service's own [Actuator](https://docs.spring.io/spring-boot/reference/actuator/index.html). A service without that library gets it from Rıhtım with **Add and restart**: the library of the same Spring Boot version (from the computer's `~/.m2`, else from Maven Central) is mounted in its container, and the command that starts it loads it too. Neither the project nor the image changes. If the service does not start with it, it goes back to how it was; with a new image it is left out until you add it again. A service started by a script of its own, and one that runs in the IDE, need it in the project.
- Spring Boot shows only the health of a service by default. **Open and restart** makes the container again with `MANAGEMENT_ENDPOINTS_WEB_EXPOSURE_INCLUDE`, and with a `MANAGEMENT_SERVER_PORT` of its own unless something already asks the service for its health. On that port of its own the health also tells its parts (`MANAGEMENT_ENDPOINT_HEALTH_SHOW_DETAILS`). They show on the Environment tab, and **Close again** removes them. Your files do not change.
- No port is published for it: Rıhtım connects from inside the container's network, with a small helper container that ends by itself.
- **SQL queries** uses p6spy or datasource-proxy where the service logs through them, else Hibernate and JdbcTemplate. A p6spy that writes to a file or to the console instead of the log has no level to change.
- A service whose security guards its Actuator asks for the login. It is kept in memory until Rıhtım closes. If the service refuses the change itself, allow POST requests to `/actuator/loggers` in its Spring Security settings.

### Frontend services

A service that serves a web page (Vue, React, Angular, Svelte and others, built or run by Node.js in Docker) gets a **Frontend** tab. Turn **Watch the page in the browser** on and open the page at its usual address. An error in the browser never reaches the service's log; here you see:

- **Code errors**, also those that Vue or React catches and only writes to the browser's console,
- **requests that failed**: a 4xx or 5xx answer, or no answer at all, with a hint when the page calls an address on this computer past the gateway,
- **files that did not load**, such as a missing image.

**Performance**, beside **Errors** in the tab, lists what makes the page slow, each with what can be done about it:

- **requests that come again**: one for every row of a list (five or more that differ in a value alone), or the very same one twice within seconds,
- **requests that take half a second or more**, with how much of it the server took, and what the server tells of it in a `Server-Timing` header,
- **pictures** with at least four times the pixels they are shown with,
- **freezes**: the page did not react for 200 ms or more, with the function that was at work. Chrome and Edge tell these; Firefox and Safari do not.

A request to another service of the workspace names the service that answers it; a click leads to its log or its performance. While a slow one is waited for, Rıhtım looks at the workspace's PostgreSQL servers, and shows the query that service ran meanwhile, without its values. A query that takes a moment, or one behind a pooler, may be missed.

The table at the top has what opening the page takes: until it is seen, until it is loaded, its requests, their size and how long it was frozen. Build the service again and open the page, and the numbers of both builds stand side by side; findings that did not come again are marked. The numbers are kept while the page is watched.

**Text for an AI…** makes one text of the open list. Domains, addresses, e-mails, keys and names Rıhtım knows are replaced by stand-ins, the same one always for the same thing. You see the text, can leave out more words and change it, before you copy it. Rıhtım sends nothing. **Copy** on a single finding puts in the same stand-ins, and leaves out the words you named before.

**Checks** looks at how the page was built and is served, without turning anything on. It reads the page and its scripts from the service and tells:

- a `VITE_…`, `REACT_APP_…` or `NEXT_PUBLIC_…` variable that is set on the container but was not there when the page was built,
- an address of the developer's own computer (`http://localhost:3000`) left in the scripts, with its line,
- an address inside the page that is not found when it is reloaded,
- scripts sent uncompressed, files the browser could keep but asks for again, and a page it keeps although it should not.

Below them stands what the scripts are made of: how much is your own code and how much each package, where there is a source map.

For nginx it shows the lines to add. Values of variables are never shown. A development server is not checked.

An error that comes again is listed once, with how often and when it came last. Errors and requests that differ in a number or an id alone count as the same one. An error that only repeats a failed request is left out. The lines are those of your own source when the build has source maps (`vite build --sourcemap`); a map only needs to lie beside its script. Without one the tab shows the places in the built file.

How it works:

- While it is on, the gateway leads the page through a small container of Rıhtım, which adds a script to the page and passes everything else on. Neither your project nor its image changes. It needs Traefik as the gateway and a route that leads to the service.
- Turned off, or when Rıhtım closes, the gateway leads to the service again within a few seconds. Reload a page that was open.
- A page with a service worker (one that also works offline) runs without its own worker meanwhile, and may need a second reload at first. Its worker is back at the first visit afterwards.
- Values in addresses (`?token=…`) are left out before anything leaves the page. The list is kept in memory only, at most 200 problems.
- A service that runs in your IDE is not collected from: its dev server shows the errors itself.

## Performance

**Performance** in the sidebar (under **Workspace**) shows side by side what the workspace's services use and what they wait for. The line at the top names the one thing to look at: a service that keeps others waiting, connections that run out, or a transaction left open.

- **Services:** CPU, memory, connections to PostgreSQL and the longest operation of each service with the start of its query. A click on the operation opens it: its query, how long it takes, and who waits for whom. Requests a minute and their average time come from the gateway's access log, which is turned on in **Traefik Studio**.
- **Connections:** how many of the server's connections are open, and whose they are. A service that runs in your IDE is recognized by the port it listens on, and the services behind a pooler such as PgBouncer are named.
- **Queries:** what runs now, with each one that waits under the one it waits for, and the queries that took the most time. For the second, PostgreSQL has to count them (`pg_stat_statements`): **Turn on and restart the database** adds a setting and an extension to it, **Turn the statistics off** takes both back and clears what was counted. Your files and tables do not change.

How it works:

- PostgreSQL servers that run in Docker are read every 2 seconds while the screen is open (less often where the server answers slowly), and not at all on other screens, except for the number of connections on a service's page. Each read is a short, read-only query inside the server's container. Nothing is stored, and Rıhtım does not end queries.
- The values in the queries are hidden until you choose **Show the values**, and hidden again when you leave the screen. PostgreSQL counts the statistics without values.
- PostgreSQL keeps the statistics by user and database, not by service. A service's own list is shown only when no other service uses its account; otherwise the tab says who shares it.
- Only PostgreSQL is read for now.

## Without a Workspace

A workspace is not needed to work with what already runs in Docker. With one open, pick **Docker** at the top of the workspace menu in the title bar (or on the **Workspaces** screen) to go to this view; nothing of the workspace stops, and picking it in the same menu opens it again. Rıhtım starts in the view it was left in, and there too it tells when a service of the workspace you left stops by itself.

With none open, Rıhtım starts on **Docker Engine → Containers** and the left side lists the engine's containers:

- **Sidebar:** Containers under their Compose project, the ones started with `docker run` under **Standalone containers**. A project with nothing running starts folded. The box above filters by name, image, project and network; `Enter` opens the first match. Hover a container or a project to start or stop it, right-click a container for its other actions.
- **A container's page:** Logs, Terminal, Overview, Env, Mounts, Ports & networks and Labels, with its CPU, memory, networks and ports above them. PostgreSQL, Redis, Kafka and NATS open in their panels from here too. When Docker Compose makes the container again, the page follows it.
- **A project's page:** Click its name: its containers, and their logs together.
- **`Ctrl+K` / double `Shift`:** Finds containers, projects and what can be done to them: `web stop`, `db terminal`, a port number.
- **Networks:** Shown beside the project, and a filter in the **Containers** toolbar. Containers are not grouped by network, since one can be in several.
- **⚓ Make it a workspace:** On a Compose project's page and row. Opens the new workspace form filled in with the project's own folder, name and the Compose files it runs with. Nothing stops meanwhile: the workspace takes over the running containers. **Start all** leaves what runs as it is; **Restart** of the stack makes the containers again behind the gateway; named volumes, so their data, stay. For a project started inside WSL while Rıhtım runs in Windows, or on another computer's engine, the folder has to be picked by hand.

The gateway, IDE switching, Workspace Tools, snapshots and the live database backup belong to a workspace.

---

## Docker Engine View

The **Docker** section in the bottom-left manages the entire Docker Engine independently of workspaces:

- **Overview:** Live CPU & memory (3-minute chart), container counts, network I/O, `docker system df` breakdown with reclaimable space and one-click prune, engine info, and top resource consumers.
- **This computer:** Host per-core CPU, memory & swap, network throughput, uptime, drive usage (including Docker Desktop's disk image), and top memory processes.
- **Disk warnings:** Quiet sidebar notices when the system drive or Docker disk image drops below 15% or 20 GB free, or when Docker has >10 GB reclaimable. Configurable via **⚙ Warnings** (set to `0` to disable). Dismissed warnings reappear if the condition worsens.
- **Containers:** Grouped by Compose project. Start, stop, restart, pause, remove, view logs, `inspect`, or click published ports. **↻ 2** beside a state (and on the service's page) says that Docker restarted the container twice after it stopped on its own; a restart by hand sets the count back to 0. Project-level remove behaves like `compose down` even without a Compose file (stops containers, removes anonymous volumes and project networks, preserves named volumes and images). Destructive actions are audit-logged.
- **Merged Project Logs:** Click `≡` on a project row to merge all container logs chronologically with colored service prefixes. Toggle services via chips (double-click to isolate). Streams stay connected across restarts and `compose up` recreations with `"stopped"` / `"started"` markers. Loads the last 1,000, 5,000, or 20,000 lines.
- **Container Filesystem (`📁`):** Browse files (sortable/filterable, breadcrumb bar with `Ctrl+L` and `Alt+↑`), edit text files in place (`Ctrl+S`, preserving owner/permissions), download binaries or folders (`.tar`), upload files, create files/folders, and delete items. Shows storage backing (writable layer, volume, bind mount, or tmpfs). Works on stopped containers and distroless images via the Engine archive API (deletion requires a running container with a shell).
- **Local `.localhost` Domains:** Every running HTTP container automatically gets `<service>.<project>.localhost` and `<container>.localhost` via Rıhtım's built-in `127.0.0.1:7080` proxy (no `hosts` file edits; preserves `Host` headers and WebSockets). On native Linux (non-rootless, non-VM), unpublished ports are also reachable. Customize with labels `rihtim.domain.port=8080` and `rihtim.domain=shop`, or change/disable the proxy port in **Settings**. Visit `http://localhost:7080/` to list all active links.
- **Run a container:** **Run…** (on the Containers tab, an image's row or a search result) asks for the image, name, ports, variables, mounts, network, restart policy and, under *More options*, command, entrypoint, user, limits and flags. Ports are filled in from the image; an image that is not there is pulled first, as a task.
- **Open a terminal in any image:** An image's `⋯` menu → **Open a terminal in it (debug)**, or **Only wait, and open a terminal** in the **Run…** form (with ports, variables and mounts). The image's program is not started. The container waits with the image's own shell, or with busybox put into that container alone when the image has none. It stays in the list until you remove it.
- **Container `⋯` menu:** Restart, pause, kill, files, **processes**, **changed files** (what differs from the image), **debug shell** (a helper container with tools beside one whose image has no shell; its files are under `/proc/1/root`), connect to a network, inspect and remove.
- **Images / Volumes / Networks:** Inspect sizes, usage, re-pull, remove, and prune unused resources. **Remove unused…** on images lists what no container uses and removes only what you tick (untagged leftovers come ticked). Images: layers, another name (tag), push, save to and load from a `.tar`. Volumes: create one, or browse the files of any volume, used or not (`📁`, through a helper container that goes when the dialog closes). Networks: create one, connect and disconnect containers.
- **Toolbars and rows:** each tab's toolbar has the button that makes something and, last, a `⋯` with what is seldom done or removes many at once (backup schedules, load from a file, remove unused). A row's last button is its own `⋯`, with **Inspect** and the rest.
- **Account** (the button at the top right, on every tab): Shows who Docker is signed in as, on Docker Hub and on other registries, and signs out, changes the account or signs in again.
- **Search:** Looks in Docker Hub and in other registries (Nexus, Harbor, `registry:2`…) together. The registries Docker is signed in to are listed by themselves; others are added by address and asked as a visitor. An empty search lists a registry's images; one that does not list them still finds an image by its whole name. **Sign in** / **Sign out** use Docker's own credential store, so every `docker` command shares the login. For a registry without TLS type `http://` before its address; pulling from it also needs `insecure-registries` in **Settings**. A password is never sent over plain HTTP except to this computer or to a registry listed there.
- **Builds:** The builds buildx keeps, with their duration and cache use; click one for its steps, where the time went and its log. Builders can be created, picked, started, stopped and removed, and their cache cleared.
- **Terminal:** Tabbed TTY sessions (`Ctrl+Shift+C/V`, right-click paste, copy-on-select, `Ctrl +/−` font size, `Ctrl+Tab` switch tabs) connected directly to the Docker Engine API (Windows named pipe, Unix socket, `DOCKER_HOST`, or active `docker context`).
- **Docker Settings:** Configure Docker Desktop settings (autostart, containerd store, TCP 2375, Resource Saver, subnet, proxy, host networking, WSL integration, Kubernetes, etc.), `.wslconfig` (CPU/memory/swap), and `daemon.json`, plus start/stop/restart Docker. Changes are batched and applied safely with **Apply and restart…** (backups saved to `%APPDATA%\rihtim\docker-backups`, last 10 kept). With Docker Desktop, its **disk image** can be moved to another folder (Docker stops meanwhile) and, where Docker has such a list (not with WSL 2), the **shared folders** changed. On Linux without Docker Desktop, `daemon.json` and engine service control are shown.

### Adding a server

**Docker environment menu › ＋ Add a server…** connects Rıhtım to another Linux computer over SSH. Enter its address, user name and password; Rıhtım then goes through what it needs there and ticks it off: Docker is installed and running, the user may use it without `sudo`, Docker Hub is reachable, a folder it can write to, free disk space, SSH tunnels, and the login without a password. A Docker from a snap package, a rootless one, Podman in its place and an old engine are told apart. A row that is missing opens to what to do, with the commands to copy. Checking changes nothing on the server and installs nothing there.

A server seen for the first time shows its fingerprint before the password is sent. The password is not kept: **Set it up for me** adds this computer's SSH key to `~/.ssh/authorized_keys` on the server (a key is made here when there is none), and from then on Rıhtım logs in with it. Windows servers cannot be added yet.

When another machine answers at a known address (it was set up anew), Rıhtım says so and goes on only after you confirm it; the old line in `~/.ssh/known_hosts` is then replaced, and the file as it was is kept as `known_hosts.old`. Add the server again with the same address: the workspaces on it go on, and their files are sent anew.

### A workspace on a server

**New workspace › Runs on** offers the servers that were added. Such a workspace is used like any other; only its containers, volumes and images are on the server.

- **Files** stay on this computer. What the containers mount is copied to `~/rihtim-workspaces/<project>` on the server at a start, and again within seconds when it changes here while the workspace is open. A file that was changed on the server is not overwritten; the output tells of it. A big or often changing folder is better kept in a volume.
- **Ports** the workspace publishes answer on this computer's `localhost`, as if it ran here. On the server they are open to the server alone, unless the compose file names an address. A port has to be free on both computers.
- **The switch** works as here: start the service in the IDE, and requests on the server come to it. Only the ports of services with the switch lead to this computer (`host.docker.internal`). When Rıhtım is closed, the containers take over again.
- **Dropped connections:** when the server cannot be reached, Rıhtım says so, goes on trying and carries on by itself. The containers on the server keep running meanwhile.
- **Opening** the workspace connects Rıhtım to its server; opening one of this computer goes back to the Docker used before.
- **Deleting** it removes its containers, volumes, images and copied files from the server too.
- On the command line `rihtim` works on such a workspace as well, but brings no ports and no switch: that takes the open app.

### What an operation does

**Activity › Live Tasks** shows what an operation does in a sentence and one row for each image, build and service: what is being downloaded, which service is waited for and what starts after it. A service that takes much longer than it usually does is marked, one that fails is shown with the end of its log. Docker's own lines are under **Detailed output**.

### Following the source files (`compose watch`)

When a service of the workspace has `develop.watch` in its compose file, the header shows **Watch** (CLI: `rihtim watch [service...]`): Docker Compose carries the changes of the source files into the containers, or rebuilds, as the file says. Activity shows what it does; **Stop watching** ends it.

### A Mac without Docker

Rıhtım uses the Docker your Mac has: Docker Desktop, OrbStack or Colima. Where none answers, the Docker screen says which to install and where to get it, or starts Docker Desktop if it is only closed.

### Windows without Docker

Where Rıhtım finds no Docker on Windows, the Docker screen offers to set one up: Docker's own engine in a small WSL distribution (`rihtim-engine`), about 250 MB to download. Docker Desktop is not needed. Where Docker Desktop, Rancher Desktop or an engine in WSL is found, nothing changes by itself; how to move over from Docker Desktop is below.

**Rancher Desktop** on Windows works too, with **dockerd (moby)** as its container engine. **Docker → Settings** stops, starts and restarts it as a whole; its `daemon.json` is changed in Rancher Desktop itself. Containers reach a service in your IDE through Rancher Desktop's own `host.docker.internal`.

- A helper starts with Windows and keeps the engine running; it goes on when Rıhtım's window is closed, and is closed while nobody uses it (below). `docker`, Compose and Buildx work in every terminal opened afterwards.
- **Without internet.** Each release has a file for that, `rihtim-docker-engine-<Docker's version>-windows-amd64.zip` (about 520 MB). Download it on another computer, together with the same version of Rıhtım, bring it over and choose **Set up from a file…**; do not unpack it. Docker, Compose, Buildx and WSL itself are in it, and nothing is downloaded. Rıhtım checks that every part is the very file it would have downloaded; a file of another version or a copy that is not whole is refused. If Windows has to be restarted for WSL, the setup goes on afterwards without the file. A newer Docker comes the same way: **Update from a file…** in Docker Settings. For your projects' images, see *Offline bundle*.
- When the engine does not run, the Docker screen says why in one sentence (disk full, port taken, WSL closed, a mistake in `daemon.json`…), with the engine's own words and the last events below.
- Published ports are open on this computer only, not on the network. A container whose port a Windows program holds is refused, with that program's name.
- `host.docker.internal` also reaches programs that listen on `127.0.0.1` alone.
- **VPN, proxy and company certificates.** Docker uses its own way out where that works. When Windows has a VPN or a proxy (also one named by a script), or when only Windows gets out, Docker's connections, image downloads, name lookups and the containers' own traffic go through Windows, as those of any other program. It does not matter which VPN it is. Certificates your company installed in Windows are trusted by Docker too, from its next start on. *Settings → Network, VPN and proxy* shows the way in use, lets you fix it, and **Check the network** tells which step fails for an address.
  - A proxy that asks for a user name and password is not signed in to by itself: set `HTTPS_PROXY` (`http://name:password@proxy:port`) for your Windows user.
  - Programs inside a container have their own list of certificates: behind a proxy that opens HTTPS, add your company's certificate to the image.
  - Through Windows go TCP and UDP over IPv4, not `ping`, and not containers with `network_mode: host`.
- **It closes when nobody uses it.** After 15 minutes with no container running and no Docker command, the engine is closed and its memory goes back to Windows. The next `docker` command, or anything started in Rıhtım, opens it again and waits for it, a few seconds. Rıhtım's own windows do not keep it open. *Settings → Close it to free memory* has an hour and never as well.
- **Updates.** Rıhtım looks once a day on Docker's download site for a new version and tells you when there is one. It comes with a newer Rıhtım, and is put in only when you say so, in Docker Settings. The new version is downloaded and checked while the old one runs; then Docker stops, changes over, is tried, and the containers that ran are started again. If any of that fails, the version before comes back by itself and the settings tell why. Before a new main version (28 → 29) Docker's data is copied, which needs as much free space as the data takes. **Go back** returns to the version before, except across main versions. Closing Rıhtım or a power cut in the middle is no harm: it is finished when Rıhtım is opened next.
- **Backup.** *Settings → Back up to a file…* writes everything in the engine to one file: images, containers, volumes and `daemon.json`. *Restore from a file…* puts it back, on this computer or on another one with Rıhtım's engine set up. Docker stops while the backup is made, and the containers that ran are started again. A restore first checks the whole file and unpacks it while Docker still runs, which needs as much free space as the data takes; then it replaces **everything** in the engine. If Docker does not start with it, what was there before comes back. Windows folders that containers use are not in the file, and neither are your workspaces' own files. The passwords and data in your volumes are, unencrypted: keep it where only you can read it. The file is an ordinary `.tar.zst` of `/var/lib/docker`.
- **Its disk.** Docker's data is in one file on Windows (`ext4.vhdx`), which grows and does not get smaller by itself: what you delete in Docker makes room for Docker, not for Windows. *Settings → Docker's disk* tells how much it takes and how much of that is used. *Give the room back…* returns the rest to Windows; *Move to another drive…* takes the whole of it to another built-in drive (NTFS or ReFS), into a folder only you can open. For either Docker and WSL are closed for a while, and the containers that ran are started again. If other Linux distributions run in WSL, Rıhtım names them and begins nothing. Closing Rıhtım in the middle is no harm. No administrator permission is needed.
- **A full disk.** Rıhtım leaves 1 GB of the drive Docker is on free. Beyond that a container's write fails with "no space left on device", as on any disk, the other containers go on, and Rıhtım tells you. If another program fills the drive to the last byte, Docker stops with the reason and comes back by itself once there is room; only when other Linux distributions run in WSL does it ask you to close them first.
- Docker Settings removes it again. Its images, containers and volumes go with it.

### From Docker Desktop to Rıhtım's engine

Rıhtım works with Docker Desktop as it is, and nobody has to move. If you would rather do without it, *Docker → Settings → Do without Docker Desktop* leads over in steps, and you can stop after each:

1. **Set up** Rıhtım's engine beside Docker Desktop. Docker Desktop keeps the `docker` command and its address.
2. **Copy** the images and volumes you choose. Containers that use a chosen volume are stopped in Docker Desktop while the volumes are copied, and started again afterwards, also when Rıhtım is closed in the middle. Each volume is read back and compared. Nothing is taken from Docker Desktop, so what you copy needs its room on the disk a second time.
3. **Try it.** Rıhtım alone changes over, and back again. Terminals and IDEs stay with Docker Desktop. Stop your containers there first: two engines cannot open the same port.
4. **Remove Docker Desktop** yourself, in Windows' settings, only if you want to. That deletes what it has. Keep Rıhtım open: a few minutes later `docker`, Compose and Buildx work in every terminal again, on Rıhtım's engine.

- Not copied: containers (Compose makes them again; those started by hand you start again), the build cache, volumes without a name, and volumes whose data a Docker plugin keeps.
- A volume Rıhtım's engine already has is replaced only when you choose it and confirm.
- Of extended file attributes only file capabilities come along; times are kept to the second.

### Linux Notes

Docker Desktop is not required on Linux — standard Docker Engine (including rootless setups) works out of the box via `docker context`. Services running in your IDE should listen on `0.0.0.0` so the gateway can reach them.

---

## Extensions

The **Extensions** page installs shared tools in an independent `rihtim-common` project (bound to `127.0.0.1` only, stored under `%APPDATA%\rihtim\common\`):

### AKHQ (Kafka UI — `http://localhost:8085`)

- Automatically discovers Kafka services (`apache`, `confluent`, `bitnami`, `redpanda`, or `KAFKA_ADVERTISED_LISTENERS`) in the active workspace, selects the inter-container listener (e.g. `INTERNAL://kafka:29092`), and attaches to that Docker network.
- Automatically switches networks and updates config when you switch workspaces, and detaches cleanly during workspace Stop/Reset/Restart so Docker can remove networks.
- If no Kafka service is detected, shows a per-workspace address form.
- Manually added brokers (**Settings → Brokers added by hand**) persist across workspaces; `localhost` addresses are automatically translated to `host.docker.internal`.

### RedisInsight (Redis UI — `http://localhost:5540`)

- Automatically discovers `redis`, `redis-stack`, `valkey`, `keydb`, and `dragonfly` services in the active workspace, reading `--port`, `--requirepass`, and `REDIS_PASSWORD`.
- Pre-configures connections via `generated/databases.json` and accepts terms automatically, so **Open** jumps straight to the key browser.
- Automatically updates when switching workspaces while preserving manually added servers.

---

## Service Explorers (PostgreSQL, Redis, Kafka, NATS)

A running PostgreSQL, Redis, Kafka or NATS service has an **Open datacc** button in its workspace service page, and an **Open UI** button in **Docker Engine → Containers** (also in its details dialog). It opens the service in [datacc](https://github.com/chtcngz/datacc), in a panel inside Rıhtım, already signed in with the connection taken from the container's settings:

| Service | Connection taken from |
|---|---|
| PostgreSQL | `POSTGRES_USER` (default `postgres`), `POSTGRES_PASSWORD`, `POSTGRES_DB` (default: the user), bitnami's `POSTGRESQL_*` |
| Redis / Valkey | `--requirepass` in the command (a `$VAR` is read from the environment) or `REDIS_PASSWORD` |
| Kafka / Redpanda | the listener other containers use, or the `localhost` one where it is the only one (`KAFKA_LISTENERS` / `KAFKA_ADVERTISED_LISTENERS`, else `9092`): `PLAINTEXT`, or `SASL_PLAINTEXT` with `PLAIN`, `SCRAM-SHA-256` or `SCRAM-SHA-512` (login from the listener's JAAS config, `user_<name>` entries, or bitnami's `KAFKA_CLIENT_USERS`/`KAFKA_CLIENT_PASSWORDS`) |
| NATS | the port, login and TLS of the command line and the configuration file; the server's own certificate, read from its container, is the only one trusted then |

What datacc does with each of them is in its own [README](https://github.com/chtcngz/datacc#readme), with a page for [Kafka](https://github.com/chtcngz/datacc/blob/main/docs/kafka.md) and one for [NATS](https://github.com/chtcngz/datacc/blob/main/docs/nats.md). Kafka and NATS need datacc 0.15.0 or newer.

### Kafka and NATS

- **Only read at first.** Changes are allowed in datacc's **Connection settings** (NATS: also with **Allow changes** on its screen), for that panel only.
- **A broker that advertises only `localhost`** (the Kafka images' default) opens too: datacc reaches its container for that address. Another `localhost` port is another broker: the error says so, nothing is guessed.
- **Elsewhere:** **Tools → Service UI Images → Connect to a Kafka by its address…** or **Connect to a NATS by its address…**. `host.docker.internal` is this computer. For Strimzi, use the external listener's bootstrap address with its CA; every advertised broker must be reachable from Docker. No kubeconfig is read.
- **A NATS that uses JWTs** takes a `.creds` file. Rıhtım looks for one in the workspace's folder and, when none there is the server's, inside the workspace's containers (reading only). A file whose account the server's configuration names is used by itself; expired files and the system account's never are. The others are listed in datacc's form under **Credentials file**.
- A NATS on a computer without Docker Desktop that listens on `127.0.0.1` outside Docker cannot be reached from datacc's container: let it listen on the Docker bridge's address too.
- **Files** (snapshots, exports) are saved through the system's save dialog.
- The **API client**'s requests stay on this computer, shared by all datacc panels; passwords and tokens in them are not kept. A Spring service's own requests come into it from its page: see [Spring services](#spring-services).

**All of them together.** datacc also connects to the workspace's other running services of these kinds, and its rail leads from one to the other: a click on Redis, Kafka, PostgreSQL or NATS there goes to that service's own page and opens its panel, so that a page never shows another service's data. What you left behind stays as it was. This needs a datacc newer than 0.16.0; an older one switches inside the same panel. datacc opens with the screen of the service that was opened (a datacc image that does not know this setting yet opens with PostgreSQL's). The workspace is the service's compose project, else the containers on its Docker network (not the default bridge); of several of a kind, the one whose panel is open is taken, else the first by name, and only one the tool can reach on that network. A container that uses such an image only for its client tools (a job that runs `psql`, a worker that reads a topic) is not taken for the server. A server you connected to by hand in datacc's own form stays in that panel.

### Logins found in the workspace

Where a service's own environment and command line hold no login, or a wrong one, Rıhtım looks for it where the workspace already says it:

- **Kafka:** the broker's JAAS file, then the settings of the services that connect to it (a JAAS line, `KAFKA_SASL_USERNAME` with `KAFKA_SASL_PASSWORD`…).
- **NATS:** the server's flags, environment and configuration file (its includes and `$VARIABLES` too), then its clients' addresses, settings and `.creds` files. For a server that uses JWTs, also the `.creds` files in the workspace's folder and containers. The system account's login is never chosen for you.
- **Redis:** a password in a file (`REDIS_PASSWORD_FILE`, `$(cat /run/secrets/…)`), its configuration and ACL file, then its clients' settings. A Redis that asks for no password is given none.
- **PostgreSQL:** `POSTGRES_PASSWORD_FILE` and the image's other `_FILE` settings, then its clients' settings: an address (`DATABASE_URL`, JDBC), a connection string, settings beside its address (`DB_HOST` with `DB_USER` and `DB_PASSWORD`) or a `PGPASSFILE`. The server's own user comes first, and a client's login opens the database the client uses. With a client's login you see what that client may see; to see everything, enter the server's own user in datacc's **Data Source Properties**. A wrong password in the server's own settings is not replaced by a client's. A PostgreSQL that asks for no password is given none.

A login goes only to the service it is kept for: its setting has to name that service's address, or stand beside one that does. A setting that could be of another server is left alone. At most three logins are tried, two for one user, and one that was refused is not tried again for 15 minutes, so that no account gets locked. A login found stays in Rıhtım's backend and is saved nowhere.

**When none works,** nothing fails: PostgreSQL and Redis open in datacc with host, user, database and port set, and datacc's **Connect** dialog takes the password. For a Kafka the panel shows a sign-in form (mechanism, username, password) that is tried again on **Connect**, and for a NATS datacc's form opens with the address filled in. A Kafka listener with TLS needs its CA certificate: give it in **Connection settings**.

The tool runs as a helper container **on the service's own Docker network**, so it works even when the service publishes no port. Helper containers carry `rihtim.helper=explorer`, are removed when stopped (`AutoRemove`), are hidden from every list, and are removed when their tab is closed, when Rıhtım quits, and (left over from a crash) at the next start. They run on a Docker engine on this computer only: Docker Desktop, also at `tcp://localhost:2375`, or an engine in WSL. With another computer's engine (SSH, or a TCP address elsewhere) they do not open.

**Offline (air-gapped) use.** datacc comes inside the desktop app. Nothing is loaded at start: the first time it is needed, Rıhtım loads its image into the engine from its own executable, with no internet.

**datacc's versions.** datacc updates itself, apart from Rıhtım. Once a day, while the registry answers, Rıhtım looks whether a newer one is out, downloads it in the background and tells you. A version you chose yourself is never replaced: you are told once for each newer one. Where the download fails, you are told once and it is tried again within the hour. Until datacc was first opened, nothing is downloaded. By hand, it goes under **Tools → Service UI Images**:

- **Download** (or **Update**, once a newer one is known) gets the newest version from the registry. A copy of it is kept in Rıhtım's own folder (`tools/` next to its other settings, about 5 MB, the last one only), so it stays when Docker's unused images are pruned, and opens offline.
- The newest of the three opens: Docker's, the kept copy, the one inside Rıhtım. A newer Rıhtım never takes datacc back; where it brings a newer datacc, that one opens.
- **Choose a version…** lists the published versions. An older one you choose stays, also under a newer Rıhtım, until you update. The one marked *Inside Rıhtım* needs no internet. Versions before 0.13.0 open with PostgreSQL's screen first, a Redis too; one this Rıhtım cannot open is listed but cannot be chosen. Offline, only the versions on this computer are listed.
- **Load from file…** takes an archive made with `docker save` (`.tar`, `.tar.gz`, `.tar.zst`; any tag of the same image, e.g. `getccapps/datacc:0.15.0`): how a computer without internet is updated. A newer version is an update; an older one is kept as your choice.
- **Remove** takes the image out of Docker; it is loaded again when next needed.
- Panels already open keep the version they opened with.

**Check for updates** asks right away (through the engine, nothing is pulled): *Up to date*, *Update available*, *Version unknown* (an image that names neither digest nor known version) or that the registry could not be reached.

An archive next to the executable still works, where Docker and Rıhtım's folder hold no datacc: `<folder of rihtim-desktop>/tools/datacc.tar.gz` (on macOS `Rıhtım.app/Contents/Resources/tools/` too; `RIHTIM_TOOLS_DIR` points elsewhere). It comes before the version inside Rıhtım; the next opening takes the newer of the two. A Rıhtım built from source without `go run ./tools/dataccimage` holds no datacc, and downloads it when first needed.

**Where images are pulled from.** Docker → Settings → **Registries** decides it, for this computer (kept in `registries.json` next to Rıhtım's other settings; the logins stay with `docker login`, Rıhtım keeps none). Without a rule, a Docker Hub image is pulled through every registry `docker login` signed in to (read from the Docker CLI's `config.json`, its credential helpers included), in order, then from Docker Hub itself. A **rule** names a registry's images (`docker.io`, `ghcr.io`, `quay.io` or `*`) and the targets to pull them from instead, in order (a target may carry a path, e.g. `nexus.example.com:8082/dockerhub`). An image that names another registry (`nexus.example.com:8082/team/api`) is pulled from it. **Strict mode** (off by default) keeps a pull from falling back to the image's own registry when none of the targets has it: the pull fails and says which target answered what. The image is pulled as `<target>/getccapps/datacc:latest` with that target's login and named `getccapps/datacc:latest` in the engine. **Try an image** shows where a pull of any image would go, without pulling it. The Tools screen shows where its pulls go, and while a pull runs, where it pulls from, its layers and the megabytes downloaded (the panel shows the same when a UI pulls its image on opening). The tools', the extensions' (AKHQ, RedisInsight) and Rıhtım's helper images (the `alpine` that backups and log sizes run) go this way: an extension's card shows its pull as it goes, and when it fails, what each registry said, with **Load from file…**, **Try again**, **Registry settings** and a `docker save` command to copy for a computer that can pull it. A workspace's images go the same way: starting it pulls the images it lacks (its services', the gateway's and the switch's) before compose runs, and **Update** pulls a pulled service's image again; a build is left to compose. **Containers → Pull again** and the images' update check (now without `docker buildx`) ask the same registries. While images are pulled, the job bar shows how far they are, and its button opens the **Pulls** panel: every image, why it is pulled, where from (logged in or not), its layers and megabytes, and what each registry said when one failed. The command line (`rihtim up`) still lets compose pull.

**Workspace bundle.** **Configuration → Export → Export .zip bundle…** makes a file of the project for another machine, without its passwords and keys and without anything of Rıhtım's (settings made in the app stay on this computer). You see what is taken out, and decide on what is not certain, before it is written; whoever opens it is asked for the values ([what it leaves out](reference.md#what-a-bundle-leaves-out)).

**Offline bundle.** For a computer that cannot pull: **Configuration → Export → Export images (gzip)…** or **(zstd)…** writes every image the workspace runs (its services that are on, built ones included, the gateway's and the switch's) into one `.tar.gz` or `.tar.zst` (`docker save`'s archive, the layers they share once; a name ending in `.tar` is left uncompressed). Every Docker loads gzip; zstd is often smaller and opens faster, and outside Rıhtım `docker load` reads it from Docker 23.0 on. Where the engine already keeps layers compressed (the containerd image store), both make a file of about the same size; an image the engine does not have yet is left out and named (start or pull the workspace first). The file takes its name once it is whole: an export that fails or is cancelled leaves the one that was there. On the other computer, with the same workspace open, **Import images…** loads it once and names each image as the workspace asks for it: the image itself, or the same image under another registry (`nexus.example.com:8082/redis:7` as `redis:7`). Another version is never used in its place: `postgres:15` does not stand in for `postgres:16`. The task lists what it loaded, what else the archive held, and fails naming the images it did not hold (those are pulled when the workspace starts). What an archive is compressed with is told by its content, not its name: gzip, zstd or a plain `docker save` `.tar`; Rıhtım opens it itself, so zstd loads into older engines too.

**Security.** The UI is shown through a reverse proxy that listens on `127.0.0.1` only (a free port), and the tools' ports are published on `127.0.0.1` only. A random 32-byte token is made at each start; every request must carry the session's path (`/api/explorer-proxy/<id>.<HMAC(token,id)>/`), the first load carries the token itself (then kept in an `HttpOnly; SameSite=Strict` cookie), any token given must be right, `Host` must be `127.0.0.1:<port>` or `localhost:<port>` (DNS rebinding), and cross-site requests other than the panel's own page load are refused with `403` (`Origin`, `Sec-Fetch-Site`). `X-Frame-Options` and `Content-Security-Policy` are removed from the tools' answers so they show in the panel. Because Rıhtım's window is another site than the proxy, the browser keeps no cookie for the panel: the proxy keeps the tool's cookies for it, per session. datacc is started with a random `AUTH_TOKEN` per session that only the proxy adds to its requests (`X-Auth-Token`), so its loopback port answers no other program, and it serves at its root: the proxy takes the session's path off its requests.

## Open panels

datacc and Traefik Studio open as a tab of their service's page, after the page's own tabs. Without a workspace it is the container's page. In a narrow window the page's last tabs go into a menu (**4 more ▾**); the panel's tab stays in sight.

- **Another service clicked:** its page is shown, and the panel goes on behind it. Go back to the first service and the panel is as you left it: the query you typed, the table you had open, the row you had scrolled to. A panel that is still opening when you go to another service opens behind it.
- **In the sidebar** a service with an open panel carries the tool's icon in the tool's color: PostgreSQL and Redis blue, Kafka purple, NATS turquoise, Traefik orange. A click on the icon opens the panel. A pulsing icon is still opening, an amber dot asks for a login, a red dot could not be opened.
- **In the title bar** the count of open panels lists them all, also those of no service here, such as a Kafka reached by its address.
- **Closing:** only the **×** on the tab or in the list closes a panel. Its helper container, if it has one, is removed; the service and its data are not touched. **Esc** goes back to the page's own tabs and leaves the panel open.
- **Shortcuts:** Rıhtım's own (`Ctrl+K`, `Ctrl+T`, `Ctrl+Shift+F`…, as set in the Keymap) work while you type in a panel too. A key the tool uses itself stays the tool's: in datacc `Ctrl+E` is its recent items, and double `Shift` is its own search (on the Kafka and NATS pages themselves it is Rıhtım's).

Opening another workspace closes the panels of the one before. On the way to the Docker view and back, those of a PostgreSQL and a Redis stay open.

## Root certificates

**Tools → Certificate Generator → Create a root…** makes a CA of your own (RSA, 10 years by default) and uses it at once to sign certificates. Save it with **Save root to folder…**: until then it exists only in memory. Rıhtım does not add it to a trust store.

## Workspace Tools

**Tools → Workspace Tools** works on the open workspace. Only restoring a snapshot changes its settings or data.

- **Dependency Map** shows what each service uses. A solid line is a `depends_on`; a dashed one is read from an environment variable that names the service (its `container_name` and network aliases count too). **Observe connections** samples once the TCP connections the selected container has open to the other services; short ones can be missed. It needs a Linux container with `cat`, a single replica and a network of its own.
- **Environments** compares a service's configuration with its IDE environment, its running container, or another service. Values are never shown, only whether they are the same. Variables that come from the image itself (`PATH`…) are left out. The warnings are hints: a `*_HOST` that is `localhost`, a port that is no number.
- **API Explorer** lists the endpoints of a service's OpenAPI 3 or Swagger 2 document (JSON, at the usual addresses of springdoc, Swashbuckle, ASP.NET Core, FastAPI, NestJS, swaggo) and sends requests to its port on `127.0.0.1`. The first request to a port asks, and one that changes data asks every time. Redirects are not followed; a request waits up to 30 seconds and a response is text of at most 2 MiB. HTTPS needs a certificate this computer trusts for `127.0.0.1` or `localhost`. The token, headers and history stay in memory.
- **Chaos Test** shows how a client bears a slow or lost connection to a service. See below.

**Chaos Test.** The test opens an address of its own on `127.0.0.1` that leads to the service. For 1–300 seconds the connections through it wait before they open, are held to a bandwidth, or are cut. The service, its container, its settings and its other clients are not touched, so there is nothing to restore in it.

- **When the time is over**, or with **Stop the test**, the same address passes everything on as usual, open connections too: a client that uses it has its service back without a restart. It stays open so that the test can be repeated, until **Close the address**, another workspace or the end of Rıhtım. A client still pointed at a closed address cannot connect until it gets the service's own address back.
- **Client run in the IDE:** Rıhtım writes `.rihtim/chaos/<client>.env`, the client's IDE environment with its references to the service's port leading to the test. Start the client with it, then test as often as you like. The file goes when the address closes; one left by a crash goes when the workspace is opened again. A variable set in `host_env`, one that names several addresses and a host with no port cannot be led to the test.
- **Client in a container:** the address is inside the client's container (`127.0.0.1` there), for a program you point at it, such as one started with `docker exec`. What the container's own process uses stays as it is. A small helper container shares the client's network for it and ends with Rıhtım, after a crash too. Both services need one running container and a common network, on a Docker engine of this computer.
- **By hand:** point any program on this computer at the address.
- A delay is felt by new connections only, so a client with a connection pool may not feel it; the bandwidth and the cut reach open connections. A client that learns other addresses from the service (Kafka's brokers, a Redis cluster) goes around the test. With TLS, the certificate must be valid for `127.0.0.1`.
- Traefik Studio's **Delays and errors** is another tool: a rule on the gateway for one HTTP route, which everyone who uses the route feels.

**Snapshots.** A snapshot is the workspace's settings (`rihtim.yaml`, `.env`, the compose files) with the data of its Docker volumes at one moment.

- **Taking one** stops the running services, so that a database's files belong together, and starts them again. Without the data nothing is stopped.
- **Restoring one** first saves what is there now as a *safety snapshot*, then unpacks the snapshot beside the data in use, reads it back to check it, and only then exchanges the two. The services stay stopped after it. It needs room on Docker's disk for the volumes a second time.
- **If a restore is interrupted** (Rıhtım or Docker is killed, the power goes), the stack is not started, from the app or from the command line, until the earlier data is back: Rıhtım asks as the workspace is opened, and **Bring the earlier data back** does it. While one runs, Rıhtım does not close and says why; you can cancel, and it closes once all is as it was.
- **Open as a new workspace** makes a second one from the snapshot with volumes of its own.
- **Not in a snapshot:** source code, folders of this machine the services mount, volumes of other projects and with a driver or options of their own, extended file attributes. A variant has no snapshots of its own.
- Snapshots are kept in Rıhtım's settings folder (**Show in folder**), are not encrypted, and hold what `.env` holds. They are deleted with the workspace.

**Backing up a running database.** On the same screen, **Back up a running database** saves what a PostgreSQL or a Redis of the workspace holds, with the database's own tools, while it and every other service go on working.

| | Snapshot | Database backup |
| --- | --- | --- |
| Holds | the settings and the data of all volumes | the content of one PostgreSQL or Redis |
| Services | stopped for the data, started again | none is stopped |
| Put back | by Rıhtım, over the workspace or as a new one | by you, with the commands under **How to load it…** |

- **PostgreSQL:** each database the user may open is saved with `pg_dump` (`.dump`, for `pg_restore`), each at its own moment. The file is then read back to its end. Roles and tablespaces are not in it. TimescaleDB asks for steps of its own when it is loaded.
- **Redis, Valkey:** the server sends its content as it does to a new replica (`redis-cli --rdb`), and the file's own checksum is checked. The server forks for it, which takes memory while keys are written. A Sentinel, a TLS-only server or an image without `redis-cli` cannot be backed up. In a cluster it is the one node's keys.
- The login is the one found for the service's own screen. The tools are the container's own: an image without them is told.
- **How to load it…** gives commands that never write over the data in use: a PostgreSQL's go into new databases (`…_restored`) of the same server, a Redis' into a second container.
- The whole database is read, at the lowest processor priority for the tools. A `pg_dump` holds an open transaction and shared locks until it ends: an `ALTER TABLE` waits for it. Cancelled, or if Rıhtım ends, it ends in the container too.
- Backups are kept beside the snapshots, are not encrypted, and are deleted with the workspace.

**Live process report.** Changes a process makes to its environment after it starts are seen only if it reports them: let it write `/run/rihtim/environment.json` in its container, at least every 30 seconds while you compare. Write to a temporary file and rename it, and leave secrets out.

```json
{"Service": "api", "At": "2026-12-23T12:00:00Z", "Values": {"MODE": "debug"}, "Missing": ["OLD_MODE"]}
```

## System Tray & Appearance

### System Tray

Available on Windows and Linux desktops with a status area (KDE, Xfce, Cinnamon, GNOME with AppIndicator):

- **Status dot:** Blue (idle), green (running), amber (a container exited unexpectedly), red (Docker unreachable).
- **Minimize to tray:** Closing the window keeps watchers (crash notifications, auto-restart after Docker restarts), auto-prune, scheduled backups, and webhooks active while pausing `docker stats` polling. Toggle via the tray menu (**Keep running when the window closes**) or **Configuration → Keep in tray**.
- **Menu:** Open Rıhtım, workspace status summary, **Start all** / **Stop all**, Docker status, and **Quit Rıhtım**.
- *(Note: macOS and status-area-less Linux desktops quit when the window closes.)*

### Appearance

Click **◐** at the bottom of the sidebar to switch between **Dark** (default), **Light**, and **System** themes, and adjust font size (12–16 px, or `Ctrl +` / `Ctrl −` / `Ctrl 0`). **Settings › Appearance** also has sizes of their own for the code editors (datacc's SQL console included; `Ctrl` + mouse wheel in an editor changes it too) and for the logs. datacc's screens follow the font size; on macOS only its Kafka and NATS screens do. Syntax highlighting, logs, terminals, and the Windows title bar all update together.

The theme, the font sizes, the language and the shortcuts you changed are kept in `rihtim/settings.json` in your user config directory, so they stay when the `.exe` is renamed or replaced. Font sizes and shortcuts chosen in v0.47.0 or older return to their defaults once.

The code editors (service files, the YAML tab, `rihtim.yaml` / `.env`, Docker's `daemon.json`) look and work like IntelliJ IDEA's: the bundled JetBrains Mono font, its New UI dark (or light) colors, indent guides, and folding. Hover the gutter for a block's chevron, or press `Ctrl −` / `Ctrl +` to fold / unfold the block at the caret (`Ctrl Shift −` / `Ctrl Shift +` for all; inside an editor these keys fold instead of changing the font size). What is folded is still saved, checked and searched (`Ctrl+F` opens the folds).

The workspace's files can be reached as in IntelliJ IDEA, from any screen (`Cmd` in place of `Ctrl` on macOS). They are `rihtim.yaml`, `.env` and every file a service or the gateway reads from the workspace, a mounted folder's whole tree included (`node_modules`, `.git` and other tools' folders left out):

| Key | |
|---|---|
| `Shift` `Shift` | Search Everywhere: one box over the services, files, the app's actions (screens, Start all, Update, Stop, the popups, the open service's tabs) and the files' text, with a tab for each (`All`, `Services`, `Files`, `Actions`, `Text`; `Tab` goes to the next). |
| `Ctrl+K` | A service: each row shows its state, image (or built ref and commit), address or local port, CPU and memory, changed variables and profiles; it finds by name, image or profile. |
| `Ctrl+N` | A file by its name: the letters in order are enough (`dcy` finds `docker-compose.yml`), a `/` searches the path, `name:12` goes to line 12. |
| `Ctrl+E` | The last 20 files opened or saved in this workspace; the one before the open file is picked, so `Ctrl+E`, `Enter` goes back to it. `Ctrl+E` again (or **Show edited only**) lists only the files saved from the app. |
| `Ctrl+Shift+F` | Find a text in every file, as it is typed (`Alt+C` match case, `Alt+W` whole words, `Alt+X` regex). **In** narrows it to the configuration or one service's files, **File mask** to names like `*.yml, *.yaml` (`!*.env` leaves those out). Unsaved changes in an open editor are searched too (●). The matches are listed with a preview of the picked one; `Enter` or a double click opens the file at the match, `Delete` (or ×) leaves a match out of the list. `Alt+↑` / `Alt+↓` (or the ⌕▾ icon) go through the last 20 searches. |
| `Ctrl+Shift+R` | The same, with a line to replace: `Enter` there (or **Replace**) replaces the picked match and goes to the next, **Replace in file** the listed matches of its file, **Replace All** every match listed (after a confirmation); matches left out of the list stay as they are. Each file is saved as its editor saves it, once its new text still reads as YAML, JSON or env; generated files and files outside the workspace are left as they are. |

Binary files and files over 1 MB are not searched; a search lists 2,000 matches at most. Each popup is resized by dragging an edge or a bottom corner and moved by its title (a double click on the title centers it again); it opens at that size and place next time, and `Esc` closes it.

### Mascot

A cat walks on the window, on every text, line, button and card it can stand on, in datacc's panels too: Felix or Kaptan Çapa, chosen in *App Settings → Appearance → Mascot*. It comes once nothing was done in the window for 10 seconds. Pull it to carry it, double-click it to send it away. It rests only where nothing to read or press is behind it; while it walks past something, a click goes to what is behind. It is startled when a container crashes (a click on it opens that log), glad when one starts, and follows the mouse when it comes near, over the line between the list and the page, up and down in several leaps where one is too short. Sitting, it turns its head to the mouse; one over its head it looks up at, stretches up to with a paw, and leaps for when it is higher. Playful, it runs and leaps about most of the time; calm, it goes for a walk now and then and naps a lot. On a walk it turns its head to you now and then, or stops on a line and bends down as if it read it. A click near it calls it there (the click still does what it does); click after click only changes where it is going. Falling, it goes past the first lines of a text and stops on a button or a panel. Now and then it stretches or licks its paw. Its size, temper, sleep and every one of these can be changed there, or the mascot switched off.

### Column selection and several carets

In every code editor, as in IntelliJ IDEA (the keys can be changed in the Keymap below):

- **A column:** `Alt`+drag, or drag with the middle button; `Ctrl+Alt+Shift`+drag selects one more. `Alt+Shift+Insert` turns column selection mode on and off: dragging and `Shift`+arrows then select a column. What you type, delete or paste goes to every line, and is one step of the undo.
- **More carets:** `Alt+Shift`+click adds one (or takes it away); press `Ctrl` twice, hold it and press `↑`/`↓` for the line above or below; `Alt+Shift+G` puts one at the end of each selected line. `Escape` goes back to one.
- **The same text:** `Alt+J` selects the next one too, `Alt+Shift+J` leaves the last one out, `Ctrl+Alt+Shift+J` selects them all.
- **Grow and shrink the selection:** `Ctrl+W` and `Ctrl+Shift+W` (word, quoted text, line, block). `Ctrl+Shift+M` goes to the matching bracket.

### Settings: Keymap

**Settings** (next to the logo in the sidebar, or `Ctrl+Alt+S`) opens the app's own settings. Its **Keymap** tab lists every shortcut by category (editing, caret and selection, find, folding in the code editors; search and navigation; files and views; view), as IntelliJ IDEA's Keymap does. Click a key to change it, or **+** to give the action one more, and press the new keys: they are recorded from the keyboard (`Shift` twice records `Shift Shift`). A key another action already has is shown before it is kept: **Remove from the others** takes it from them, **Leave** keeps both. **✕** removes a key, **↺ Reset** takes an action back to its default, **Reset all** every action. **Find by shortcut** lists the actions a key runs. The keys are kept on this computer; the defaults are IntelliJ IDEA's (`Cmd` for `Ctrl` on macOS).

---

## When Something Goes Wrong

Rıhtım keeps a log of itself: what was started and how it ended, each error with its cause, calls to Docker that failed or
took long, errors of its own page, and crashes. The **Problem report** puts that log, the state of the computer, of Docker and
of the workspace into one text file in your Downloads folder, for whoever looks for the fault. You find it on every error
notice, in **App Settings → General**, in the tray menu, and as `rihtim report [<folder>]` when the window does not open.

- **What is left out.** Passwords, keys, tokens, domains, IP and MAC addresses, e-mail addresses, and the names of users,
  computers, folders, projects, services and images are replaced before they are written, in the log on your disk too. The same thing has the same
  stand-in everywhere (`domain-3f9a1`), so that the report can still be read; what they stand for is in `report-names.txt`,
  a file for you alone. Of an `.env` file only which values are set is told.
- **Your own words.** A name in the middle of a sentence cannot be recognised by itself. Add your company's or a customer's
  name in the report's dialog; it is remembered. Look through the file before you share it.
- **Logs of containers** are your own programs' words and are in the report only if you tick them: the last 40 lines of
  those that failed.
- **Size.** At most 8 MB per program (30 MB in all), the oldest part goes first. An error that comes again within ten
  minutes is one line with a count.
- **Where.** `%APPDATA%\rihtim\logs` on Windows, `~/.config/rihtim/logs` on Linux, `~/Library/Application Support/rihtim/logs`
  on macOS. Nothing is ever sent by Rıhtım.

### Why a service does not work

`rihtim why order-service` finds the cause itself: it looks at the container, follows the services it waits for, and reads the last 300 lines of the log. It prints the cause, the line that shows it and what to do. Without a name it looks at every service that does not work. When it does not recognise the cause it says so and gives the last lines about an error.

In the app the same finding stands over the log of a service that fails, with **Show the error** or the way to the service the fault is in. No AI is needed for it.

### Errors and the AI

The **Errors** tab of a service lists its errors, and its warnings: one that came many times is one row with a count, whatever numbers and ids in it changed, and the one that explains the crash is on top. The last 5,000 lines of the log are looked through. A row opens to the error with its stack trace, five lines before it and five after; **Show in the log** goes to its place. Errors are told by the level of the line or by an exception; a program that writes neither shows none here.

**Ask the AI** on a row, on the box over the log, or beside lines selected in the log has the error explained: what happened, why, and what to do. Rıhtım has no AI of its own. It asks the [Claude CLI](https://code.claude.com/docs) installed on this computer, with the server, the key and the model that CLI is set up with (`~/.claude/settings.json`), so also a company's own server. Without the CLI there is no such button.

- **Which model.** The one the CLI is set up with, until you choose another at the top of the panel. The list comes from the CLI's own server; a model it does not list can be written by name. The choice is Rıhtım's alone, the CLI's settings stay as they are.
- **Where it goes.** The panel says it, and so do the button's hint and **App Settings › AI**: to the server in the CLI's settings, to a cloud the CLI is set up with, or, with neither, to Anthropic with the Claude account signed in on this computer. Then the models offered are only the names every CLI knows (`sonnet`, `opus`, `haiku`).
- **In which language.** The interface's, until you choose Turkish or English for the answers in **App Settings › AI**.
- **What is sent.** The error, the lines around it and what Rıhtım found out by itself; of a long stack trace each "Caused by" with its first frames. The AI may read more of the workspace with the same tools as below, and the panel says what it looked at. It cannot change anything.
- **What is hidden.** Passwords, keys and tokens Rıhtım knows or recognises are written as `[secret]`. Names of services, addresses and what your programs log about customers are not. **See what was sent** shows every word.
- Nothing is sent before you press the button. With **Show before sending** (**App Settings › AI**) you also see the whole text first and agree to it.

**App Settings › AI** shows the CLI's version, tries the connection to its server, and edits the CLI's settings file: the server's address, the key and the default model as fields, or the whole file as JSON. The `claude` command in a terminal uses the same file, so a change counts there too.

- Keys are covered until you choose **Show**. They are sent only to the server's address in the same file (**Try the connection** does so before you save), and never written into Rıhtım's own log.
- Only valid JSON is saved. Settings Rıhtım does not know, and the way the file is written, stay as they are.
- Before each save the old file is copied beside it (`settings.json.rihtim-<time>.bak`); the last five copies are kept. When another program changed the file meanwhile, nothing is written over it.
- What a company sets for the computer (`managed-settings.json`) wins over this file, and the screen says which fields that is.

### Asking from an AI tool

`rihtim mcp` lets an AI tool ask Rıhtım the same question ("why does order-service not start?"). The tool starts the command itself and speaks [MCP](https://modelcontextprotocol.io) with it.

- **Claude Code**, in the workspace's folder: `claude mcp add rihtim -- rihtim mcp`
- **LM Studio** and others that read an `mcp.json`: `{"mcpServers": {"rihtim": {"command": "rihtim", "args": ["-C", "<workspace name or folder>", "mcp"]}}}`
- **Ollama** alone does not speak MCP: use a program that does in front of it. For Open WebUI, `mcpo` turns the command into an address it can use.

A local model should be able to call tools: with qwen2.5 7B it worked in our trial, with 4B and smaller models it did not reliably.

It only reads: the cause, the services' state, logs, a service's settings and where an address leads. Nothing can be started, stopped or deleted through it. Rıhtım sends nothing out by itself, but **what the tool is told goes to the model it uses**, which with a cloud model is outside your company. Passwords, keys and tokens found in the workspace's files or known by their form are replaced by `[secret]`; one with neither can slip through. Names of services and addresses are not hidden.

## Gateway: Traefik Internals

`gateway.kind` supports `traefik` (default), `caddy` (legacy), or `none`:

- `gateway.port` is the gateway's port on this computer (by default the one the project's Traefik publishes its `:80` on, otherwise 80). When it is held at a start, the gateway starts on the first free port from 8080 instead and Rıhtım warns you; it goes back at a later start of the whole stack, once the port is free. `rihtim.yaml` is not changed (the move is kept in `.rihtim/state.json`).
- Rıhtım merges the project's static config with `gateway.static` and Rıhtım's providers into `.rihtim/generated/traefik/traefik.yml`.
- If the project's Docker provider has no `constraints`, Rıhtım adds ``Label(`com.docker.compose.project`,`<project>`)`` to isolate it from other Compose projects.
- The **switch** container polls each configured `local_port` every 2 seconds and updates the file-provider route live (no Traefik restart). When `switch: true`, it also stops the Docker container while your local process is running so consumer groups and background workers don't collide.
- **Containers that call the service by its name** (`http://catalog-service:8081`) reach your process too: while its container is stopped, a small stand-in container (`<project>-<service>-local`, the gateway's Traefik image) has its names on its networks and its published ports, and passes them on to `local_port`. It goes away before the container starts again, and with the stack. It needs `switch: true`, a Traefik gateway and one known port (the route's, or the only one the service exposes). A Java client may keep the old address for up to 30 seconds.
- **Your process has to listen beyond localhost** where Docker does not reach it there (Docker Engine on Linux): `vite --host`, no `server.address=127.0.0.1`. If something listens on `local_port` and Docker cannot reach it, the container goes on, and Rıhtım says so.
- **Kafka from the IDE.** A broker that advertises only its container's name (`PLAINTEXT://kafka:9092`) sends clients on your machine to a name they cannot resolve. Rıhtım uses the listener that advertises `localhost`, if there is one; otherwise it adds one (`RIHTIM`) through the container's environment, published on `127.0.0.1` only. A listener with a login or TLS is left as it is, and the Switch tab says so. `host_port: 0` on the broker keeps it all off.
- What you set on the **Switch** tab is kept in Rıhtım's own settings; no file of the project, nor `rihtim.yaml`, is written. The files of a workspace change only when you edit them (the **Files** and **YAML** tabs, **Configuration**).
- The service's **Switch** tab lists the steps: the switch, the environment for your run configuration (the other services on `localhost`, mounted files at their place on your machine, the port), and what you have to enter yourself.
- When `dashboard_port` is set, Rıhtım exposes a dedicated `rihtim-api` entrypoint (`:18080`, bound to `127.0.0.1` only) without modifying the project's `api.insecure` setting.
- Configure per-route `router:` options (`entrypoints`, `tls`, `middlewares`) when using HTTPS or custom middleware chains.

### Traefik Studio

**Open Traefik Studio** on the gateway's page (also in `Ctrl+K`) shows the traffic of the workspace's Traefik gateway and manages extra routes on it. Routes, captures, traces and sending requests need the local Docker engine.

**Traffic.** Studio reads the gateway's JSON access log from its container output. Turn on **Routes & tools → Log requests** (or set `gateway.static.accessLog.format: json`, without `filePath`). It starts with the last 200 lines, reads on every 2 seconds and keeps 5,000 requests; percentiles, error rates and the map cover only those. Very heavy traffic and log rotation can leave gaps, and not every gap can be detected. Query strings are dropped. When a service does not answer in time, Traefik logs `504` as the origin status too: it is not an answer of the service. A request retried by the `retry` middleware is one row with its last attempt; the failed attempts are not shown, and Traefik's own retry count is not reliable (v3.6 logs `0`). **Keep paths on this device** stores the history unencrypted in the app's local storage.

**Routes.** A route matches a path prefix and optionally a host, method and header, and the higher priority wins. The window names the modes by what they do; in the YAML and in `studio.json` they are:

| Mode | What it does |
|---|---|
| `docker` / `ide` | **Docker container**, **This computer (IDE)**: the service's container, or always `local_port` on this computer. |
| `split` | **Split between two services**: sends the given percentage to a second service. |
| `mirror` | **Copy to a second service**: copies the given percentage of `GET` or `HEAD` requests to a second service; its answers are discarded. |
| `mock` / `chaos` | **Fixed answer (mock)**, **Delays and errors**: answers with a fixed response, or delays requests and fails a percentage of them, for 1–3600 seconds. |
| `inspect` | **Record bodies**: keeps JSON bodies up to 16 KiB per direction, 50 records, for five minutes in memory. Fields with well-known secret names are masked; other personal data is not. |

- **The switch works as without Studio.** When a service with `switch: true` opens its `local_port` on this computer, its container stops, and comes back when the port closes. Routes to its container (every mode except **This computer** and mock) go to this computer meanwhile, as the service's own route does. A service that should run in both places needs `switch: false`.
- `rihtim down` (**Stop** in the app) and a reset take the routes off, so that a forgotten one does not go on after the next start. **History** keeps them: **Load as draft** and **Apply** put them back. The access log and tracing settings stay. An older Rıhtım drops the routes from the gateway when it starts the workspace.
- The time of a timed route starts when you press **Apply**, before the containers are ready: very short ones may be over by then. The route's title says until when it works, or that its time is over: requests then go where they went before. **Restart the timers** (or applying a change) starts the time again.
- Closing Rıhtım does not end a timed route: a mock, chaos or inspect route stays on the gateway until its time is over (an hour at most). To end it sooner, remove the route or untick **On** and press **Apply** before closing.
- With **Allow CORS from** and a method, the route also answers that method's preflight. A route that matches a header does not: browsers do not send the header's value in a preflight.
- TLS on `localhost` names uses a self-signed certificate valid for 90 days. Rıhtım never adds it to a trust store, so browsers warn.
- Traefik v2.11, v3.6 and v3.8 are tested. Jaeger tracing needs v3. Traefik v3.0 cannot talk to Docker 29, so middlewares from labels (`@docker`) do not work with it there; the other routes do.
- With `gateway.dashboard_port` set, applying checks the routes in Traefik and restores the previous settings if they are not live. On an engine where many containers start and stop, Traefik can take long to see middlewares from labels (`@docker`), so routes with one are waited for up to 30 seconds instead of 12. If a correct change is still taken back, apply again when it is calmer, or define the middleware in a file. Without it nothing is verified, and the app says so.
- When a rule no longer fits `rihtim.yaml` (its service was renamed or removed), the workspace starts without that rule and says so; fix it in Studio and apply. Applying a rule that does not fit is refused.
- Settings and the last 10 revisions are plain text in `.rihtim/studio.json`. Do not put real secrets in header values or mock bodies.

**Requests.** Repeating a logged request sends its method and path only, without the original query, headers or body. The request builder sends what you write; collections keep only method, host and path.

**Traces.** **OTLP → Jaeger** starts a Jaeger container on a free `127.0.0.1` port. The gateway's own spans appear at once; services appear only if they are instrumented themselves.

---

## Rıhtım's Generated Override

Rıhtım writes only minimal additions into `.rihtim/generated/override.yaml`:
- Disabled services (`profiles: [rihtim-off]`) and dropped `depends_on` references to them
- Gateway static config, ports, and the `switch` container
- `host.docker.internal` mapping
- App-overridden environment variables, alternate image tags, and Git branch builds

Requires **Docker Compose ≥ 2.27** (`!override`/`!reset` tags and accurate `env_file` resolution in `include`/`extends`).
