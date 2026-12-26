// relay is Rıhtım's helper inside a container's network: it stands in front of a service while a
// chaos test runs (internal/lab), or carries a connection to a port the container keeps to itself
// (internal/reach). It is started from an image that comes inside the desktop app
// (tools/relayimage), so it is on every engine it is needed on.
package main

import (
	"context"
	"log"
	"os"

	"github.com/chtcngz/rihtim/internal/fault"
	"github.com/chtcngz/rihtim/internal/reach"
)

func main() {
	var err error
	switch {
	case len(os.Args) == 3 && os.Args[1] == "relay":
		err = fault.Run(context.Background(), os.Stdin, os.Stdout, os.Args[2])
	case len(os.Args) == 2 && os.Args[1] == "reach":
		err = reach.Serve(os.Stdin, os.Stdout)
	default:
		log.Fatal("use: relay <host:port> | reach")
	}
	if err != nil {
		log.Fatal(err)
	}
}
