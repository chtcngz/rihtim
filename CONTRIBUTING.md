# Contributing to Rıhtım

Thanks for your interest in contributing to Rıhtım!

## Prerequisites

- **Go 1.26+**
- **Docker** with **Docker Compose ≥ 2.27** (integration tests validate generated Compose files with `docker compose`)
- On **Linux** (for `rihtim-desktop`): `libgtk-3-dev` and `libwebkit2gtk-4.1-dev`

## Building & Testing

```bash
# Run vet and unit/integration tests
go vet ./internal/... ./cmd/rihtim
go test ./internal/...

# Build CLI
go build -o bin/rihtim ./cmd/rihtim

# Embed native Linux relays for Docker chaos tests before building the desktop app.
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "internal/lab/relaybin/linux-$arch" ./cmd/rihtim-relay
done

# Build desktop app (pick your platform)
go build -tags desktop,production -ldflags "-H windowsgui" -o bin/rihtim-desktop.exe ./cmd/rihtim-desktop  # Windows
go build -tags desktop,production,webkit2_41 -o bin/rihtim-desktop ./cmd/rihtim-desktop                      # Linux
CGO_LDFLAGS="-framework UniformTypeIdentifiers" go build -tags desktop,production -o bin/rihtim-desktop ./cmd/rihtim-desktop  # macOS
```

## Pull Requests

1. Fork the repository and create a branch from `main`.
2. Keep changes focused and add tests for new behavior or bug fixes.
3. Run `go vet ./internal/... ./cmd/rihtim` and `go test ./internal/...` before opening a PR.
4. Use [Conventional Commits](https://www.conventionalcommits.org/) for commit/PR titles (for example `fix(desktop): ...`, `feat(cli): ...`, `docs: ...`). Our CI workflow automatically cuts a minor release on `feat:` commits and a patch release otherwise.

## Reporting Issues

- For bugs, please use the **Bug Report** issue template and include your OS, Docker/Compose versions, and reproduction steps.
- For feature ideas, use the **Feature Request** template.
- For security vulnerabilities, see [SECURITY.md](SECURITY.md).
