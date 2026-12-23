#!/bin/sh
# The switch: keeps each service running in Docker only while it is not running on the
# developer's machine. Runs in its own container (compose.yaml, the docker:cli image as it is, so
# busybox sh: no bash, no arrays), with the Docker socket. rihtim writes it from its own copy
# (internal/generate/switch.sh) into .rihtim/generated/switch: edit that one.
#
# A service is "on the host" while something listens on its host port (the same port the gateway
# tries first, Caddyfile). Then its container is stopped: two copies on the same Kafka and database
# would share the service's work — device ownership, consumer groups, outbox relays — and the
# event being debugged could land in the container. Once the host port has been closed for
# SWITCH_GRACE seconds the container is started again; the grace keeps an IDE restart from starting
# and stopping the container in between.
#
# A port, not a process: from a container the host's processes are not visible, its ports are. A
# process paused at a breakpoint still accepts connections, so the check is a TCP connect only.
#
# rihtim local <service> pins a service to the host (state/pinned): its container stays stopped
# whether or not the port is open, e.g. while debugging a startup that has not opened the port yet.
# A service the developer stopped (state/stopped) is left as it is: started by nobody but them.
#
# With Traefik as the gateway (GATEWAY_KIND=traefik) the switch also writes the gateway's routes:
# each route of rihtim.yaml goes to the developer's machine while its port there is open, to its
# container otherwise. Traefik watches /routes (a volume it shares with this container) and takes a
# change at once. The project's own dynamic configuration (GATEWAY_USER_DYNAMIC) is copied next to
# them: Traefik has one file provider. Traefik Studio's rules (/state/studio) are written into the
# same file as the routes: a switch that does not know them (an older rihtim) writes it without them.
set -u

HOST="${SWITCH_HOST:-host.docker.internal}"
PINNED_FILE=/state/pinned
STOPPED_FILE=/state/stopped
INTERVAL="${SWITCH_INTERVAL:-2}"
GRACE="${SWITCH_GRACE:-20}"
# A service's shutdown budget (train-service hands its devices over): docker stop's -t.
STOP_TIMEOUT="${SWITCH_STOP_TIMEOUT:-30}"
# Per service: when its host port was last open (<service>.seen), the pid of a start or stop in
# progress (<service>.pid).
WORK=/tmp/switch
mkdir -p "$WORK"

log() {
  echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) $*"
}

# This container's compose project, so the stack's containers are found by label whatever the
# project was named.
PROJECT="$(docker inspect "$(hostname)" --format '{{index .Config.Labels "com.docker.compose.project"}}' 2> /dev/null)"
if [ -z "$PROJECT" ]; then
  log "Cannot read this container's compose project; is the Docker socket mounted?"
  exit 1
fi

listening() {
  nc -z -w 1 "$HOST" "$1" > /dev/null 2>&1
}

pinned() {
  grep -qx "$1" "$PINNED_FILE" 2> /dev/null
}

stopped() {
  grep -qx "$1" "$STOPPED_FILE" 2> /dev/null
}

container_of() {
  docker ps -aq \
    --filter "label=com.docker.compose.project=$PROJECT" \
    --filter "label=com.docker.compose.service=$1" | head -n 1
}

# A start or stop of the service still running.
busy() {
  [ -f "$WORK/$1.pid" ] && kill -0 "$(cat "$WORK/$1.pid")" 2> /dev/null
}

# Whether a service's dependencies are met as compose would have them (its depends_on, which
# compose writes into the container's com.docker.compose.depends_on label: name:condition:restart),
# so the switch never starts a container that compose up is still holding back, say until the
# database is healthy on a first start. A dependency run on the developer's machine is met while its
# port there is open. $waiting is what is still awaited.
deps_ready() {
  waiting=""
  deps="$(docker inspect -f '{{index .Config.Labels "com.docker.compose.depends_on"}}' "$1" 2> /dev/null)"
  for dep in $(printf '%s' "$deps" | tr ',' ' '); do
    name="${dep%%:*}"
    condition="${dep#*:}"
    condition="${condition%%:*}"
    met=no
    for e in ${SWITCH_SERVICES:-}; do
      if [ "${e%%=*}" = "$name" ] && listening "${e#*=}"; then
        met=yes
      fi
    done
    dep_id="$(container_of "$name")"
    if [ "$met" = no ] && [ -n "$dep_id" ]; then
      d_state="$(docker inspect -f '{{.State.Status}} {{.State.ExitCode}} {{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$dep_id" 2> /dev/null)"
      d_status="${d_state%% *}" d_rest="${d_state#* }"
      d_code="${d_rest%% *}" d_health="${d_rest#* }"
      case "$condition" in
        service_healthy)
          { [ "$d_health" = healthy ] || { [ "$d_health" = none ] && [ "$d_status" = running ]; }; } && met=yes ;;
        service_completed_successfully)
          [ "$d_status" = exited ] && [ "$d_code" = 0 ] && met=yes ;;
        *)
          [ "$d_status" = running ] && met=yes ;;
      esac
    fi
    [ "$met" = yes ] || waiting="${waiting:+$waiting, }$name ($condition)"
  done
  [ -z "$waiting" ]
}

