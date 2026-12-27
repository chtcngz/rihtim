package ownengine

import (
	"net"
	"sync"
)

// held is a listener that can be let go of with every connection it brought. The name of a Windows
// pipe belongs to whoever has it for as long as one of them is open: Docker Desktop could not take
// Docker's usual address, nor the helper take it back, while an IDE follows the engine's events.
type held struct {
	net.Listener
	mu    sync.Mutex
	gone  bool
	conns map[*heldConn]bool
}

func hold(l net.Listener) *held { return &held{Listener: l, conns: map[*heldConn]bool{}} }

func (h *held) Accept() (net.Conn, error) {
	c, err := h.Listener.Accept()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gone {
		c.Close()
		return nil, net.ErrClosed
	}
	k := &heldConn{Conn: c, by: h}
	h.conns[k] = true
	return k, nil
}

func (h *held) letGo() {
	h.Listener.Close()
	h.mu.Lock()
	h.gone = true
	open := h.conns
	h.conns = map[*heldConn]bool{}
	h.mu.Unlock()
	for c := range open {
		c.Conn.Close()
	}
}

type heldConn struct {
	net.Conn
	by *held
}

func (c *heldConn) Close() error {
	c.by.mu.Lock()
	delete(c.by.conns, c)
	c.by.mu.Unlock()
	return c.Conn.Close()
}

func (c *heldConn) CloseWrite() error {
	if w, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return c.Close()
}
