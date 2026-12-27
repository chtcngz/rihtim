package ownengine

import (
	"bytes"
	"compress/gzip"
	"embed"
	"errors"
	"io"
)

// The agent (cmd/engine-agent), built for Linux by tools/engineagent before the app is.
//
//go:embed agentprogram
var programs embed.FS

// AgentProgram is the agent this app came with. Replaced in tests.
var AgentProgram = func() ([]byte, error) {
	data, err := programs.ReadFile("agentprogram/agent.gz")
	if err != nil {
		return nil, errors.New("this build of Rıhtım has no engine agent in it: run go run ./tools/engineagent and build the app again")
	}
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(z)
}