# Starting or stopping runs in the background, one at a time per service, so a slow stop does not
# hold the other services' checks.
act() {
  service="$1" id="$2" action="$3" why="$4"
  log "$service: $why; $action its container"
  if [ "$action" = stop ]; then
    docker stop -t "$STOP_TIMEOUT" "$id" > /dev/null &
  else
    docker start "$id" > /dev/null &
  fi
  echo $! > "$WORK/$service.pid"
}

ROUTES_DIR=/routes
BT='`'

# The URL a route goes to now: the developer's machine while its port is open there, else the
# container; a service that is off has only the former.
upstream_of() {
  up="$1" port="$2"
  if [ "$port" != 0 ] && listening "$port"; then
    echo "http://$HOST:$port"
  elif [ "$up" != "-" ]; then
    echo "$up"
  else
    echo "http://$HOST:$port"
  fi
}

# A ;-separated list as YAML's: a;b → "a", "b".
yaml_list() {
  printf '"%s"' "$(printf '%s' "$1" | sed 's/;/", "/g')"
}

# Traefik Studio's rules as they are now (internal/generate/studio.go, studioRoutes): without the
# timed routers whose time is over, and a service that runs on the developer's machine reached there.
STUDIO="$WORK/studio"
read_studio() {
  : > "$STUDIO"
  [ -s /state/studio ] || return 0
  awk -v now="$(date +%s)" '/ # until [0-9]+$/ && $NF+0 <= now { next } { print }' /state/studio > "$STUDIO.all"
  : > "$STUDIO.sed"
  while read -r kind url port; do
    [ "$kind" = follow ] && listening "$port" && echo "s|\"url\":\"$url\"|\"url\":\"http://$HOST:$port\"|g" >> "$STUDIO.sed"
  done < "$STUDIO.all"
  sed -f "$STUDIO.sed" "$STUDIO.all" > "$STUDIO"
}

# The rules' routers, middlewares or services, for that section of the routes.
studio_entries() {
  sed -n "s/^$1 /    /p" "$STUDIO"
}

write_routes() {
  [ "${GATEWAY_KIND:-}" = traefik ] || return 0
  [ -d "$ROUTES_DIR" ] || return 0
  ep="${GATEWAY_ENTRYPOINT:-web}"
  tmp="$WORK/routes.yml"
  read_studio
  {
    echo "# Written by the rihtim switch: where each route of rihtim.yaml goes right now."
    echo "http:"
    if [ -n "${GATEWAY_ROUTES:-}" ] || [ -n "${GATEWAY_API:-}" ] || grep -q '^router ' "$STUDIO"; then
      echo "  routers:"
      if [ -n "${GATEWAY_API:-}" ]; then
        # rihtim's way to Traefik's API and dashboard (the Traefik tab), on an entry point of its own.
        echo "    rihtim:"
        printf '      rule: "PathPrefix(%s/api%s) || PathPrefix(%s/dashboard%s)"\n' "$BT" "$BT" "$BT" "$BT"
        echo "      entryPoints: [\"$GATEWAY_API\"]"
        echo "      service: api@internal"
      fi
      for r in ${GATEWAY_ROUTES:-}; do
        IFS=, read -r name path strip up port eps tls mws <<EOT
$r
EOT
        echo "    rihtim-$name:"
        printf '      rule: "PathPrefix(%s%s%s)"\n' "$BT" "$path" "$BT"
        if [ -n "$eps" ] && [ "$eps" != - ]; then
          echo "      entryPoints: [$(yaml_list "$eps")]"
        else
          echo "      entryPoints: [\"$ep\"]"
        fi
        echo "      service: rihtim-$name"
        [ "$path" = / ] && echo "      priority: 1"
        chain=""
        [ "$path" != / ] && [ "$strip" = 1 ] && chain="rihtim-strip-$name"
        if [ -n "$mws" ] && [ "$mws" != - ]; then
          chain="${chain:+$chain;}$mws"
        fi
        [ -n "$chain" ] && echo "      middlewares: [$(yaml_list "$chain")]"
        case "${tls:--}" in
          -) ;;
          "{}") echo "      tls: {}" ;;
          *)
            echo "      tls:"
            for kv in $(printf '%s' "$tls" | tr ';' ' '); do
              echo "        ${kv%%=*}: \"${kv#*=}\""
            done
            ;;
        esac
      done
      studio_entries router
      first=yes
      for r in ${GATEWAY_ROUTES:-}; do
        IFS=, read -r name path strip up port eps tls mws <<EOT
