// relay stands in front of a service while a chaos test runs (internal/lab): it is started in a
// container on the service's network, from an image that comes inside the desktop app
// (tools/relayimage), so it is on every engine it is needed on.
package main

import (
	"context"
	"log"
	"os"

	"github.com/chtcngz/rihtim/internal/fault"
)

func main() {
	if len(os.Args) != 3 || os.Args[1] != "relay" {
		log.Fatal("use: relay <host:port>")
	}
	if err := fault.Run(context.Background(), os.Stdin, os.Stdout, os.Args[2]); err != nil {
		log.Fatal(err)
	}
}
