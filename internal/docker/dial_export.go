package docker

import (
	"context"
	"net"
)

// DialPipe opens a Windows named pipe (\\.\pipe\…); an error elsewhere.
func DialPipe(ctx context.Context, path string) (net.Conn, error) { return dialPipe(ctx, path) }
