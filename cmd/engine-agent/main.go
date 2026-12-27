//go:build linux

// engine-agent runs in the WSL distribution of Rıhtım's own Docker engine (internal/ownengine/agent).
// tools/engineagent builds it into the desktop app.
package main

import (
	"log"
	"os"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	if err := agent.Main(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
