# Performance, stress and correctness tests

Test tooling only: nothing here is part of the app, and nothing here changes the app's code.

| File | What it does |
| --- | --- |
| `../perf-setup.sh` | Builds an overloaded workspace on the active engine: 6 compose stacks (50 running), 6 log-heavy containers (~300 lines/s each, ANSI and long JSON, stdout + stderr), 6 crash loops, 30 exited, 32 volumes, 16 custom networks, 12 images with 3 tags each. Every resource is labelled `rihtim-perf-test=true`. Uses only images already present locally. |
| `../perf-teardown.sh` | Removes every resource labelled `rihtim-perf-test=true`, and only those (each id is checked again right before removal). |
| `harness/` | Go program that drives `internal/docker` (the collector, log following, container actions, exec, the local-domain proxy) through a counting TCP relay in front of the engine, and writes latencies, Engine API calls by endpoint, connections dialled, goroutines, heap, RSS, CPU and pprof profiles to `out/`. |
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
