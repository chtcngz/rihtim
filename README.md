# ⚓ Rıhtım

[![Build](https://github.com/chtcngz/rihtim/actions/workflows/build.yml/badge.svg)](https://github.com/chtcngz/rihtim/actions/workflows/build.yml)
[![Release](https://img.shields.io/github/v/release/chtcngz/rihtim)](https://github.com/chtcngz/rihtim/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**Run your Docker Compose project, and work on one of its services in your IDE, without the two getting in each other's way.**

Rıhtım is a desktop app and a CLI for Windows, macOS and Linux. Your Compose files stay as they are.

![A workspace in Rıhtım: its services on the left, the logs of one of them on the right](docs/images/workspace.webp)

## What it does

### Moves a service between Docker and your IDE

Start a service in your IDE and the gateway sends its requests there within seconds, while its container stops. Stop it and the container comes back shortly after. No port clashes, no two Kafka consumers sharing one group.

![A service that runs on the developer's machine while its container is stopped](docs/images/ide-switch.webp)

### Opens your databases and brokers

PostgreSQL, Redis, Kafka and NATS open in [datacc](https://github.com/chtcngz/datacc) with one click, usually already signed in. It comes inside Rıhtım and works offline.

![Kafka messages of a running service, inside Rıhtım](docs/images/datacc.webp)

### Manages Docker

Containers, images, volumes, networks, logs, terminals, disk use and registries in one place, for everything that runs in Docker, with or without a workspace.

![Docker overview: CPU, memory, containers, disk and quick links](docs/images/docker.webp)

### Shows how the services fit together

A dependency map, plus an API explorer, chaos tests, snapshots and live database backups.

![Dependency map of a workspace](docs/images/dependency-map.webp)

### Shows what a service is busy with

Connections and slow queries of each service on PostgreSQL, and who waits for whom. A Spring Boot service also shows its health and memory, and its log levels can be changed while it runs. More in the [guide](docs/guide.md#performance).

## Install

Download the file for your system from the [latest release](https://github.com/chtcngz/rihtim/releases/latest). Each holds the desktop app and the CLI.

| System | File | |
|---|---|---|
| Windows | `rihtim-windows-amd64-setup.exe` | Installer: for your user only, no administrator rights |
| Windows, portable | `rihtim-windows-amd64.zip` | Unzip and run, nothing is installed |
| Linux | `rihtim-linux-amd64.zip` | Unzip and run |
| macOS | `rihtim-macos-arm64.zip` | Unzip and run; may be added a little later than the others |

Windows may warn about an unknown publisher, as the files are not signed: **More info → Run anyway**.

You need Docker with **Docker Compose 2.27 or newer**. On Linux the desktop app also needs WebKitGTK 4.1 (`libwebkit2gtk-4.1`).

Only the CLI, with Go 1.26 or newer:

```bash
go install github.com/chtcngz/rihtim/cmd/rihtim@latest
```

## Quick start

**In the app:** open the workspace menu at the top left, choose **New workspace…** and pick your project's folder. Then press **Start all**.

**In the terminal:**

```bash
rihtim import ~/projects/shop   # make a workspace
rihtim -C shop up               # start it
```

This works on a copy, so your project's folder is not touched, and the data the project already has in Docker is kept. To use the project from its own folder instead, choose **Open a ready project…**, or add `--link`.

**To run a service in your IDE,** tell Rıhtım which port it listens on, on the service's **Switch** tab (kept in Rıhtım's own settings) or in `rihtim.yaml`:

```yaml
services:
  api:
    local_port: 8081   # where it listens in your IDE
    switch: true       # stop its container meanwhile
```

**No project at hand?** Clone this repository and try [`examples/playground`](examples/playground): a small shop whose databases, Kafka and NATS keep filling, made to try every part of Rıhtım on. `rihtim -C examples/playground up` starts it.

## Learn more

| | |
|---|---|
| [Guide](docs/guide.md) | The app in detail: workspaces, Docker, datacc, tools, the gateway |
| [Reference](docs/reference.md) | `rihtim.yaml`, all CLI commands, exporting a workspace |
| [Contributing](CONTRIBUTING.md) | Building from source, tests, pull requests |
| [Security](SECURITY.md) | Reporting a vulnerability |

Licensed under the [MIT License](LICENSE).
