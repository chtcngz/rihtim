#!/bin/sh
# Writes one order event a second (ORDER_INTERVAL_MS) to the orders topic, keyed by customer, and
# prints each one: a steady stream of logs and of Kafka traffic.
BOOTSTRAP=${KAFKA_BOOTSTRAP_SERVERS:-kafka:29092}
TOPIC=${ORDER_TOPIC:-orders}
INTERVAL_MS=${ORDER_INTERVAL_MS:-1000}
PRODUCTS="keyboard mouse monitor laptop headset webcam dock cable chair desk"

pick() { # pick <n> <words...>: the n-th word, 0-based
  n=$1; shift; i=0
  for w in "$@"; do [ "$i" -eq "$n" ] && { echo "$w"; return; }; i=$((i + 1)); done
}

seq=0
while true; do
  seq=$((seq + 1))
  customer="c-$((RANDOM % 50 + 1))"
  product=$(pick $((RANDOM % 10)) $PRODUCTS)
  qty=$((RANDOM % 5 + 1))
  price=$((RANDOM % 900 + 100))
  now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  echo "${customer}|{\"id\":\"ord-${seq}\",\"customer\":\"${customer}\",\"product\":\"${product}\",\"qty\":${qty},\"price\":${price},\"at\":\"${now}\"}"
  echo "$now INFO  order-producer  sent ord-${seq} customer=${customer} product=${product} qty=${qty} total=$((qty * price))" >&2
  usleep $((INTERVAL_MS * 1000)) 2>/dev/null || sleep 1
done | /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server "$BOOTSTRAP" --topic "$TOPIC" \
  --property parse.key=true --property key.separator='|'
