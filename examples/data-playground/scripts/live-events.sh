#!/bin/sh
# An order, its payment and three page views every second or so.
BOOTSTRAP=${KAFKA_BOOTSTRAP_SERVERS:-kafka:29092}
send() { # send <topic>: lines of key, a tab and the value
  /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server "$BOOTSTRAP" --topic "$1" --property parse.key=true
}
clock() { date -u +%Y-%m-%dT%H:%M:%SZ; }

while true; do
  id=$(date +%s)
  customer=$((RANDOM % 20000 + 1))
  printf 'customer-%s\t{"id":%s,"customer":%s,"status":"new","items":[{"sku":"SKU-%05d","qty":%s}],"at":"%s"}\n' \
    "$customer" "$id" "$customer" $((RANDOM % 2000 + 1)) $((RANDOM % 4 + 1)) "$(clock)"
  echo "$(clock) INFO  live-events  order $id customer=$customer" >&2
  sleep 1
done | send orders &

while true; do
  printf 'order-%s\t{"order":%s,"method":"card","amount":%s.%02d,"currency":"TRY","approved":true,"at":"%s"}\n' \
    "$(date +%s)" "$(date +%s)" $((RANDOM % 2500 + 5)) $((RANDOM % 100)) "$(clock)"
  sleep 1
done | send payments &

while true; do
  for page in home search cart; do
    customer=$((RANDOM % 20000 + 1))
    printf 'customer-%s\t{"page":"/%s","customer":%s,"device":"mobile","ms":%s,"at":"%s"}\n' "$customer" "$page" "$customer" $((RANDOM % 3000)) "$(clock)"
  done
  sleep 1
done | send page-views &

wait
