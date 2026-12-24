#!/bin/sh
# Fills Redis with keys of every type once; a database that has them is left as it is.
set -e
R="redis-cli -h ${REDIS_HOST:-redis}"
if [ "$($R EXISTS seed:done)" = 1 ]; then
  echo "redis-seed: already filled, $($R DBSIZE) keys"
  exit 0
fi

awk 'BEGIN {
  srand(42)
  split("keyboard monitor headset lamp chair desk backpack kettle speaker notebook tent camera", names, " ")
  split("black white lime navy", colors, " ")
  split("vip wholesale student app store", tags, " ")
  split("page_view search add_to_cart checkout login", kinds, " ")
  # hashes
  for (i = 1; i <= 2000; i++)
    printf "HSET product:%d name \"%s %d\" color %s price %.2f stock %d\n", i, names[1 + int(rand() * 12)], i, colors[1 + int(rand() * 4)], 5 + rand() * 2500, rand() * 400
  # strings: JSON that expires within the day, tokens within the hour, plain counters
  for (i = 1; i <= 1500; i++)
    printf "SET cache:customer:%d \047{\"id\":%d,\"name\":\"Customer %d\",\"points\":%d,\"address\":{\"city\":\"Istanbul\",\"zip\":\"%d\"},\"tags\":[\"%s\"]}\047 EX %d\n", i, i, i, rand() * 12000, 10000 + rand() * 89999, tags[1 + int(rand() * 5)], 3600 + rand() * 82800
  for (i = 1; i <= 800; i++)
    printf "SET session:%08x%04x \"customer=%d\" EX %d\n", rand() * 2147483647, i, 1 + rand() * 20000, 600 + rand() * 3000
  for (i = 1; i <= 200; i++) printf "SET stats:page:%d:views %d\n", i, rand() * 100000
  # carts: hashes that expire
  for (i = 1; i <= 400; i++) {
    printf "HSET cart:%d", i
    for (j = 0; j <= i % 5; j++) printf " product:%d %d", 1 + rand() * 2000, 1 + rand() * 4
    printf "\nEXPIRE cart:%d %d\n", i, 86400 + rand() * 500000
  }
  # lists, one of them long
  for (i = 1; i <= 300; i++) for (j = 0; j < 8; j++) printf "RPUSH recent:customer:%d product:%d\n", i, 1 + rand() * 2000
  for (i = 1; i <= 5000; i++) printf "RPUSH queue:emails \047{\"to\":\"customer%d@example.com\",\"template\":\"order_shipped\",\"order\":%d}\047\n", i, 40000 + i
  # sets and sorted sets
  for (i = 1; i <= 3000; i++) printf "SADD tag:%s customer:%d\n", tags[1 + int(rand() * 5)], 1 + rand() * 20000
  for (i = 1; i <= 2000; i++) printf "ZADD leaderboard:sales %.2f customer:%d\n", rand() * 90000, i
  for (i = 1; i <= 2000; i++) printf "ZADD leaderboard:products %d product:%d\n", rand() * 5000, i
  # a stream with a consumer group
  for (i = 1; i <= 5000; i++) printf "XADD stream:events * kind %s customer %d ms %d\n", kinds[1 + int(rand() * 5)], 1 + rand() * 20000, rand() * 3000
  print "XGROUP CREATE stream:events reporting 0"
  print "XREADGROUP GROUP reporting worker-1 COUNT 25 STREAMS stream:events >"
  # places, a HyperLogLog, a bitmap
  print "GEOADD stores 28.9784 41.0082 istanbul 32.8597 39.9334 ankara 27.1428 38.4237 izmir 13.4050 52.5200 berlin 2.3522 48.8566 paris"
  for (i = 1; i <= 2000; i++) printf "PFADD visitors:today customer:%d\n", rand() * 20000
  for (i = 1; i <= 3000; i++) printf "SETBIT active:today %d 1\n", rand() * 20000
  # the second database
  print "SELECT 1"
  for (i = 1; i <= 500; i++) printf "SET flag:%d %s\n", i, (rand() < .5 ? "on" : "off")
  for (i = 1; i <= 100; i++) printf "HSET job:%d state %s attempts %d\n", i, (rand() < .9 ? "done" : "failed"), 1 + rand() * 4
  print "SELECT 0"
  print "SET seed:done 1"
}' | $R --pipe
echo "redis-seed: $($R DBSIZE) keys"
