#!/bin/sh
# Counters, sessions, a leaderboard, a stream entry and a pub/sub event, every second.
R="redis-cli -h ${REDIS_HOST:-redis}"
until $R ping >/dev/null 2>&1; do echo "waiting for redis"; sleep 1; done
while true; do
  now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  customer=$((RANDOM % 2000 + 1))
  hits=$($R INCR stats:hits)
  $R ZINCRBY leaderboard:sales $((RANDOM % 200)) "customer:$customer" >/dev/null
  $R SET "session:live:$customer" "customer=$customer" EX 120 >/dev/null
  $R XADD stream:events MAXLEN '~' 20000 '*' kind page_view customer "$customer" ms $((RANDOM % 3000)) >/dev/null
  $R PUBLISH events "{\"type\":\"page_view\",\"customer\":$customer,\"at\":\"$now\"}" >/dev/null
  echo "$now INFO  live-redis  hit #$hits customer=$customer"
  sleep 1
done
