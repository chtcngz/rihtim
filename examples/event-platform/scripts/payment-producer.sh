#!/bin/sh
# Writes payment results for random orders to the payments topic; about one in ten fails, one in
# thirty times out, each logged as WARN or ERROR.
BOOTSTRAP=${KAFKA_BOOTSTRAP_SERVERS:-kafka:29092}
TOPIC=${PAYMENT_TOPIC:-payments}
seq=0
while true; do
  seq=$((seq + 1))
  order="ord-$((RANDOM % 500 + 1))"
  r=$((RANDOM % 30))
  if [ "$r" -eq 0 ]; then status=TIMEOUT; level=ERROR
  elif [ "$r" -le 3 ]; then status=DECLINED; level=WARN
  else status=APPROVED; level=INFO
  fi
  now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  echo "${order}|{\"id\":\"pay-${seq}\",\"order\":\"${order}\",\"status\":\"${status}\",\"provider\":\"demo-psp\",\"at\":\"${now}\"}"
  printf '%s %-5s payment-producer  pay-%s order=%s status=%s\n' "$now" "$level" "$seq" "$order" "$status" >&2
  sleep $((RANDOM % 3 + 1))
done | /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server "$BOOTSTRAP" --topic "$TOPIC" \
  --property parse.key=true --property key.separator='|'
