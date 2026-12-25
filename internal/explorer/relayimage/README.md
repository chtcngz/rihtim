`go run ./tools/relayimage` puts `relay.tar.gz` here: the image of the chaos tests' relay (`cmd/relay`).
The desktop app carries it inside its executable (`internal/explorer/relay.go`). It is not committed: run the command
before building the desktop app, and again after changing the relay or `internal/fault`.
