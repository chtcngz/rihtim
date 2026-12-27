package ownengine

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestHeldLetsGoOfItsConnections(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := hold(inner)
	open := func() (far, near net.Conn) {
		far, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { far.Close() })
		if near, err = h.Accept(); err != nil {
			t.Fatal(err)
		}
		return far, near
	}
	ended := func(c net.Conn) bool {
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, err := c.Read(make([]byte, 1))
		return err == io.EOF
	}
	_, done := open()
	done.Close()
	if len(h.conns) != 0 {
		t.Error("one that was closed is still kept")
	}
	far, near := open()
	if err := near.(*heldConn).CloseWrite(); err != nil || !ended(far) {
		t.Error("the end of one direction is not passed on", err)
	}
	if _, err := far.Write([]byte("x")); err != nil {
		t.Error("the other direction ended too", err)
	}
	other, _ := open()
	h.letGo()
	if !ended(other) {
		t.Error("a connection goes on")
	}
	if _, err := h.Accept(); err == nil {
		t.Error("it still listens")
	}
}
