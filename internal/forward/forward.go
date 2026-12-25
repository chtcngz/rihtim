// Package forward reaches a port of a container that is not published on this computer. A helper
// container on the service's network (kafka-agent forward) passes connections on to that one address,
// and only for the Rıhtım that started it: each connection begins with its secret.
package forward

import (
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"time"
)

const (
	greeting = 5 * time.Second // for the secret to come
	reach    = 3 * time.Second // for the target to answer
	reply    = "ok\n"          // the target is reached: what follows is its own
)

// Serve passes the connections of ln that know the secret on to the target, until ln is closed.
func Serve(ln net.Listener, secret, target string) error {
	if secret == "" {
		return errors.New("missing secret")
	}
	if _, _, err := net.SplitHostPort(target); err != nil {
		return err
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go pass(c, secret, target)
	}
}

func pass(c net.Conn, secret, target string) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(greeting))
	said := make([]byte, len(secret))
	if _, err := io.ReadFull(c, said); err != nil || subtle.ConstantTimeCompare(said, []byte(secret)) != 1 {
		return
	}
	t, err := net.DialTimeout("tcp", target, reach)
	if err != nil {
		return
	}
	defer t.Close()
	if _, err := io.WriteString(c, reply); err != nil {
		return
	}
	c.SetDeadline(time.Time{})
	done := make(chan struct{}, 2)
	for _, way := range [][2]net.Conn{{t, c}, {c, t}} {
		go func() {
			io.Copy(way[0], way[1])
			done <- struct{}{}
		}()
	}
	<-done // NATS closes both ways at once: nothing is left to say to the other side
}

// Dial connects to the target behind a forwarder. The forwarder may just be starting: the engine takes
// connections to its port before it listens. It is asked again until wait is over.
func Dial(addr, secret string, wait time.Duration) (net.Conn, error) {
	for end := time.Now().Add(wait); ; time.Sleep(100 * time.Millisecond) {
		c, err := dial(addr, secret)
		if err == nil || time.Now().After(end) {
			return c, err
		}
	}
}

func dial(addr, secret string) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", addr, reach)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(greeting + reach))
	said := make([]byte, len(reply))
	if _, err = io.WriteString(c, secret); err == nil {
		_, err = io.ReadFull(c, said)
	}
	if err == nil && string(said) != reply {
		err = errors.New("not a forwarder")
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return c, nil
}
