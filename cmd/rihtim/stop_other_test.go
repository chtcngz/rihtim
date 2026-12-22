//go:build !windows

package main

import (
	"syscall"
	"testing"
	"time"
)

// What rihtim starts is in process groups of its own, which a closed terminal does not reach: each
// way of being told to end ends the context, and so them.
func TestEveryStopEndsTheContext(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		ctx, stop := untilStopped()
		if err := syscall.Kill(syscall.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("%v does not end it", sig)
		}
		stop()
	}
}
