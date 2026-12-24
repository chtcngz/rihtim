#!/bin/sh
# Reads TOPIC as consumer group GROUP. With BATCH, that many messages and then PAUSE seconds of rest:
# a consumer that cannot keep up, for the lag screen.
consume() {
  /opt/kafka/bin/kafka-console-consumer.sh --bootstrap-server "${KAFKA_BOOTSTRAP_SERVERS:-kafka:29092}" \
    --topic "$TOPIC" --group "$GROUP" --from-beginning --property print.key=true "$@"
}
if [ -z "$BATCH" ]; then
  # Only a count a while: the topics are long and the messages are in the Kafka screen.
  consume | awk -v group="$GROUP" '{ n++ } n % 1000 == 0 || (n > 15000 && n % 30 == 0) { print group ": " n " messages read"; fflush() }'
  exit
fi
while true; do
  consume --max-messages "$BATCH" --consumer-property max.poll.records="$BATCH"
  sleep "${PAUSE:-30}"
done
