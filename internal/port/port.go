// Package port looks whether a TCP port of this computer is free.
package port

import (
	"context"
	"errors"
	"net"
	"strconv"
	"syscall"
)

// errBound stops a listen where the port was taken without trouble.
var errBound = errors.New("bound")

// Try tells why a port cannot be taken on an address (an IPv4 one, 0.0.0.0: every address), nil if
// it can. The port is only bound, never listened on: Windows' firewall asks the developer about each
// new program that listens on every address, which one that merely looks need not do.
func Try(addr string, port int) error {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if cerr := c.Control(func(fd uintptr) { err = bind(fd, addr, port) }); cerr != nil {
			return cerr
		}
		if err != nil {
			return err
		}
		return errBound
	}}
	l, err := lc.Listen(context.Background(), "tcp4", net.JoinHostPort(addr, strconv.Itoa(port)))
	if err == nil { // the control function was not called: it was listened on after all
		l.Close()
		return nil
	}
	if errors.Is(err, errBound) {
		return nil
	}
	return err
}

func sockaddr(addr string, port int) *syscall.SockaddrInet4 {
	sa := &syscall.SockaddrInet4{Port: port}
	copy(sa.Addr[:], net.ParseIP(addr).To4())
	return sa
}
