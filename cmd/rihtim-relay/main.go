// rihtim-relay runs only for the requested test interval in the client's network namespace.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/chtcngz/rihtim/internal/fault"
	"net"
	"os"
	"time"
)

func main() {
	var f fault.Fault
	if len(os.Args) != 3 || json.Unmarshal([]byte(os.Args[2]), &f) != nil || !f.Valid() {
		os.Exit(2)
	}
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(f.Seconds)*time.Second)
	defer cancel()
	fmt.Println(ln.Addr().String())
	fault.Serve(ctx, ln, os.Args[1], f)
}
