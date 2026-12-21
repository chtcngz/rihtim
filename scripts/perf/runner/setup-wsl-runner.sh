#!/usr/bin/env bash
# setup-wsl-runner.sh: registers a GitHub Actions runner for this repository in WSL Ubuntu, next to the
# runners already there (~/.local/share/<name>-actions-runner, a systemd service), so the perf workflow
# (.github/workflows/perf.yml, runs-on: [self-hosted, rihtim-wsl]) has somewhere to run.
#
# Run it inside WSL, as the user the other runners run as:
#
#   bash scripts/perf/runner/setup-wsl-runner.sh
#
# It asks sudo for the service install. The registration token comes from RUNNER_TOKEN, or else from
# the GitHub CLI signed in on Windows (gh.exe api -X POST repos/<repo>/actions/runners/registration-token).
#
# The runner's files are copied from a runner already installed here (bin/ and externals/ only, no
# credentials, no work folder), so nothing is downloaded; the runner updates itself afterwards.
#
# Docker: the runner reaches Docker Desktop through its WSL integration. Turn it on for this distro in
# Docker Desktop > Settings > Resources > WSL integration, then check with: docker info
set -euo pipefail

REPO=${RUNNER_REPO:-chtcngz/rihtim}
NAME=${RUNNER_NAME:-rihtim-wsl}
LABELS=${RUNNER_LABELS:-rihtim-wsl}
DIR=${RUNNER_DIR:-$HOME/.local/share/rihtim-actions-runner}
say() { printf '\033[36m[runner]\033[0m %s\n' "$*"; }

if [ -f "$DIR/.runner" ]; then
  say "already configured in $DIR:"; cat "$DIR/.runner"; echo
  say "to start over: cd $DIR && sudo ./svc.sh stop && sudo ./svc.sh uninstall && ./config.sh remove --token <token>"
  exit 0
fi

# A runner install to copy from.
src=${RUNNER_TEMPLATE:-}
if [ -z "$src" ]; then
  for d in "$HOME"/.local/share/*-actions-runner "$HOME"/actions-runner*; do
    [ -x "$d/bin/Runner.Listener" ] && [ "$d" != "$DIR" ] && { src=$d; break; }
  done
fi
if [ -z "$src" ]; then
  echo "no runner install found to copy from; set RUNNER_TEMPLATE, or unpack actions-runner-linux-x64 into $DIR yourself" >&2
  exit 1
fi
say "copying the runner from $src"
mkdir -p "$DIR"
cp -a "$src/bin" "$src/externals" "$DIR/"
for f in config.sh run.sh run-helper.sh.template env.sh svc.sh safe_sleep.sh runsvc.sh; do
  [ -e "$src/$f" ] && cp -a "$src/$f" "$DIR/"
done
[ -e "$src/run-helper.sh.template" ] && [ ! -e "$DIR/run-helper.sh" ] && cp "$src/run-helper.sh.template" "$DIR/run-helper.sh"

token=${RUNNER_TOKEN:-}
if [ -z "$token" ]; then
  gh=$(command -v gh.exe || true)
  [ -z "$gh" ] && [ -x "/mnt/c/Program Files/GitHub CLI/gh.exe" ] && gh="/mnt/c/Program Files/GitHub CLI/gh.exe"
  [ -z "$gh" ] && { echo "set RUNNER_TOKEN (Settings > Actions > Runners > New self-hosted runner shows one)" >&2; exit 1; }
  say "asking GitHub for a registration token for $REPO"
  token=$("$gh" api -X POST "repos/$REPO/actions/runners/registration-token" -q .token | tr -d '\r')
fi

cd "$DIR"
./config.sh --unattended --replace --url "https://github.com/$REPO" --token "$token" \
  --name "$NAME" --labels "$LABELS" --work _work

say "installing the systemd service (sudo)"
sudo ./svc.sh install "$(id -un)"
sudo ./svc.sh start

if docker info >/dev/null 2>&1; then
  say "docker: $(docker info --format '{{.ServerVersion}} on {{.OperatingSystem}}')"
else
  say "docker is not reachable yet: turn on WSL integration for this distro in Docker Desktop, then: sudo systemctl restart actions.runner.*rihtim*"
fi
say "done: runner $NAME (labels: self-hosted, Linux, X64, $LABELS) for $REPO"
