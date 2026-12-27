package agent

import (
	"context"
	"errors"
	"net"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/waiter"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// Windows, as the containers reach it, is an address with a network stack of its own behind it: a
// container is answered only once Windows has, so a port nothing listens on there is refused, as it
// would be next door. Taking the connection first and asking then would show every port as open, and
// whoever looks whether a program runs in the IDE (Rıhtım's switch does) would find one always.
// The kernel does not offer that; gVisor's stack does.

// answerFor has what comes over link for channel.HostIP answered: dial opens a port of Windows.
func answerFor(link stack.LinkEndpoint, dial func(ctx context.Context, port int) (net.Conn, error)) (*stack.Stack, error) {
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, icmp.NewProtocol4}, // answers a ping too
	})
	sack := tcpip.TCPSACKEnabled(true)
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	window := tcpip.TCPReceiveBufferSizeRangeOption{Min: 4 << 10, Default: 1 << 20, Max: 4 << 20}
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &window)
	f := tcp.NewForwarder(s, 0, 1024, func(r *tcp.ForwarderRequest) {
		ctx, cancel := context.WithTimeout(context.Background(), hostTimeout)
		defer cancel()
		to, err := dial(ctx, int(r.ID().LocalPort))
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
	if err := s.CreateNIC(1, link); err != nil {
		return nil, errors.New(err.String())
	}
	at := tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: tcpip.AddrFromSlice(net.ParseIP(channel.HostIP).To4()).WithPrefix()}
	if err := s.AddProtocolAddress(1, at, stack.AddressProperties{}); err != nil {
		return nil, errors.New(err.String())
	}
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	return s, nil
}
