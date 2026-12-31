---
name: ui-test
description: Write, choose and run the tests of Rıhtım's real window (scripts/ui-test), datacc inside it included. Use when a screen of Rıhtım or datacc changed or gets a new feature, when asked to try something in the real app, on Windows or on a Mac ("Windows'ta dene", "macOS'ta dene"), before a release, or when a screen test fails. Only to see how a screen looks, use the skill screenshots.
---

# Screen tests

`scripts/ui-test` works the real app and says pass or fail by itself. Its [README](../../../scripts/ui-test/README.md)
has every option, the helpers and how to add a test: read it first. This page is the order to work in, and the traps.

A screen test comes on top of the unit tests CLAUDE.md asks for, not in their place.

## 1. What is affected

```bash
cd scripts/ui-test
node run.mjs --list --git origin/main..HEAD --repo-dir ../.. --repo rihtim   # only says what would run, and why
```

For a change in datacc: `--repo-dir <datacc folder> --repo datacc`. While you work, run the affected categories only.
Everything runs before a release, and when shared code or a library changes (a file `map.json` does not know does that by itself).

A new screen or source file needs a line in `map.json`, or each change of it runs all the tests.

## 2. Rehearse on Linux

Takes about two minutes to set up and shows most faults. In a cloud container:

```bash
docker info >/dev/null 2>&1 || (dockerd >/tmp/dockerd.log 2>&1 &)     # installed there, but not started
apt-get install -y libwebkit2gtk-4.1-dev libgtk-3-dev libayatana-appindicator3-dev xvfb
go run ./tools/relayimage && go run ./tools/engineagent && go run ./tools/dataccimage   # from the repository's root
go build -tags dev,webkit2_41 -o /tmp/rdesk ./cmd/rihtim-desktop
(Xvfb :99 >/dev/null 2>&1 &); export DISPLAY=:99
cd scripts/ui-test && npm install --no-audit --no-fund
export CHROMIUM=$(ls -d /opt/pw-browsers/chromium-*/chrome-linux*/chrome | head -1)     # when Playwright's own is missing
node run.mjs --exe /tmp/rdesk --root /tmp/ui --keep --category core                     # once first: it starts the stack
node run.mjs --exe /tmp/rdesk --root /tmp/ui --keep --only "<part of the name>"
```

- Docker Hub answers 429: put `{"registry-mirrors": ["https://mirror.gcr.io"]}` into `/etc/docker/daemon.json` before
  dockerd starts.
- With `--keep` the app stays open. After a change of the frontend, restart the app and the browser; after a change of Go
  code, build again too. Otherwise you test the old one.
- `--keep` also leaves data behind. When a test fails only on a second run, try it with a new `--root`.
- On Linux the dev build has two pages, the window of its own and Chromium's: each follows its own log. Its server can also
  bring `logs:end` before `logs:output`, so the log of a container that ends at once may stay empty there. Neither is a fault.
- Not real on Linux: the window, the tray, the clipboard, file dialogs. Tests of those are for Windows.

## 3. Write the test

Follow "Adding a test" in the README. What goes wrong most:

- **Wait for a state** (`S.until`), never for a time: GitHub's machines are several times slower.
- **Layout is part of the test.** Call `S.layout` with no, little and much data. Nothing may cover content, and controls may
  not move with the amount of data.
- **See it fail once**, against the version before the change or with the checked thing broken. A test that never failed proves nothing.
- **No click on the bare title bar.** It starts moving the window, and the real mouse never lets go: Windows stays in the
  move, and a close sent to the window is lost.
- **`known`** is for a fault that is real and not fixed yet, with what it is. Never use it, or a longer `limit`, to get a run green.
- `after` puts back what the test changed; the next one runs in the same app.
- Real key presses on Windows: `SendKeys` does not bring Alt keys to WebView2. `keybd_event` does, after a real click in the page.
- A file dialog on Windows does not open at all when its default folder does not exist: the app must go through `dialogFolder`.
  A test never sends keys to a dialog; `S.windows("choose", path)` works it.

## 4. Run it on Windows

GitHub's machine has the real window, with Docker in WSL, with Docker Desktop and without Docker:

```bash
gh api repos/chtcngz/rihtim/actions/workflows/ui-test.yml/dispatches -f ref=<branch> \
  -f 'inputs[ref]=<branch>' -f 'inputs[categories]=docker,layout'      # leave categories out for everything (about an hour)
gh api 'repos/chtcngz/rihtim/actions/workflows/ui-test.yml/runs?per_page=5' --jq '.workflow_runs[] | "\(.id) \(.head_branch) \(.status) \(.conclusion)"'
gh api repos/chtcngz/rihtim/actions/runs/<run>/jobs --jq '.jobs[] | "\(.id) \(.name) \(.conclusion)"'
gh api repos/chtcngz/rihtim/actions/jobs/<job>/logs | grep -A1 -E 'FAIL  |[0-9]+ passed'
```

