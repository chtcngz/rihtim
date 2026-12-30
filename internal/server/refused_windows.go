package server

import (
	"errors"

	"golang.org/x/sys/windows"
)

func refusedPort(err error) bool { return errors.Is(err, windows.WSAECONNREFUSED) }
