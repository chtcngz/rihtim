#!/usr/bin/env bash
# perf-setup.sh: builds an "overloaded workspace" on the active Docker engine for Rıhtım's
# performance, stress and correctness tests (scripts/perf/README.md).
#
# Every resource it makes carries the label rihtim-perf-test=true, and perf-teardown.sh removes only
# resources with that label: nothing the developer already has is touched. Only images that are
# already present locally are used (alpine:3.20, redis:7-alpine, postgres:16-alpine,
# traefik/whoami:v1.10 by default); override them with the variables below.
#
#   scripts/perf-setup.sh            # build it
#   scripts/perf-teardown.sh         # remove it again
#
# What it makes (defaults):
#   6 compose stacks of running services (50 containers: sleepers, HTTP services, workers, redis, postgres)
#   6 log-heavy containers (~300 lines/s each, ANSI colours, long JSON lines, stdout + stderr)
#   6 crash-looping containers (restart: always)
#   30 exited containers (exit 0 and exit 1)
#   32 volumes, 16 custom networks (+ the stacks' own), 12 images with 3 tags each
set -euo pipefail

LABEL_KEY=rihtim-perf-test
LABEL="${LABEL_KEY}=true"
BASE_IMAGE=${PERF_BASE_IMAGE:-alpine:3.20}
HTTP_IMAGE=${PERF_HTTP_IMAGE:-traefik/whoami:v1.10}
REDIS_IMAGE=${PERF_REDIS_IMAGE:-redis:7-alpine}
PG_IMAGE=${PERF_PG_IMAGE:-postgres:16-alpine}
STACKS=${PERF_STACKS:-6}
EXITED=${PERF_EXITED:-30}
VOLUMES=${PERF_VOLUMES:-32}
NETWORKS=${PERF_NETWORKS:-16}
IMAGES=${PERF_IMAGES:-12}
LOG_RATE=${PERF_LOG_RATE:-300} # lines a second, per log-heavy container
WORK=${PERF_WORK:-"${TMPDIR:-/tmp}/rihtim-perf"}

say() { printf '\033[36m[perf-setup]\033[0m %s\n' "$*"; }

for img in "$BASE_IMAGE" "$HTTP_IMAGE" "$REDIS_IMAGE" "$PG_IMAGE"; do
  if ! docker image inspect "$img" >/dev/null 2>&1; then
    echo "perf-setup: image $img is not present locally; pull it first or set PERF_*_IMAGE" >&2
    exit 1
  fi
done

mkdir -p "$WORK"
start=$(date +%s)

# --- images: one tiny image per index (a LABEL-only layer on the base), each with three tags ----------
say "images: $IMAGES x 3 tags"
for i in $(seq 1 "$IMAGES"); do
  printf 'FROM %s\nLABEL %s perf.index=%s\n' "$BASE_IMAGE" "$LABEL" "$i" |
    docker build -q --label "$LABEL" -t "rihtim-perf/img$i:latest" -t "rihtim-perf/img$i:v1.$i" \
      -t "rihtim-perf/img$i:build-$i" - >/dev/null
done

# --- volumes and networks ---------------------------------------------------------------------------
say "volumes: $VOLUMES"
for i in $(seq 1 "$VOLUMES"); do
  docker volume create --label "$LABEL" "rihtim-perf-vol-$i" >/dev/null
done
say "networks: $NETWORKS (10.213.N.0/24, outside the engine's default pools)"
for i in $(seq 1 "$NETWORKS"); do
  docker network create --label "$LABEL" --subnet "10.213.$i.0/24" "rihtim-perf-net-$i" >/dev/null
done

# --- compose stacks -----------------------------------------------------------------------------------
# Each: 4 sleepers, 2 HTTP services (published on random host ports: local domains), 2 workers that
# write a line a second, a named volume; stack 1 also has redis and postgres (the extensions' kind).
labels_block() { printf '    labels:\n      %s: "true"\n' "$LABEL_KEY"; }
for s in $(seq 1 "$STACKS"); do
  f="$WORK/stack$s.yaml"
  {
    echo "name: rihtim-perf-s$s"
    echo "services:"
    for k in 1 2 3 4; do
      echo "  sleeper$k:"
      echo "    image: $BASE_IMAGE"
      echo "    command: [\"sleep\", \"infinity\"]"
      echo "    init: true"
      labels_block
      echo "    volumes: [\"data:/data\"]"
    done
    for k in 1 2; do
      echo "  web$k:"
      echo "    image: $HTTP_IMAGE"
      echo "    ports: [\"80\"]"
      labels_block
    done
    for k in 1 2; do
      echo "  worker$k:"
      echo "    image: $BASE_IMAGE"
      echo "    command: [\"sh\", \"-c\", \"i=0; while :; do i=\$\$((i+1)); echo \\\"worker$k tick \$\$i\\\"; sleep 1; done\"]"
      echo "    init: true"
      labels_block
    done
    if [ "$s" = 1 ]; then
      echo "  redis:"
      echo "    image: $REDIS_IMAGE"
      echo "    ports: [\"6379\"]"
      labels_block
      echo "  postgres:"
      echo "    image: $PG_IMAGE"
      echo "    environment: {POSTGRES_PASSWORD: perf-test-only, POSTGRES_DB: perf}"
      echo "    ports: [\"5432\"]"
      labels_block
    fi
    echo "volumes:"
    echo "  data:"
    labels_block
    echo "networks:"
    echo "  default:"
    labels_block
  } >"$f"