Moving over from Docker Desktop (`beside`: set up beside it, copy, try, remove Docker Desktop) has its own category; alone it runs only
on Docker Desktop's machine and takes about 25 minutes.

The first `ref` is where the tests come from, `inputs[ref]` the app they test. A second run on the same branch cancels the
first, unless their `inputs[parts]` differ (any JSON list, `["a"]`). So all categories are done in about half an hour instead of over an
hour when they are split into three runs. The run's artifact has `report.html` and a picture of each failure.

The three, for `inputs[categories]` with `inputs[parts]` `["a"]`, `["b"]` and `["c"]` (a new category goes into one of them):

- `services,editor,workspace,ready,starts,spring`
- `frontend,performance,datacc,postgres,redis,kafka-nats,http,standalone`
- `docker,tools,settings,layout,cli,cleanup`

Rıhtım's own engine under hard conditions, when its setup, update, helper or agent changed in a way that touches data or the
disk, or how the two sides speak (Disk, Cut and Move take about 15 minutes, Big, Backup and Sleep half an hour, Vpn 5 minutes, Idle nearly five hours):

```bash
gh api repos/chtcngz/rihtim/actions/workflows/ui-test.yml/dispatches -f ref=<branch> -f 'inputs[ref]=<branch>' \
  -f 'inputs[categories]=own-hard' -f 'inputs[parts]=["Disk","Cut"]'      # Big, Disk, Cut, Idle, Sleep, Vpn, Backup, Move
```

Runs with other `parts` do not cancel each other.

**While a run goes on, end the turn**: set one timed check for when it should be over (core about 15 minutes, everything an hour), and
read only the `grep` above. Looking again and again, or waiting for hours in a long conversation, costs more than the run is worth.
Choose the categories with `--list` first, and send all you want to try in one run.

## 5. Run it on a Mac

Same way, workflow `ui-test-macos.yml` (from `main`, or with `ref` a branch that has it). `jobs` is JSON, each its own machine:

```bash
gh api repos/chtcngz/rihtim/actions/workflows/ui-test-macos.yml/dispatches -f ref=<branch> \
  -f 'inputs[jobs]=["released","window","core"]'
```

| Job | What |
| --- | --- |
| `released`, `released-14`, `released-26` | The published Apple silicon file opens and is clicked through on macOS 15, 14, 26 (no Docker there) |
| `window` | Every screen of the real window (WKWebView), and datacc's panels |
| categories, `"docker,tools"` | The tests, with the page in Chromium, on an Intel Mac with colima |

- All categories: `["services,editor,workspace,ready","docker,tools,settings,starts","datacc,postgres,redis,kafka-nats,http,cli","layout,spring,frontend,performance"]`.
- Three to ten times slower than Linux. GitHub cancels a job that finds no machine in 15 minutes: "Re-run failed jobs" once.
- Not while a release is being built: it waits for the same machines. A release does not wait for a trial on a Mac.
- Never tried there: Docker Desktop on a Mac, Docker on Apple silicon. Say so.
- Not a fault there: tests of file dialogs and of the clipboard (they need Windows), `starts empty` and the Performance screen when
  Docker takes over 15 seconds to answer (the picture then says `context deadline exceeded`). Tell those apart by the picture.
- "The job was not acquired by Runner": GitHub has no free Mac, Apple silicon above all. Try at night (UTC), or `released-26`.
- The page leaves a service whose profile is off by itself: turn the profile on first.
- A file filter with two dots (`*.tar.gz`) crashes the app on macOS: dialogs go through `openFileDialog` and `saveFileDialog`.

## On somebody's own computer

- Only when its owner agreed to a trial there.
- **Never `--own-engine`**, and nothing else that prunes, removes images, moves Docker's disk or installs something. Mark a
  scenario that does so `wholeEngine: true`; such a test belongs on GitHub's machine or in the cloud container.
- Touch only containers, volumes and files of the test's own name (`S.name`), and leave none behind: the last run goes
  without `--keep`.
- A locked screen gives SKIP, not a fault: unlock it and run those again.

## When a test fails

1. Read the note under FAIL and the picture `out/shots/FAIL-*.png`; `out/app.log` has the app's own errors.
2. Run that one alone with `--only`. When it passes alone, look at what the tests before it left behind.
3. Decide which is wrong, the app or the test. For the app: first the test (and a unit test) that shows it, then the fix.
4. Say in the pull request what ran where, and what was not tried. A Linux run does not count as tried on Windows.
