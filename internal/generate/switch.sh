#!/bin/sh
# The switch: keeps each service running in Docker only while it is not running on the
# developer's machine. Runs in its own container (compose.yaml, the docker:cli image as it is, so
# busybox sh: no bash, no arrays), with the Docker socket. devenv writes it from its own copy
# (internal/generate/switch.sh) into .dev/generated/switch: edit that one.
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
# devenv local <service> pins a service to the host (state/pinned): its container stays stopped
# whether or not the port is open, e.g. while debugging a startup that has not opened the port yet.
# A service the developer stopped (state/stopped) is left as it is: started by nobody but them.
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
      [ "$up" = yes ] && act "$service" "$id" stop "pinned to the host (devenv local)"
    elif stopped "$service"; then
      :
    elif [ $((now - seen)) -lt "$GRACE" ]; then
      :
    elif [ "$up" = no ]; then
      act "$service" "$id" start "nothing on host port $port"
    fi
  done
  sleep "$INTERVAL"
done
