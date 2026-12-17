#!/bin/sh
# Creates the stack's topics once Kafka answers; run once per `up` (already existing topics are kept).
set -e
BOOTSTRAP=${KAFKA_BOOTSTRAP_SERVERS:-kafka:29092}
for spec in orders:3 payments:3 audit-log:1 dead-letter:1; do
  topic=${spec%%:*}
  partitions=${spec##*:}
  /opt/kafka/bin/kafka-topics.sh --bootstrap-server "$BOOTSTRAP" --create --if-not-exists \
    --topic "$topic" --partitions "$partitions" --replication-factor 1
done
/opt/kafka/bin/kafka-topics.sh --bootstrap-server "$BOOTSTRAP" --list
echo "kafka-init: topics ready"
