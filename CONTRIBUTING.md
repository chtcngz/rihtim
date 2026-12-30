# Contributing to Rıhtım

Thanks for contributing! This page is the standard every change follows, whoever (or whatever tool) writes it.

**In short:** branch from `main`, one topic per pull request, tests with every change, everything in English, a [Conventional Commits](https://www.conventionalcommits.org/) title, green CI, squash merge.

- [Setup](#setup)
- [Where things go](#where-things-go)
- [Workflow](#workflow)
- [Code standards](#code-standards)
- [Tests](#tests)
- [Pull requests](#pull-requests)
- [Reporting issues](#reporting-issues)

## Setup

You need:

- **Go 1.26+**
- **Node.js 22+**, only to run the frontend tests (there is no `npm install`)
- **Docker** with **Docker Compose ≥ 2.27**. Without a running engine the integration tests skip themselves, so start it before you test.
- On **Linux**, to build the desktop app: `libgtk-3-dev` and `libwebkit2gtk-4.1-dev`

```bash
# CLI
go build -o bin/rihtim ./cmd/rihtim

# Desktop app (pick your platform)
go run ./tools/relayimage   # the Chaos Test's relay image, which the desktop app carries inside
go run ./tools/engineagent  # the agent of our own Docker engine, which the desktop app carries too
go run ./tools/enginepackage dist  # only for a release: the file that engine is set up from without internet (needs Docker, 600 MB)
go run ./tools/dataccimage  # datacc's newest image, inside as well (needs internet; without it datacc is downloaded when needed)
go build -tags desktop,production -ldflags "-H windowsgui" -o bin/rihtim-desktop.exe ./cmd/rihtim-desktop  # Windows
go build -tags desktop,production,webkit2_41 -o bin/rihtim-desktop ./cmd/rihtim-desktop                      # Linux
CGO_LDFLAGS="-framework UniformTypeIdentifiers" go build -tags desktop,production -o bin/rihtim-desktop ./cmd/rihtim-desktop  # macOS
```

For Windows icons/manifest, run `go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --out rsrc` inside `cmd/rihtim-desktop` and inside `cmd/rihtim` (the `rihtim` command). A release adds its own version with `--file-version` and `--product-version`.

The app icon (the title bar's anchor) is drawn by [`cmd/rihtim-desktop/icons/make.py`](cmd/rihtim-desktop/icons/make.py): it writes the SVG sources, `winres/icon.ico` (Windows), `winres/icon.png` (Linux window), `winres/icon-tray.png` (the tray, painted in the state's color), `icons/icon.icns` (macOS) and `icons/png/` (Linux sizes). On macOS the release puts the desktop app in `Rihtim.app` with that icon.

The Windows installer is [`installer/windows/rihtim.iss`](installer/windows/rihtim.iss) ([Inno Setup](https://jrsoftware.org/isinfo.php) 6.3+). With both executables in `bin/`, `iscc installer\windows\rihtim.iss` writes it there. CI builds it on every pull request, then installs, updates and uninstalls with it (`installer/windows/test.ps1` silently, `wizard.ps1` through its own screens; both change the account they run in).

Always build into `bin/`, which Git ignores. [`examples/`](examples) has a workspace to try your change on.

## Where things go

| Folder | What | Its tests |
| --- | --- | --- |
| `internal/<package>/` | Application logic, shared by the CLI and the desktop app | `*_test.go` in the same folder, input files in `testdata/` |
| `cmd/rihtim/` | CLI | `cmd/rihtim/*_test.go` |
| `cmd/rihtim-desktop/*.go` | Go side of the desktop app (Wails) | `cmd/rihtim-desktop/*_test.go` |
| `cmd/rihtim-desktop/frontend/` | Desktop UI, plain JavaScript | `cmd/rihtim-desktop/tests/<name>.test.cjs` |
| `docs/guide.md` | User guide | |
| `scripts/perf*` | Load tests ([README](scripts/perf/README.md)) | |
| `installer/windows/` | Windows installer | `test.ps1` and `wizard.ps1` in the same folder, run by CI; `cmd/rihtim-desktop/installer_test.go` |
| `third_party/go-webview2/` | The desktop window's WebView2 binding with our fixes ([README](third_party/go-webview2/README.md)), used through `go.work` | `*_test.go` in the same folder, on Windows |
| `tools/` | Development and CI tools | `*_test.go` in the same folder |

Logic belongs in `internal/`; keep `cmd/` thin.

## Workflow

1. For anything larger than a small fix, open or pick an issue first and say you are working on it, so that two people don't build the same thing.
2. Branch from an up-to-date `main`: in this repository if you have write access, in your fork otherwise. Name the branch `<type>/<short-topic>`, with the same types as titles: `feat/export-images`, `fix/paused-ports`.
3. Make the change together with its tests.
4. Run the [checks](#tests) and open a pull request against `main`.

Nobody pushes to `main` directly: **every push to `main` publishes a release**.

### Titles

Pull request titles and commit messages are written as `type(scope): what changes`, for example `fix(desktop): Ctrl+T always opens the terminal inside Rıhtım`.

| Type | For | Release when merged |
| --- | --- | --- |
| `feat` | Something new for the user | Minor |
| `fix` | A bug fix | Patch |
| `perf` | Same behavior, faster or lighter | Patch |
| `refactor` | Same behavior, different code | Patch |
| `docs`, `test`, `ci`, `chore` | Nothing changes in the app | Add `[skip release]` to the end of the title |

The scope is the part that changes, such as `desktop`, `cli`, `editor`, `extensions`, `stack` or `ci`. Leave it out if the change is everywhere.

## Code standards

**Language.** Code, comments, test names, commits, pull requests and docs are in English. `CLAUDE.md` is the exception. The UI is in English and Turkish, see below.

**Go**

- Format with `gofmt`.
- Every package starts with a `// Package x ...` comment. Comments say why, or what the code can't show by itself.
- Return errors with their context, wrapped with `%w`: `fmt.Errorf("docker compose config: %w", err)`. The user reads these messages, so say what went wrong and, where possible, what to do.
- The app runs on Windows, macOS and Linux. Build paths with `filepath.Join`, and put code for one system in `_windows.go`, `_linux.go`, `_darwin.go` or build-tagged files.
- Run `docker` and `git` through `internal/run`, which handles the environment and hides console windows on Windows. Don't depend on other command-line tools the user may not have (`openssl`, `grep`...); do it in Go.
- Ask in an issue before you add a dependency.

**Frontend**

- Plain JavaScript: no framework, no bundler, no package manager. Third-party files go in `frontend/vendor/`; nothing loads from a CDN, because the app works offline.
- A new `.js` file starts with `"use strict";` and gets its `<script>` line in `index.html`.
- Put any value that goes into HTML through `esc()`.

**UI text**

- Frontend: write `__("Started {0} services", n)` and add the Turkish to `frontend/i18n-tr.js`.
- Go (tray, notifications, dialogs): use `i18n.T` or `i18n.F` and add the Turkish to `internal/i18n/tr.go`.
- Don't translate names such as Docker, Kafka or Traefik. A frontend text with no Turkish fails the tests. If you don't speak Turkish, add your best attempt and say so in the pull request.

**Never commit** secrets, `.env` files, build output or IDE settings.

## Tests

Every feature and every fix comes with a unit or integration test. For a bug, first write the test that fails because of it, then fix it. Don't skip, disable or loosen a test to get green; skip only for something the machine really lacks (no Docker, not Windows).

Run all of these before you open a pull request:

```bash
gofmt -l .    # lists unformatted files: must print nothing
go vet ./internal/... ./cmd/relay ./cmd/rihtim ./cmd/rihtim-desktop ./tools/...
go test ./internal/... ./cmd/relay ./cmd/rihtim ./cmd/rihtim-desktop ./tools/...
node --test 'cmd/rihtim-desktop/tests/*.test.cjs'
```

While you work, a single test is faster:

```bash
go test ./internal/stack -run TestInstallFresh -v
node --test cmd/rihtim-desktop/tests/logs.test.cjs
```

Some tests against real services are behind the `e2e` build tag and CI doesn't run them. If you change `internal/plugins` or `internal/explorer`, run them too: `go test -tags e2e ./internal/plugins ./internal/explorer`.

**Performance.** If you touch a hot path, a loop, I/O, concurrency, caching, Docker calls or startup, also run the [load test](scripts/perf/README.md) before and after your change and put both results in the pull request. If you can't run it, say so there and a maintainer will.

## Pull requests

- One topic per pull request. Unrelated cleanups go in their own.
- Fill in the template: what changes and why, the issue it closes, which tests you added. Add a screenshot for anything visible.
- Update `docs/guide.md` or `README.md` when what the user sees or does changes.
- Open it as a draft while it isn't ready for review.
- You are responsible for all the code you submit, including code an AI tool wrote: read it, run it, and be able to explain it. AI tools follow [CLAUDE.md](CLAUDE.md) as well.

CI must be green before a merge:

| Check | Fails when |
| --- | --- |
| `test-gate` | A Go file isn't formatted with `gofmt`; `go vet` or a test fails; Go or frontend code changed without a test of its kind; total Go coverage drops by more than 0.1 points |
| `build` | A test fails, or the app doesn't build on Windows, macOS or Linux |

If a change really needs no test (comments, a rename, a refactor), say why in the description and ask a maintainer for the `no-tests-needed` label.

A maintainer reviews and **squash merges**, with the pull request's title as the commit title. Answer review comments with new commits rather than a force-push, so that the reviewer sees what changed.

## Reporting issues

- **Bugs:** use the **Bug Report** template, with your OS, Docker and Compose versions and the steps to reproduce.
- **Ideas:** use the **Feature Request** template.
- **Security vulnerabilities:** never in a public issue, see [SECURITY.md](SECURITY.md).
