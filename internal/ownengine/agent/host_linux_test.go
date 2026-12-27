package agent

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/pipe"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

func address(s string) tcpip.Address { return tcpip.AddrFromSlice(net.ParseIP(s).To4()) }

// A container's side of the wire, without a network device: that takes root.
func containerSide(t *testing.T, dial func(context.Context, int) (net.Conn, error)) func(port uint16) (*gonet.TCPConn, error) {
	c := containerOf(t, windows{host: dial})
	return func(port uint16) (*gonet.TCPConn, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		return gonet.DialContextTCP(ctx, c, tcpip.FullAddress{NIC: 1, Addr: address(channel.HostIP), Port: port}, ipv4.ProtocolNumber)
	}
}

func containerOf(t *testing.T, w windows) *stack.Stack {
	t.Helper()
	here, there := pipe.New("", "", hostMTU)
	s, err := answerFor(there, w)
	if err != nil {
		t.Fatal(err)
	}
	c := stack.New(stack.Options{NetworkProtocols: []stack.NetworkProtocolFactory{ipv4.NewProtocol}, TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol}})
	t.Cleanup(func() { s.Destroy(); c.Destroy() })
	if err := c.CreateNIC(1, here); err != nil {
		t.Fatal(err)
	}
	if err := c.AddProtocolAddress(1, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: address(hostSide).WithPrefix()}, stack.AddressProperties{}); err != nil {
		t.Fatal(err)
	}
	c.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	return c
}

func TestAnswerFor(t *testing.T) {
	open := containerSide(t, func(_ context.Context, port int) (net.Conn, error) {
		if port != 8080 {
			return nil, errors.New("nothing listens there")
		}
		near, far := net.Pipe()
		go func() {
			b, _ := io.ReadAll(io.LimitReader(far, 1<<20))
			far.Write([]byte(strings.ToUpper(string(b))))
			far.Close()
		}()
		return near, nil
	})
	if c, err := open(8081); err == nil {
		c.Close()
		t.Error("a port nothing listens on is open")
	} else if !strings.Contains(err.Error(), "refused") {
		t.Error("not refused, but:", err)
	}
	c, err := open(8080)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go c.Write([]byte(strings.Repeat("x", 1<<20)))
	b, err := io.ReadAll(c)
	if err != nil || string(b) != strings.Repeat("X", 1<<20) {
		t.Error(len(b), err)
	}
}

// The rest of the world, by way of Windows.
func TestAnswerForTheWorld(t *testing.T) {
	c := containerOf(t, windows{dial: func(_ context.Context, k channel.Kind, to string) (net.Conn, error) {
		if to != "10.1.2.3:443" && to != "10.1.2.3:53" {
			return nil, errors.New("not reached")
		}
		near, far := net.Pipe()
		go func() {
			defer far.Close()
			if k == channel.TCP {
				io.WriteString(far, to)
				return
			}
			for {
				b, err := channel.Framed(far)
				if err != nil {
					return
				}
				_ = channel.Frame(far, append([]byte("re "), b...))
			}
		}()
		return near, nil
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	at := func(ip string, port uint16) tcpip.FullAddress {
		return tcpip.FullAddress{NIC: 1, Addr: address(ip), Port: port}
	}
	x, err := gonet.DialContextTCP(ctx, c, at("10.1.2.3", 443), ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(x); string(b) != "10.1.2.3:443" {
		t.Errorf("%s", b)
	}
	if _, err := gonet.DialContextTCP(ctx, c, at("10.1.2.4", 443), ipv4.ProtocolNumber); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Error(err)
	}
	to := at("10.1.2.3", 53)
	u, err := gonet.DialUDP(c, nil, &to, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	_ = u.SetDeadline(time.Now().Add(5 * time.Second))
	for _, m := range []string{"one", "two"} {
		_, _ = u.Write([]byte(m))
		b := make([]byte, 50)
		if n, err := u.Read(b); err != nil || string(b[:n]) != "re "+m {
			t.Errorf("%v %s", err, b[:n])
		}
	}
}

func TestOwnNames(t *testing.T) {
	was, now := ownNames([]byte("# by WSL\nnameserver 10.255.255.254\nnameserver 1.1.1.1\nsearch company.example\n"))
	if s := string(now); was != "10.255.255.254" || !strings.Contains(s, "nameserver "+channel.Gate+"\n") || !strings.Contains(s, "search company.example\n") || strings.Contains(s, "1.1.1.1") {
		t.Error(was, s)
	}
	if was, _ := ownNames(now); was != "" {
		t.Error("it would ask itself: ", was)
	}
}

// What is asked of iptables: only a container's packets are ever marked, and what goes by Windows
// already goes on doing so.
func TestSetRoute(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	for _, name := range []string{"iptables", "ip"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho \"$@\" >>"+log+"\n[ ! -e "+dir+"/bad ]\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	rules := func(by bool) []string {
		t.Helper()
		_ = os.Remove(log)
		if err := setRoute(by); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
	marks := func(l []string) (n int) {
		for _, r := range l {
			if strings.Contains(r, "CONNMARK --set-mark") {
				n++
			}
		}
		return n
	}
	on, off := rules(true), rules(false)
	if marks(on) != 2 || marks(off) != 0 || !strings.HasSuffix(on[0], "-F "+wayChain) {
		t.Error(on, off)
	}
	for _, l := range [][]string{on, off} {
		if !strings.Contains(l[1], "-i lo -j RETURN") || !strings.Contains(strings.Join(l[:6], "\n"), "-i "+hostDevice+" -j RETURN") || !strings.Contains(l[len(l)-1], "--mark "+wayMark+" -j MARK") {
			t.Error(l)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "bad"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setRoute(true); err == nil || !strings.Contains(err.Error(), "iptables -F") {
		t.Error(err)
	}
	if err := ip("link"); err == nil {
		t.Error("ip's failure is not told")
	}
}
