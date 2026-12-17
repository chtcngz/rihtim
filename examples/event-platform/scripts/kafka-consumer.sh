#!/bin/sh
# Consumes the topics matching CONSUMER_TOPICS (a regular expression) as CONSUMER_GROUP and prints
# every record with its time, partition, offset and key: a live view of the topics in the logs.
exec /opt/kafka/bin/kafka-console-consumer.sh \
  --bootstrap-server "${KAFKA_BOOTSTRAP_SERVERS:-kafka:29092}" \
  --include "${CONSUMER_TOPICS:-orders}" \
  --group "${CONSUMER_GROUP:-demo}" \
  --consumer-property session.timeout.ms=6000 \
  --property print.timestamp=true \
  --property print.partition=true \
  --property print.offset=true \
  --property print.key=true
