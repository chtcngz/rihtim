//go:build !windows

package server

import (
	"errors"
	"syscall"
)

func refusedPort(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }
