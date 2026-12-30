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
#
# A service whose Traefik routers are more than a path prefix (a Host rule, say) has them on this
# container's labels, which its own would take with it when it is stopped (internal/config/routers.go):
# they lead to a service of the same file, rihtim-<service>, for each of GATEWAY_SERVICES.
#
# The stack's other services call a switched service by its name (http://catalog-service:8081), and
# another one on the developer's machine by the port rihtim publishes it on: both are its container's,
# gone while it is stopped. So meanwhile a stand-in (<project>-<service>-local, the gateway's Traefik
# image) has them: the service's names on its networks and its published ports, passed on to the
# developer's machine. It goes before the container starts again, and with the switch.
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

# Looked at once a round: the route and the container go by the same answer, and rihtim reads from
# /seen/ports which ports are reached from here. A program that listens on localhost only is not.
listening() {
  answer=""
  [ -f "$WORK/ports/$1" ] && read -r answer < "$WORK/ports/$1"
  if [ -z "$answer" ]; then
    if nc -z -w 1 "$HOST" "$1" > /dev/null 2>&1; then answer=yes; else answer=no; fi
    echo "$answer" > "$WORK/ports/$1"
  fi
  [ "$answer" = yes ]
}

SEEN=none
write_seen() {
  [ -d /seen ] || return 0
  now_seen="$(cd "$WORK/ports" && grep -lx yes -- * 2> /dev/null)"
  [ "$now_seen" = "$SEEN" ] && return 0
  echo "$now_seen" > /seen/.new && mv /seen/.new /seen/ports && SEEN="$now_seen"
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
    { drop_standin "$service"; docker start "$id" > /dev/null; } &
  fi
  echo $! > "$WORK/$service.pid"
}

STANDIN_LABEL=rihtim.standin.project

# The port a service listens on in its container (SWITCH_STANDINS); nothing: it gets no stand-in.
standin_port() {
  for e in ${SWITCH_STANDINS:-}; do
    [ "${e%%=*}" = "$1" ] && echo "${e#*=}" && return
  done
}

drop_standin() {
  docker rm -f "$PROJECT-$1-local" > /dev/null 2>&1
  rm -f "$WORK/$1.standin"
}

# Makes the stand-in of a service whose container ($2) is stopped, for its port $3 on this machine.
make_standin() {
  service="$1" id="$2" port="$3" target="$(standin_port "$1")" name="$PROJECT-$1-local"
  docker rm -f "$name" > /dev/null 2>&1
  dir="$WORK/$service.d"
  mkdir -p "$dir"
  cat > "$dir/standin.yml" <<EOT
tcp:
  routers:
    service: {rule: "HostSNI(${BT}*${BT})", entryPoints: [service], service: local}
  services:
    local: {loadBalancer: {servers: [{address: "$HOST:$port"}]}}
EOT
  nets="$(docker inspect -f '{{range $n, $c := .NetworkSettings.Networks}}{{$n}}{{range $c.Aliases}} {{.}}{{end}}{{"\n"}}{{end}}' "$id")"
  own="$(docker inspect -f '{{.Name}}' "$id")"
  own="${own#/}"
  # The ports its container publishes its port on, whoever asked for them.
  publish="$(docker inspect -f '{{range $p, $l := .HostConfig.PortBindings}}{{range $l}}{{$p}} {{.HostPort}} {{.HostIp}}{{"\n"}}{{end}}{{end}}' "$id" |
    while read -r inner outer ip; do
      [ "$inner" = "$target/tcp" ] && [ -n "$outer" ] && [ "$outer" != 0 ] || continue
      case "$ip" in
        "") echo "-p $outer:$target" ;;
        *:*) echo "-p [$ip]:$outer:$target" ;;
        *) echo "-p $ip:$outer:$target" ;;
      esac
    done)"
  # Without the ports when they are held by now: the names are worth having alone.
  for with in "$publish" ""; do
    # On the engine's own network first: one of the project's may have no way out (internal). On a
    # server the developer's machine is Rıhtım's helper, on a network of its own (SWITCH_HOME_NETWORK).
    if [ -n "${SWITCH_HOME_NETWORK:-}" ]; then
      set -- --network "$SWITCH_HOME_NETWORK"
    else
      set -- --network bridge --add-host "$HOST:host-gateway"
    fi
    # shellcheck disable=SC2086
    docker create --rm --name "$name" "$@" $with \
      --label "$STANDIN_LABEL=$PROJECT" --label traefik.enable=false \
      "$SWITCH_STANDIN_IMAGE" "--entrypoints.service.address=:$target" --providers.file.filename=/standin.yml \
      --global.checknewversion=false --global.sendanonymoususage=false > /dev/null 2> "$dir/err" || break
    docker cp "$dir/standin.yml" "$name:/standin.yml" > /dev/null 2>&1
    if docker start "$name" > /dev/null 2> "$dir/err"; then
      # Its names once it has read its route: until then Traefik answers 404 by itself, on a
      # connection a caller's pool would go on using.
      sleep 1
      echo "$nets" | while read -r net aliases; do
        case "$net" in "" | bridge | host | none) continue ;; esac
        set -- --alias "$own"
        for a in $aliases; do set -- "$@" --alias "$a"; done
        docker network connect "$@" "$net" "$name"
      done 2> "$dir/err"
      log "$service: the other services reach it on this machine too, by its name"
      return 0
    fi
    docker rm -f "$name" > /dev/null 2>&1
    [ -n "$with" ] || break
    log "$service: without its published ports: $(head -n 1 "$dir/err")"
  done
  log "$service: the other services cannot reach it by its name now: $(head -n 1 "$dir/err")"
  return 1
}

# A stand-in for a service that runs on the developer's machine, its container stopped. In the
# background, as act; tried once per stop of the container, and again if it is gone since.
stand_in() {
  [ -n "${SWITCH_STANDIN_IMAGE:-}" ] && [ -n "$(standin_port "$1")" ] || return 0
  if [ -f "$WORK/$1.standin" ]; then
    [ "$(cat "$WORK/$1.standin")" = failed ] && return 0
    [ "$(docker inspect -f '{{.State.Running}}' "$PROJECT-$1-local" 2> /dev/null)" = true ] && return 0
  fi
  echo made > "$WORK/$1.standin"
  { make_standin "$1" "$2" "$3" || echo failed > "$WORK/$1.standin"; } &
  echo $! > "$WORK/$1.pid"
}

# The stand-ins go with the switch: they would hold the project's networks, which `down` removes.
drop_all() {
  ids="$(docker ps -aq --filter "label=$STANDIN_LABEL=$PROJECT")"
  # shellcheck disable=SC2086
  [ -z "$ids" ] || docker rm -f $ids > /dev/null 2>&1
}
leave() {
  # One being made is waited for, or it would stay.
  for f in "$WORK"/*.standin; do
    [ -f "$f" ] && pid="$(cat "${f%.standin}.pid" 2> /dev/null)" && [ -n "$pid" ] && wait "$pid"
  done
  drop_all
  exit 0
}
trap leave TERM INT

ROUTES_DIR=/routes
BT='`'

# While Rıhtım's Frontend tab collects a page's errors, the service's route goes through a relay of
# its own (/state/browser, a line "<service> <container> <port>"; internal/browser). Only while that
# container runs: it ends with the Rıhtım that started it, and the route is the service's own again.
through_page_relay() {
  [ -s /state/browser ] || return 1
  while read -r of relay relay_port; do
    [ "$of" = "$1" ] && [ "$(docker inspect -f '{{.State.Running}}' "$relay" 2> /dev/null)" = true ] || continue
    echo "http://$relay:$relay_port"
    return 0
  done < /state/browser
  return 1
}

# The URL a route goes to now: the developer's machine while its port is open there, else the
# container; a service that is off has only the former. $3 is the service.
upstream_of() {
  up="$1" port="$2"
  if [ "$port" != 0 ] && listening "$port"; then
    echo "http://$HOST:$port"
  elif [ "$up" != "-" ] && through_page_relay "$3"; then
    :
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

# The service of a route: its container, or the developer's machine.
write_service() {
  echo "    rihtim-$1:"
  echo "      loadBalancer:"
  echo "        servers:"
  echo "          - url: \"$(upstream_of "$2" "$3" "$1")\""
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
    else
      echo "  routers: {}"
    fi
    if [ -n "${GATEWAY_ROUTES:-}" ] || [ -n "${GATEWAY_SERVICES:-}" ] || grep -q '^service ' "$STUDIO"; then
      echo "  services:"
      for r in ${GATEWAY_ROUTES:-}; do
        IFS=, read -r name path strip up port eps tls mws <<EOT
$r
EOT
        write_service "$name" "$up" "$port"
      done
      for r in ${GATEWAY_SERVICES:-}; do
        IFS=, read -r name up port <<EOT
$r
EOT
        write_service "$name" "$up" "$port"
      done
      studio_entries service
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
drop_all
for entry in ${SWITCH_SERVICES:-}; do
  echo "$started" > "$WORK/${entry%%=*}.seen"
done

while true; do
  rm -rf "$WORK/ports"
  mkdir -p "$WORK/ports"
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
      if [ "$up" = yes ]; then
        rm -f "$WORK/$service.standin"
        act "$service" "$id" stop "a process on the host listens on port $port"
      else
        stand_in "$service" "$id" "$port"
      fi
    elif pinned "$service"; then
      [ "$up" = yes ] && act "$service" "$id" stop "pinned to the host (rihtim local)"
    elif stopped "$service"; then
      [ -f "$WORK/$service.standin" ] && drop_standin "$service"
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
  write_seen 2> /dev/null
  # In the background, so that the switch leaves at once when it is told to (trap).
  sleep "$INTERVAL" &
  wait $!
done
