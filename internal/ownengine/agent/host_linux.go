package agent

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// Windows, as the containers reach it, is an address with a network stack of its own behind it: a
// container is answered only once Windows has, so a port nothing listens on there is refused, as it
// would be next door. Taking the connection first and asking then would show every port as open, and
// whoever looks whether a program runs in the IDE (Rıhtım's switch does) would find one always.
// The kernel does not offer that; gVisor's stack does.

// The same goes for the rest of the world where it is reached by way of Windows (network_linux.go sends
// it here then): a connection is answered once Windows has it, and Windows' own refusal is passed on.

// windows is what the stack's connections are opened with; to is ip:port.
type windows struct {
	host func(ctx context.Context, port int) (net.Conn, error) // a port of Windows itself
	dial func(ctx context.Context, k channel.Kind, to string) (net.Conn, error)
}

// Datagrams have no end: they are held together for as long as some come.
const udpIdle = 2 * time.Minute

// answerFor has what comes over link answered.
func answerFor(link stack.LinkEndpoint, w windows) (*stack.Stack, error) {
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol, icmp.NewProtocol4}, // answers a ping too
	})
	sack := tcpip.TCPSACKEnabled(true)
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	window := tcpip.TCPReceiveBufferSizeRangeOption{Min: 4 << 10, Default: 1 << 20, Max: 4 << 20}
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &window)
	f := tcp.NewForwarder(s, 0, 1024, func(r *tcp.ForwarderRequest) {
		ctx, cancel := context.WithTimeout(context.Background(), hostTimeout)
		defer cancel()
		var to net.Conn
		var err error
		if at := r.ID(); at.LocalAddress == windowsAt {
			to, err = w.host(ctx, int(at.LocalPort))
		} else {
			to, err = w.dial(ctx, channel.TCP, net.JoinHostPort(at.LocalAddress.String(), strconv.Itoa(int(at.LocalPort))))
		}
		if err != nil {
			r.Complete(true) // refused
			return
		}
		var q waiter.Queue
		ep, bad := r.CreateEndpoint(&q)
		r.Complete(false)
		if bad != nil {
			to.Close()
			return
		}
		go channel.Join(gonet.NewTCPConn(&q, ep), to)
	})
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, f.HandlePacket)
	s.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(s, func(r *udp.ForwarderRequest) bool {
		var q waiter.Queue
		ep, bad := r.CreateEndpoint(&q)
		if bad != nil {
			return false
		}
		at := r.ID()
		go datagrams(gonet.NewUDPConn(&q, ep), w, net.JoinHostPort(at.LocalAddress.String(), strconv.Itoa(int(at.LocalPort))))
		return true
	}).HandlePacket)
	if err := s.CreateNIC(1, link); err != nil {
		return nil, errors.New(err.String())
	}
	// Every address is ours to answer for, and to answer from.
	if err := s.SetPromiscuousMode(1, true); err != nil {
		return nil, errors.New(err.String())
	}
	if err := s.SetSpoofing(1, true); err != nil {
		return nil, errors.New(err.String())
	}
	at := tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: windowsAt.WithPrefix()}
	if err := s.AddProtocolAddress(1, at, stack.AddressProperties{}); err != nil {
		return nil, errors.New(err.String())
	}
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	return s, nil
}

var windowsAt = tcpip.AddrFromSlice(net.ParseIP(channel.HostIP).To4())

// datagrams carries those between a program in a container and address, until none came for a while.
func datagrams(here net.Conn, w windows, address string) {
	defer here.Close()
	ctx, cancel := context.WithTimeout(context.Background(), hostTimeout)
	there, err := w.dial(ctx, channel.UDP, address)
	cancel()
	if err != nil {
		return
	}
	defer there.Close()
	idle := time.AfterFunc(udpIdle, func() { here.Close(); there.Close() })
	defer idle.Stop()
	var both sync.WaitGroup
	both.Go(func() {
		defer there.Close()
		b := make([]byte, 64<<10)
		for {
			n, err := here.Read(b)
			if err != nil || channel.Frame(there, b[:n]) != nil {
				return
			}
			idle.Reset(udpIdle)
		}
	})
	both.Go(func() {
		defer here.Close()
		for {
			b, err := channel.Framed(there)
			if err != nil {
				return
			}
			if _, err := here.Write(b); err != nil {
				return
			}
			idle.Reset(udpIdle)
		}
	})
	both.Wait()
}
