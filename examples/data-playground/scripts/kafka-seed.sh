#!/bin/sh
# Creates the topics and fills them once; a broker that has the messages is left as it is.
set -e
BIN=/opt/kafka/bin
BOOTSTRAP=${KAFKA_BOOTSTRAP_SERVERS:-kafka:29092}
for spec in orders:6 payments:3 page-views:6 customer-events:3 inventory:3:compact dead-letter:1; do
  topic=${spec%%:*}
  rest=${spec#*:}
  policy=delete
  case $rest in *:compact) policy=compact ;; esac
  $BIN/kafka-topics.sh --bootstrap-server "$BOOTSTRAP" --create --if-not-exists --topic "$topic" \
    --partitions "${rest%%:*}" --replication-factor 1 --config cleanup.policy=$policy
done

# dead-letter is filled last: messages in it mean that the others have theirs.
if $BIN/kafka-get-offsets.sh --bootstrap-server "$BOOTSTRAP" --topic dead-letter | grep -qv ':0$'; then
  echo "kafka-seed: already filled"
  exit 0
fi

# Each line is headers, key and value, with tabs between them.
fill() { # fill <topic> <count>
  awk -v topic="$1" -v count="$2" 'BEGIN {
    srand(length(topic) * 7 + count)
    split("keyboard monitor headset lamp chair desk backpack kettle speaker notebook tent camera", names, " ")
    split("new paid packed shipped delivered cancelled", states, " ")
    split("card transfer wallet", methods, " ")
    split("home search cart checkout product", pages, " ")
    split("mobile desktop tablet", devices, " ")
    split("signed_up address_changed newsletter_on password_reset", kinds, " ")
    split("schema_mismatch timeout unknown_customer", errors, " ")
    for (i = 1; i <= count; i++) {
      c = 1 + int(rand() * 20000); p = 1 + int(rand() * 2000)
      head = sprintf("trace-id:%08x%08x,source:%s", rand() * 2147483647, i, (i % 3 ? "web" : "mobile-app"))
      if (topic == "orders") { key = "customer-" c; value = sprintf("{\"id\":%d,\"customer\":%d,\"status\":\"%s\",\"items\":[{\"sku\":\"SKU-%05d\",\"name\":\"%s\",\"qty\":%d,\"price\":%.2f}],\"note\":null,\"express\":%s}", i, c, states[1 + int(rand() * 6)], p, names[1 + int(rand() * 12)], 1 + rand() * 4, 5 + rand() * 2500, (rand() < .2 ? "true" : "false")) }
      else if (topic == "payments") { key = "order-" i; value = sprintf("{\"order\":%d,\"method\":\"%s\",\"amount\":%.2f,\"currency\":\"TRY\",\"approved\":%s}", i, methods[1 + int(rand() * 3)], 5 + rand() * 2500, (rand() < .93 ? "true" : "false")) }
      else if (topic == "page-views") { key = "customer-" c; value = sprintf("{\"page\":\"/%s\",\"customer\":%d,\"device\":\"%s\",\"ms\":%d}", pages[1 + int(rand() * 5)], c, devices[1 + int(rand() * 3)], rand() * 3000) }
      else if (topic == "customer-events") { key = "customer-" c; value = sprintf("{\"type\":\"%s\",\"customer\":%d,\"version\":%d}", kinds[1 + int(rand() * 4)], c, 1 + rand() * 9) }
      else if (topic == "inventory") { key = sprintf("SKU-%05d", p); value = sprintf("{\"sku\":\"%s\",\"stock\":%d,\"warehouse\":%d}", key, rand() * 400, 1 + rand() * 4) }
      else { head = head ",error:" errors[1 + int(rand() * 3)]; key = "order-" i; value = sprintf("order=%d;reason=could not be read;attempt=%d", i, 1 + rand() * 5) }
      printf "%s\t%s\t%s\n", head, key, value
    }
  }' | $BIN/kafka-console-producer.sh --bootstrap-server "$BOOTSTRAP" --topic "$1" \
    --property parse.key=true --property parse.headers=true --compression-codec lz4
  echo "kafka-seed: $1 $2 messages"
}
fill orders 15000
fill payments 8000
fill page-views 30000
fill customer-events 4000
fill inventory 3000
fill dead-letter 200