done

# Log-heavy containers and crash loops: their own stack.
f="$WORK/stack-noisy.yaml"
{
  echo "name: rihtim-perf-noisy"
  echo "services:"
  for k in 1 2 3 4 5 6; do
    echo "  logger$k:"
    echo "    image: $BASE_IMAGE"
    echo "    init: true"
    labels_block
    echo "    environment: {RATE: \"$LOG_RATE\", ID: \"$k\"}"
    # awk writes RATE/10 lines every 100 ms: coloured levels, every 7th a long JSON record, every
    # 5th to stderr.
    cat <<'EOF'
    command:
      - sh
      - -c
      - |
        awk -v rate="$$RATE" -v id="$$ID" 'BEGIN {
          srand(id); per = int(rate / 10); if (per < 1) per = 1;
          split("INFO WARN ERROR DEBUG", lv, " "); split("32 33 31 36", col, " ");
          pad = ""; for (p = 0; p < 60; p++) pad = pad "abcdefghij";
          n = 0;
          while (1) {
            for (j = 0; j < per; j++) {
              n++; k = (n % 4) + 1;
              if (n % 7 == 0) {
                line = sprintf("{\"ts\":%d,\"level\":\"%s\",\"logger\":\"perf.logger%s\",\"seq\":%d,\"msg\":\"request handled\",\"payload\":\"%s\",\"trace\":{\"id\":\"%08x\",\"span\":%d}}", n, lv[k], id, n, pad, int(rand()*4294967295), n);
              } else {
                line = sprintf("\033[%sm%-5s\033[0m \033[2mlogger%s\033[0m seq=%d user=%d latency=%dms path=/api/v1/items/%d", col[k], lv[k], id, n, int(rand()*100000), int(rand()*900), n);
              }
              if (n % 5 == 0) print line > "/dev/stderr"; else print line;
            }
            fflush("/dev/stdout"); fflush("/dev/stderr");
            system("sleep 0.1");
          }
        }'
EOF
  done
  # Three crash at once (Docker's backoff grows: mostly "restarting"), three after 11 s (the backoff
  # resets after 10 s up: a steady restart every ~11 s, a stream of die/start events).
  for k in 1 2 3; do
    echo "  crash$k:"
    echo "    image: $BASE_IMAGE"
    echo "    restart: always"
    echo "    command: [\"sh\", \"-c\", \"echo crash$k starting; sleep 1; echo boom >&2; exit 1\"]"
    labels_block
  done
  for k in 4 5 6; do
    echo "  crash$k:"
    echo "    image: $BASE_IMAGE"
    echo "    restart: always"
    echo "    command: [\"sh\", \"-c\", \"echo crash$k starting; sleep 11; echo boom >&2; exit 3\"]"
    labels_block
  done
  echo "networks:"
  echo "  default:"
  labels_block
} >"$f"

say "compose stacks: $STACKS + noisy"
pids=()
for f in "$WORK"/stack*.yaml; do
  docker compose -f "$f" up -d --quiet-pull >"$f.log" 2>&1 &
  pids+=($!)
done
fail=0
for p in "${pids[@]}"; do wait "$p" || fail=1; done
if [ "$fail" = 1 ]; then
  echo "perf-setup: a compose stack did not come up; see $WORK/*.log" >&2
  exit 1
fi

# --- exited containers ----------------------------------------------------------------------------------
say "exited containers: $EXITED"
pids=()
for i in $(seq 1 "$EXITED"); do
  code=$((i % 2))
  img="$BASE_IMAGE"
  [ $((i % 3)) = 0 ] && img="rihtim-perf/img$(((i % IMAGES) + 1)):latest"
  docker run -d --label "$LABEL" --name "rihtim-perf-exited-$i" "$img" sh -c "echo job $i done; exit $code" >/dev/null &
  pids+=($!)
  if [ ${#pids[@]} -ge 8 ]; then wait "${pids[@]}"; pids=(); fi
done
[ ${#pids[@]} -gt 0 ] && wait "${pids[@]}"

# Attach some sleepers to the custom networks, so networks have members.
for i in $(seq 1 "$NETWORKS"); do
  s=$(((i % STACKS) + 1))
  docker network connect "rihtim-perf-net-$i" "rihtim-perf-s$s-sleeper1-1" >/dev/null 2>&1 || true
done

sleep 3
total=$(docker ps -aq --filter "label=$LABEL" | wc -l)
running=$(docker ps -q --filter "label=$LABEL" --filter status=running | wc -l)
exited=$(docker ps -aq --filter "label=$LABEL" --filter status=exited | wc -l)
restarting=$(docker ps -aq --filter "label=$LABEL" --filter status=restarting | wc -l)
vols=$(docker volume ls -q --filter "label=$LABEL" | wc -l)
nets=$(docker network ls -q --filter "label=$LABEL" | wc -l)
imgs=$(docker images --filter "label=$LABEL" --format '{{.Repository}}:{{.Tag}}' | wc -l)
say "done in $(($(date +%s) - start)) s: $total containers ($running running, $exited exited, $restarting restarting now), $vols volumes, $nets networks, $imgs image tags"
say "compose files: $WORK"
