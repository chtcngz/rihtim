# Performance, stress and correctness tests

### Traefik Studio on Windows

Run `node scripts/perf/studio.mjs` from the repository root with Node 22+, Go, PowerShell 7 (`pwsh`), WebView2 and Docker Desktop available. The local Docker engine needs the `traefik:v3.6` image. This standalone test uses two temporary loopback gateways, a separate profile and a Go build overlay that drives the real desktop UI. It does not need the general performance setup. It compares 4,000 requests with Studio closed and open, then sends another 1,600 to check retention.

`node scripts/perf/studio-ui.mjs` (same needs, and the `node:22-bookworm-slim`, `docker:27-cli` and `jaegertracing/all-in-one:1.76.0` images) is not a load test: it works Studio's management window as a person does, on a temporary workspace.

Test tooling only: nothing here is part of the app, and nothing here changes the app's code.

| File | What it does |
| --- | --- |
| `../perf-setup.sh` | Builds an overloaded workspace on the active engine: 6 compose stacks (50 running), 6 log-heavy containers (~300 lines/s each, ANSI and long JSON, stdout + stderr), 6 crash loops, 30 exited, 32 volumes, 16 custom networks, 12 images with 3 tags each. Every resource is labelled `rihtim-perf-test=true`. Uses only images already present locally. |
| `../perf-teardown.sh` | Removes every resource labelled `rihtim-perf-test=true`, and only those (each id is checked again right before removal). |
| `harness/` | Go program that drives `internal/docker` (the collector, log following, container actions, exec, the local-domain proxy) through a counting TCP relay in front of the engine, and writes latencies, Engine API calls by endpoint, connections dialled, goroutines, heap, RSS, CPU and pprof profiles to `out/`. |
| `snapshot/` | Go program that takes and restores a snapshot of a large volume it makes (`go run ./scripts/perf/snapshot -gb 15`, about three times that in free disk), kills a restore halfway twice and checks that every file is as before. Prints times and memory. Needs none of the setup. |
| `dbbackup/` | Go program that runs pgbench on a PostgreSQL of its own, alone and while it is backed up (`go run ./scripts/perf/dbbackup`), and prints both speeds, the time, the size and the memory taken. Needs none of the setup. |
| `activity/` | Go program that runs pgbench on a PostgreSQL of its own, alone and while it is read as the Performance screen does (`go run ./scripts/perf/activity`), and prints both speeds and the time of one read with few and with 90 connections. Needs none of the setup. |
| `pageprobe/` | Go program that loads a page and its files with and without the relay the Frontend tab puts in front of a service, and feeds it a page that fails in a loop (`go run ./scripts/perf/pageprobe`). Needs neither Docker nor the setup. `page.mjs` beside it measures in Chromium what the script costs the page itself. |
| `logsearch/` | Go program that searches the whole log of a container of its own (`go run ./scripts/perf/logsearch -lines 2000000`) as the log view's filter does, and jumps to a line of it. Prints times, CPU and memory. Needs none of the setup. |
| `ui-cdp.mjs`, `ui-stub.js` | Measures the window over CDP: time to the container list, paint times, long tasks, input lag of the filter, JS heap of a heavy log, tab switching. Wails passes WebView2 its own browser arguments, so the app's debugging port cannot be turned on from outside; `--bench` serves the real frontend files to Edge/Chrome instead, with `ui-stub.js` replaying data the harness's `capture` scenario took from the real engine. |

```bash
scripts/perf-setup.sh
go build -o harness.exe ./scripts/perf/harness
./harness.exe -out scripts/perf/out -scenario all          # startup,api,logs,bulk,cancel,proxy,soak,execlife
./harness.exe -out scripts/perf/out -scenario capture
node scripts/perf/ui-cdp.mjs --bench "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe" scripts/perf/out 180
scripts/perf-teardown.sh
```

Notes:

- The harness's goroutine counts include the relay's own (about 4 per open engine connection).
- The bulk scenario removes two of the test containers with `docker rm -f` on purpose.
- The app removes leftover log-size helper containers (`rihtim.helper=log-size`, stopped) once per engine client; they are not labelled for teardown.

## Automated runs (GitHub Actions)

`.github/workflows/perf.yml` runs all of the above on the self-hosted runner in WSL Ubuntu on the
developer's machine (`runs-on: [self-hosted, rihtim-wsl]`), one run at a time:

- **By hand:** Actions > perf > Run workflow, on any branch. Scenario, soak and log durations, the UI
  bench, the baseline run and failing on a regression can be chosen.
- **Pull requests:** add the label `perf`; it runs again on every push while the label is there. Pull
  requests from forks never run on the runner.
- It never runs by itself otherwise. A run started by hand on `main` is the baseline later runs are
  compared with: start one after merging changes that should move the numbers.

Each run tears down leftovers first, builds the workspace, runs the harness, tears down again (always),
then `compare.mjs` compares `results.json` (and `ui-results.json`) with the latest successful main run's
`perf-results` artifact. The report goes to the job summary and, on a pull request, to one comment that
is updated in place. Results and profiles are kept as the `perf-results` artifact for 90 days.

```bash
node scripts/perf/compare.mjs <baseline-dir> <current-dir> report.md [--fail-on-regression]
node --test scripts/perf/compare.test.mjs   # its tests; the workflow runs them first
```

A change is a regression when it is worse by more than 20 % (`PERF_THRESHOLD=0.2`) and by more than the
noise floor of its unit (5 ms, 2 MB, 5 goroutines, 10 requests). Mismatched snapshots, skipped log lines
and shells left running are reported as correctness failures.

**Runner setup (once):** inside WSL, as the user the other runners run as:

```bash
bash scripts/perf/runner/setup-wsl-runner.sh
```

It copies an installed runner (no download), registers it as `rihtim-wsl` with a token from `gh.exe`
on Windows (or `RUNNER_TOKEN`), and installs the systemd service (asks sudo). Docker Desktop's WSL
integration has to be on for the distro. The UI bench needs Chrome/Chromium in WSL, or `PERF_BROWSER`
in the runner's `.env`; without one it is skipped.
