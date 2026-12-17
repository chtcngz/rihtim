#!/bin/sh
# Calls the stack's HTTP services in a loop and logs status and time of each call; a target that
# is down shows up as status 000.
TARGETS=${TARGETS:-"http://echo-api/ http://web/ http://keycloak:8080/auth/realms/demo/.well-known/openid-configuration"}
while true; do
  for url in $TARGETS; do
    out=$(curl -s -o /dev/null -m 5 -w '%{http_code} %{time_total}' "$url")
    code=${out% *}
    level=INFO
    [ "$code" -ge 400 ] 2>/dev/null && level=WARN
    [ "$code" = 000 ] && level=ERROR
    printf '%s %-5s traffic-generator  GET %s -> %s in %ss\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$level" "$url" "$code" "${out#* }"
  done
  sleep "${INTERVAL:-2}"
done
