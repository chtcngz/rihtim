package agent

import (
	"context"
	"errors"
	"io"
	"net"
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

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

func address(s string) tcpip.Address { return tcpip.AddrFromSlice(net.ParseIP(s).To4()) }

// A container's side of the wire, without a network device: that takes root.
func containerSide(t *testing.T, dial func(context.Context, int) (net.Conn, error)) func(port uint16) (*gonet.TCPConn, error) {
	t.Helper()
	here, there := pipe.New("", "", hostMTU)
	s, err := answerFor(there, dial)
	if err != nil {
		t.Fatal(err)
	}
	c := stack.New(stack.Options{NetworkProtocols: []stack.NetworkProtocolFactory{ipv4.NewProtocol}, TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol}})
	t.Cleanup(func() { s.Destroy(); c.Destroy() })
	if err := c.CreateNIC(1, here); err != nil {
		t.Fatal(err)
	}
	if err := c.AddProtocolAddress(1, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: address(hostSide).WithPrefix()}, stack.AddressProperties{}); err != nil {
		t.Fatal(err)
	}
	c.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	return func(port uint16) (*gonet.TCPConn, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		return gonet.DialContextTCP(ctx, c, tcpip.FullAddress{NIC: 1, Addr: address(channel.HostIP), Port: port}, ipv4.ProtocolNumber)
	}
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
