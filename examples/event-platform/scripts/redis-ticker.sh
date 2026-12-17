#!/bin/sh
# Keeps counters, a leaderboard and short-lived sessions in Redis, and publishes an event on the
# "events" channel every second (redis-subscriber prints them).
R="redis-cli -h ${REDIS_HOST:-redis} -p ${REDIS_PORT:-6379}"
until $R ping >/dev/null 2>&1; do echo "waiting for redis"; sleep 1; done
while true; do
  now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  user="u-$((RANDOM % 20 + 1))"
  hits=$($R INCR stats:hits)
  $R ZINCRBY leaderboard $((RANDOM % 10 + 1)) "$user" >/dev/null
  $R SET "session:$user" "$now" EX 30 >/dev/null
  receivers=$($R PUBLISH events "{\"type\":\"page_view\",\"user\":\"$user\",\"hits\":$hits,\"at\":\"$now\"}")
  echo "$now INFO  redis-ticker  hit #$hits user=$user subscribers=$receivers"
  if [ $((hits % 15)) -eq 0 ]; then
    echo "$now INFO  redis-ticker  top 3: $($R ZREVRANGE leaderboard 0 2 WITHSCORES | tr '\n' ' ')"
    echo "$now INFO  redis-ticker  live sessions: $($R --scan --pattern 'session:*' | wc -l)"
  fi
  sleep 1
done
