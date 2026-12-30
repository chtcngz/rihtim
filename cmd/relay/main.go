// relay is Rıhtım's helper inside a container's network: it stands in front of a service while a
// chaos test runs (internal/lab) or a page's errors are collected (internal/pageprobe), or carries a
// connection to a port the container keeps to itself (internal/reach), or brings
// a workspace on a server to the IDE here (internal/wayhome). It is started from an image that comes inside the desktop app
// (tools/relayimage), so it is on every engine it is needed on.
package main

import (
	"context"
	"log"
	"os"

	"github.com/chtcngz/rihtim/internal/fault"
	"github.com/chtcngz/rihtim/internal/pageprobe"
	"github.com/chtcngz/rihtim/internal/reach"
	"github.com/chtcngz/rihtim/internal/wayhome"
)

func main() {
	var err error
	switch {
	case len(os.Args) == 3 && os.Args[1] == "relay":
		err = fault.Run(context.Background(), os.Stdin, os.Stdout, os.Args[2])
	case len(os.Args) == 2 && os.Args[1] == "reach":
		err = reach.Serve(os.Stdin, os.Stdout)
	case len(os.Args) == 4 && os.Args[1] == "page":
		err = pageprobe.Run(os.Stdin, os.Stdout, os.Args[2], os.Args[3])
	case len(os.Args) == 2 && os.Args[1] == "home":
		err = wayhome.Serve(os.Stdin, os.Stdout)
	default:
		log.Fatal("use: relay <host:port> | reach | home | page <host:port> <route>")
	}
	if err != nil {
		log.Fatal(err)
	}
}
