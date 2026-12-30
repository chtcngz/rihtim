# Rıhtım UI tests

Drives the real desktop app on Windows (and datacc inside it) and decides pass or fail by itself: no
person and no assistant is needed. Everything it makes (settings, workspace, containers, volumes) is its
own and is removed at the end. It uses no mouse or keyboard; the clipboard is kept and put back.

Needs: Windows, Node 22+, Go, Docker with Compose, Microsoft Edge, `npm install` in this folder.

```powershell
node build.mjs <rihtim source folder> ui-test.exe     # GO=<path to go.exe> when Go is not on PATH
node run.mjs --exe ui-test.exe                        # everything, about half an hour
node run.mjs --exe ui-test.exe --category redis       # one category and the core set
node run.mjs --exe ui-test.exe --only "WHERE"         # the tests with this in their name
node run.mjs --exe ui-test.exe --git origin/main..HEAD --repo-dir <repo> --repo rihtim   # what a change touches
node run.mjs --list --changed web/src/components/ResultsGrid.tsx --repo datacc           # only say what would run
```

More options: `--cli rihtim.exe` (the `cli` tests), `--datacc-dir <folder>` with datacc-browser.exe and
datacc-desktop.exe (the `standalone` tests), `--root`, `--name`, `--port`, `--keep`.

On GitHub: Actions > ui-test > Run workflow (`.github/workflows/ui-test.yml`), for any version and any categories.
On a Mac: `ui-test-macos` there; `macos-window.mjs` walks the screens of the real window.

- Categories: core (always), services, workspace, spring, frontend, ready, starts, cleanup, docker, tools, settings, layout, datacc, postgres, redis,
  kafka-nats, http, standalone, cli.
- `map.json`: which source paths touch which category. No rule for a file: everything runs.
- `scenarios/<category>.mjs`: `{ name, run(S), after(S)?, limit?, known?, sometimes? }`. `known` marks a fault
  that is not fixed yet: the test fails but the run does not. When it passes, the runner says to take the mark
  off. `sometimes`: the fault does not show each time.
- `unless(S)` gives the reason a scenario cannot run here (the tray only on Windows, the disk image only with Docker
  Desktop); it is then skipped and says so. `wholeEngine` can be a reason too.
- `wholeEngine: true` marks a scenario that removes things of the whole engine (all of `cleanup`). It runs only with
  `--own-engine`: on GitHub's machine or an engine of your own, never on a computer somebody works on.
- SKIP: the screen is locked, and Windows then gives no clipboard. Unlock it and run those again.
- `lib.mjs`: the helpers (`S.open`, `S.datacc`, `S.sql`, `S.windows`…). `windows/`: native dialogs and the clipboard.
- `own-hard` is no category of the window: it has Rıhtım's own engine (`internal/ownengine/hard_windows_test.go`) under hard
  conditions on GitHub's Windows: 20 GB of data, a full disk, updates cut short, hours of nothing to do, no internet and no WSL (`Offline`). Never part of
  "all"; see the skill `ui-test`.
- `impact.test.mjs`: `node --test impact.test.mjs`.

Results: `out/report.html` (to read), `out/results.json` and `out/shots/FAIL-*.png` under the root folder
(`--keep` leaves it). Exit code 1 only when a fault that is not known shows.

## On Linux

To rehearse a test before Windows: `go build -tags dev,webkit2_41 -o rdesk ./cmd/rihtim-desktop`, then `node run.mjs --exe rdesk …`
under a display (`Xvfb :99`, `DISPLAY=:99`), with `CHROMIUM=<path>` when Playwright's own is not there. The page and everything
behind it are real; the window, the clipboard and file dialogs are not (only the one for a project's folder is answered).

## Adding a test

1. Put it into `scenarios/<category>.mjs`, an array of scenarios; `run` throws when something is wrong:

```js
{ name: "logs: the filter keeps matching lines", limit: 60, async run(S) {
  await S.open("api");                                        // the service's page
  await S.tab("logs");                                        // a tab of it, by its data-tab
  await S.p.locator("#main input").first().fill("hata");             // S.p: Playwright's page of the app
  await S.until("the line", async () => /hata/.test(await S.txt()), 8); // waits, fails with this name after 8 s
  await S.layout("logs-filtered");                            // nothing covered, cut or off the window: narrow, default, wide
}, async after(S) { /* puts back what it changed */ } }
```

2. A new screen is a new file `scenarios/<category>.mjs` with `export default [ … ]`, a line for the category under
   `categories` in `map.json`, and the source paths that touch it under `repos` there.
3. `node run.mjs --exe ui-test.exe --root <folder> --keep --only "<part of the name>"` runs it alone; with `--keep` the app
   stays open and the next run starts at once.
4. See it fail once: run it against the version before the change, or break what it checks.

Find buttons by role, name or `data-*`, not by class. Look at a screen with no, little and much data. Use only `S.name`'s own
containers. In datacc use `S.datacc("db")` first, then `S.f` (its frame) in place of `S.p`. The test project is `project/`
(web, api, db, redis, kafka, nats and small helpers; siparis and yalin, two Spring Boot services, in the profile "spring"; magaza, yonetim and
eski, a Vue and two React pages with faults in them, in the profile "arayuz");
a service a screen needs is added there.