$r
EOT
        [ "$path" != / ] && [ "$strip" = 1 ] || continue
        [ "$first" = yes ] && echo "  middlewares:"
        first=no
        echo "    rihtim-strip-$name:"
        echo "      stripPrefix:"
        echo "        prefixes: [\"$path\"]"
      done
      if grep -q '^middleware ' "$STUDIO"; then
        [ "$first" = yes ] && echo "  middlewares:"
        studio_entries middleware
      fi
      if [ -n "${GATEWAY_ROUTES:-}" ] || grep -q '^service ' "$STUDIO"; then
        echo "  services:"
        for r in ${GATEWAY_ROUTES:-}; do
          IFS=, read -r name path strip up port eps tls mws <<EOT
$r
EOT
          echo "    rihtim-$name:"
          echo "      loadBalancer:"
          echo "        servers:"
          echo "          - url: \"$(upstream_of "$up" "$port")\""
        done
        studio_entries service
      fi
    else
      echo "  routers: {}"
    fi
    sed -n 's/^tls /tls: /p' "$STUDIO"
  } > "$tmp"
  if ! cmp -s "$tmp" "$ROUTES_DIR/rihtim.yml"; then
    cp "$tmp" "$ROUTES_DIR/.rihtim.yml.new" && mv "$ROUTES_DIR/.rihtim.yml.new" "$ROUTES_DIR/rihtim.yml"
    log "gateway: routes now $(grep -o 'url: .*' "$tmp" | tr -d '"' | sed 's/url: //' | tr '\n' ' ')"
  fi
}

# The project's own dynamic configuration, copied whenever it changes.
USER_SUM=""
sync_user_dynamic() {
  src="${GATEWAY_USER_DYNAMIC:-}"
  [ -n "$src" ] && [ -d "$src" ] && [ -d "$ROUTES_DIR" ] || return 0
  sum="$(find "$src" -type f -exec md5sum {} + 2> /dev/null | sort | md5sum)"
  [ "$sum" = "$USER_SUM" ] && return 0
  rm -rf "$ROUTES_DIR/.user.new"
  cp -r "$src" "$ROUTES_DIR/.user.new" && rm -rf "$ROUTES_DIR/user" && mv "$ROUTES_DIR/.user.new" "$ROUTES_DIR/user"
  USER_SUM="$sum"
  log "gateway: the project's dynamic configuration copied ($(find "$src" -type f | wc -l) files)"
}

log "Switching ${SWITCH_SERVICES:-nothing} in project $PROJECT (grace ${GRACE}s)"

# Nothing is started during the first STARTUP_GRACE seconds: compose up is starting the stack right
# now (waiting for the database to be healthy, say), and a service run on the host gets the time to
# open its port.
STARTUP_GRACE="${SWITCH_STARTUP_GRACE:-90}"
started="$(( $(date +%s) + STARTUP_GRACE - GRACE ))"
for entry in ${SWITCH_SERVICES:-}; do
  echo "$started" > "$WORK/${entry%%=*}.seen"
done

while true; do
  sync_user_dynamic
  write_routes
  now="$(date +%s)"
  for entry in ${SWITCH_SERVICES:-}; do
    service="${entry%%=*}"
    port="${entry#*=}"
    busy "$service" && continue
    id="$(container_of "$service")"
    # Not created: its profile is off, or the stack is down.
    [ -z "$id" ] && continue
    status="$(docker inspect -f '{{.State.Status}}' "$id" 2> /dev/null)" || continue
    case "$status" in
      running|restarting) up=yes ;;
      *) up=no ;;
    esac
    seen="$(cat "$WORK/$service.seen")"

    if listening "$port"; then
      echo "$now" > "$WORK/$service.seen"
      [ "$up" = yes ] && act "$service" "$id" stop "a process on the host listens on port $port"
    elif pinned "$service"; then
      [ "$up" = yes ] && act "$service" "$id" stop "pinned to the host (rihtim local)"
    elif stopped "$service"; then
      :
    elif [ $((now - seen)) -lt "$GRACE" ]; then
      :
    elif [ "$up" = no ]; then
      if deps_ready "$id"; then
        rm -f "$WORK/$service.waiting"
        act "$service" "$id" start "nothing on host port $port"
      elif [ "$waiting" != "$(cat "$WORK/$service.waiting" 2> /dev/null)" ]; then
        # Said once, not every round.
        echo "$waiting" > "$WORK/$service.waiting"
        log "$service: nothing on host port $port; its container starts once these are ready: $waiting"
      fi
    fi
  done
  sleep "$INTERVAL"
done
