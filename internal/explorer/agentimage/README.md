`go run ./tools/kafkaimage` puts `kafka-agent.tar.gz` here: the image of Rıhtım Kafka's agent (`cmd/kafka-agent`).
The desktop app carries it inside its executable (`internal/explorer/agent.go`). It is not committed: run the command
before building the desktop app, and again after changing the agent.
