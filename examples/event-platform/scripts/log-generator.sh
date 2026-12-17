#!/bin/sh
# Writes application-like logs without pause: JSON lines from made-up services at every level,
# now and then a multi-line stack trace. LOG_FORMAT=text for plain lines instead of JSON.
SERVICES="checkout catalog inventory shipping notification search"
MESSAGES_INFO="request handled|cache hit|user logged in|item added to cart|price recalculated|job finished"
MESSAGES_WARN="slow query|retrying request|cache miss storm|deprecated endpoint called|pool almost full"
MESSAGES_ERROR="database connection lost|upstream returned 503|payment provider timeout|null reference"

pick() { # pick <n> <separator> <list>
  echo "$3" | tr "$2" '\n' | sed -n "$(( $1 + 1 ))p"
}
count() { echo "$2" | tr "$1" '\n' | wc -l; }

n=0
while true; do
  n=$((n + 1))
  r=$((RANDOM % 100))
  if [ "$r" -lt 3 ]; then level=ERROR; list=$MESSAGES_ERROR
  elif [ "$r" -lt 15 ]; then level=WARN; list=$MESSAGES_WARN
  elif [ "$r" -lt 30 ]; then level=DEBUG; list=$MESSAGES_INFO
  else level=INFO; list=$MESSAGES_INFO
  fi
  svc=$(pick $((RANDOM % 6)) ' ' "$SERVICES")
  msg=$(pick $((RANDOM % $(count '|' "$list"))) '|' "$list")
  trace=$(printf '%08x' $((RANDOM * RANDOM)))
  took=$((RANDOM % 900 + 5))
  now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  if [ "${LOG_FORMAT:-json}" = text ]; then
    printf '%s %-5s [%s] %s (trace=%s took=%sms)\n' "$now" "$level" "$svc" "$msg" "$trace" "$took"
  else
    printf '{"ts":"%s","level":"%s","service":"%s","msg":"%s","trace":"%s","took_ms":%s,"seq":%s}\n' \
      "$now" "$level" "$svc" "$msg" "$trace" "$took" "$n"
  fi
  if [ "$level" = ERROR ] && [ $((RANDOM % 2)) -eq 0 ]; then
    echo "java.lang.IllegalStateException: $msg"
    echo "    at com.example.$svc.Service.handle(Service.java:$((RANDOM % 300 + 10)))"
    echo "    at com.example.$svc.Controller.dispatch(Controller.java:$((RANDOM % 120 + 10)))"
    echo "    at java.base/java.lang.Thread.run(Thread.java:1583)"
  fi
  usleep $(( (RANDOM % 700 + 100) * 1000 ))
done
