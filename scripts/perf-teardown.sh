#!/usr/bin/env bash
# perf-teardown.sh: removes what perf-setup.sh made, and nothing else.
#
# Only resources labelled rihtim-perf-test=true are removed: containers (with their anonymous
# volumes), then networks, volumes and images. Each list comes from a label filter of the engine
# itself; nothing is matched by name. The base images the test images were built on (alpine...) are
# the developer's and stay. Run it as often as you like: with nothing labelled it does nothing.
set -uo pipefail

LABEL="rihtim-perf-test=true"
WORK=${PERF_WORK:-"${TMPDIR:-/tmp}/rihtim-perf"}

say() { printf '\033[36m[perf-teardown]\033[0m %s\n' "$*"; }

# Each id is checked once more right before removal: still labelled, or it is skipped.
labelled() { # kind id
  [ "$(docker "$1" inspect --format "{{index .Config.Labels \"rihtim-perf-test\"}}" "$2" 2>/dev/null)" = "true" ]
}
labelled_plain() { # kind id: networks and volumes keep their labels at the top level
  [ "$(docker "$1" inspect --format "{{index .Labels \"rihtim-perf-test\"}}" "$2" 2>/dev/null)" = "true" ]
}

mapfile -t cs < <(docker ps -aq --no-trunc --filter "label=$LABEL")
say "containers: ${#cs[@]}"
batch=()
for id in "${cs[@]}"; do
  labelled container "$id" && batch+=("$id")
  if [ ${#batch[@]} -ge 25 ]; then docker rm -f -v "${batch[@]}" >/dev/null; batch=(); fi
done
[ ${#batch[@]} -gt 0 ] && docker rm -f -v "${batch[@]}" >/dev/null

mapfile -t ns < <(docker network ls -q --no-trunc --filter "label=$LABEL")
say "networks: ${#ns[@]}"
for id in "${ns[@]}"; do
  labelled_plain network "$id" && docker network rm "$id" >/dev/null
done

mapfile -t vs < <(docker volume ls -q --filter "label=$LABEL")
say "volumes: ${#vs[@]}"
for id in "${vs[@]}"; do
  labelled_plain volume "$id" && docker volume rm "$id" >/dev/null
done

mapfile -t is < <(docker images -q --no-trunc --filter "label=$LABEL" | sort -u)
say "images: ${#is[@]}"
for id in "${is[@]}"; do
  labelled image "$id" && docker rmi -f "$id" >/dev/null
done

[ -d "$WORK" ] && rm -rf "$WORK"

left=$(( $(docker ps -aq --filter "label=$LABEL" | wc -l) + $(docker network ls -q --filter "label=$LABEL" | wc -l) \
  + $(docker volume ls -q --filter "label=$LABEL" | wc -l) + $(docker images -q --filter "label=$LABEL" | wc -l) ))
if [ "$left" -ne 0 ]; then
  say "left behind: $left labelled resources (run again, or see docker ... ls --filter label=$LABEL)"
  exit 1
fi
say "clean: no resource labelled $LABEL is left"
