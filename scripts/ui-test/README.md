# Rıhtım UI tests

Drives the real desktop app on Windows (and datacc inside it) and decides pass or fail by itself.
Everything it makes (settings, workspace, containers, volumes) is its own and is removed at the end.
It uses no mouse or keyboard; the clipboard is kept and put back.

Needs: Windows, Node 22+, Go, Docker with Compose, `npm install` in this folder.

```powershell
node build.mjs <rihtim source folder> ui-test.exe     # GO=<path to go.exe> when Go is not on PATH
node run.mjs --exe ui-test.exe                        # everything
node run.mjs --exe ui-test.exe --category redis       # one category and the core set
node run.mjs --exe ui-test.exe --git origin/main..HEAD --repo-dir <repo> --repo rihtim   # what a change touches
node run.mjs --list --changed web/src/components/ResultsGrid.tsx --repo datacc           # only say what would run
```

- `map.json`: which source paths touch which category. No rule for a file: everything runs.
- `scenarios/<category>.mjs`: `{ name, run(S), after(S)?, limit?, known? }`; `known` marks a fault that is
  not fixed yet. It still fails; when it passes, the runner says to take the mark off.
- `lib.mjs`: the helpers (`S.open`, `S.datacc`, `S.sql`, `S.windows`…). `windows/`: native dialogs and the clipboard.
- `impact.test.mjs`: `node --test impact.test.mjs`.

Results: `out/results.json` and `out/shots/FAIL-*.png` under the root folder (`--keep` leaves it).
