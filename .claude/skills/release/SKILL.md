---
name: release
description: Publish a new version of Rıhtım, or of datacc and then Rıhtım, and check what came out. Use when asked to release or publish a version, when deciding whether a merge should release, or when a release run failed or lacks its macOS file.
---

# Releasing

**Every release needs the owner's OK, for that release.** An OK to merge is not one, and neither is the OK of the last release.
Published versions reach people, and datacc installs itself on their computers.

How it works is in the header of [build.yml](../../../.github/workflows/build.yml): each push to `main` releases, unless its
title ends with `[skip release]`. The next version is minor when a `feat` came since the last tag, otherwise patch.

So the daily rule: a pull request merges with `[skip release]` in the squash commit's **title**, unless it is the one that releases.

## 1. Before

```bash
git fetch --tags origin main
git log --format=%s $(git tag --list 'v*' | sort -V | tail -1)..origin/main     # what goes out; release notes are these titles
gh api 'repos/chtcngz/rihtim/pulls?state=open' --jq '.[] | "\(.number) \(.title)"'
gh api 'repos/chtcngz/rihtim/actions/runs?branch=main&per_page=5' --jq '.workflow_runs[] | "\(.id) \(.name) \(.status) \(.conclusion) \(.display_title)"'
```

- `main` is green. If a test fails there, find out why; do not hope that the release run passes.
- All categories of the screen tests passed on Windows for this `main` (skill `ui-test`).
- Tell the owner what goes out, what was not tried, and which version it will be. Then wait for the OK.

## 2. datacc first

Rıhtım carries the newest **published** datacc inside, taken while it is built. A datacc published afterwards is not in it.

1. In `chtcngz/datacc`, merging to `main` publishes nothing: it opens or updates the pull request `chore(main): release X.Y.Z`.
   "datacc has a new version" may mean only that; check.
2. A new datacc installs itself in Rıhtıms that are already out. It must work with those too, not only with the coming one.
   Try it before the merge: on a branch at the last release's tag, a temporary step in `ui-test.yml` before the programs are built,
   `docker build --build-arg VERSION=X.Y.Z -t getccapps/datacc:latest "https://github.com/chtcngz/datacc.git#main"`, and a run with that
   tag as `inputs[ref]` and the categories `datacc,postgres,redis,kafka-nats,settings` (about 25 minutes). Leave `cleanup` out: it puts
   the published datacc back, and the tests after it run against that. To try it in all categories, embed it instead: a job pushes that
   image to a registry of its own (`localhost:5000`), `tools/dataccimage` reads it there, and its two files go into the tested source.
3. With the OK, merge that pull request. Publishing takes about 9 minutes. Cancelling that run does not stop it: its jobs have `always()`.
4. Go on only when this names the new version:

```bash
go run ./tools/dataccimage      # "datacc X.Y.Z (linux/amd64) from …"
```

For some minutes after a datacc release its exe files are missing: `ui-test` then fails at "The programs" with
"no assets to download". Run it again once the release has them.

Skip this part when datacc has nothing new.

## 3. Rıhtım

1. Merge the last pull request, squash, with a title **without** `[skip release]`. When all is merged already, a small real
   one (docs, say) does it. Its type does not matter: a `feat` since the last tag makes it minor.
2. **Merge nothing else until the release run has started its builds.** Runs on `main` wait for one another, and a newer
   waiting run replaces the older: a `[skip release]` merge right after can take the place of the release, and nothing comes out.
   If that happened, run the cancelled run again.
3. An older run that waits only for a macOS machine holds the release up. That leftover run, of a `[skip release]` merge, may be cancelled.
4. Do not push a tag for a normal release: the run makes it.

## 4. Check what came out

Windows and Linux come first; `rihtim-macos-arm64.zip` is added later by the same run. Don't wait for it.
So is `rihtim-docker-engine-<Docker>-windows-amd64.zip` (520 MB, a few minutes later), from which the own engine is set up
without internet. If its job `release-engine-package` failed, re-run the failed jobs: without the file the window leads to nothing.

```bash
V=v0.0.0                                                        # the new version
R=repos/chtcngz/rihtim; mkdir -p /tmp/$V && cd /tmp/$V
gh api $R/releases/tags/$V --jq '.assets[] | "\(.id) \(.name) \(.digest) \(.size)"' | tee files
while read -r id name digest size; do
  gh api -H 'Accept: application/octet-stream' $R/releases/assets/$id > "$name" </dev/null
  echo "${digest#sha256:}  $name" | sha256sum -c
done < files
unzip -qo rihtim-linux-amd64.zip -d linux && ./linux/rihtim version       # says the new version
unzip -l rihtim-windows-amd64.zip                                         # rihtim.exe and rihtim-desktop.exe
gh api $R/actions/runs/<run>/jobs --jq '.jobs[] | "\(.id) \(.name) \(.conclusion)"'
gh api $R/actions/jobs/<a binaries job>/logs | grep -E 'datacc [0-9]'     # the datacc inside
```

- There: `rihtim-windows-amd64-setup.exe`, `rihtim-windows-amd64.zip`, `rihtim-linux-amd64.zip`, each about as large as in the
  release before.
- The run itself checks the version inside the Windows files, and installs, updates and uninstalls with the installer.

**The macOS file is missing:** GitHub cancels a macOS job that found no machine in about 15 minutes. Once the run has ended, use
"Re-run failed jobs" (`gh api -X POST $R/actions/runs/<run>/rerun-failed-jobs`), **not** "Re-run all jobs": the commit has its
tag by then, and is not released again. A cancelled job gives no notice, so look again after a while.

## 5. Tell

The version with its link, what is new in a few lines a user understands, which files were checked, and what was not: opened on a
real Windows or not, macOS there or not, tried or not.

**Something is wrong with it:** say so at once. The way forward is a fix and the next patch version. Taking a release or its tag
away is the owner's decision.
