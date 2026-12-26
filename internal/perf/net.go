package perf

import (
	"encoding/hex"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/shirou/gopsutil/v4/net"
)

// endpoint reads an address of /proc/net/tcp or tcp6: 0100007F:1538, each 32 bits in the machine's order.
func endpoint(s string) (netip.AddrPort, bool) {
	addr, port, ok := strings.Cut(s, ":")
	b, err := hex.DecodeString(addr)
	p, err2 := strconv.ParseUint(port, 16, 16)
	if !ok || err != nil || err2 != nil || len(b) != 4 && len(b) != 16 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		slices.Reverse(b[i : i+4])
	}
	a, _ := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(a.Unmap(), uint16(p)), true
}

// Clients are the addresses connected to a port something in the container listens on, from its
// /proc/net/tcp and tcp6. It tells who uses a pooler, whose own console may refuse us.
func Clients(tables string) []string {
	const established, listen = "01", "0A"
	ports := map[uint16]bool{}
	type link struct{ local, remote netip.AddrPort }
	var links []link
	for line := range strings.Lines(tables) {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		local, ok := endpoint(f[1])
		remote, ok2 := endpoint(f[2])
		if !ok || !ok2 {
			continue
		}
		switch f[3] {
		case listen:
			ports[local.Port()] = true
		case established:
			links = append(links, link{local, remote})
		}
	}
	var out []string
	for _, l := range links {
		if ports[l.local.Port()] && !l.remote.Addr().IsLoopback() {
			out = append(out, l.remote.Addr().String())
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// HostUsers finds, of this computer's programs, those connected to one of the ports, each by a port it
// listens on itself (listens: port to service). known is false where one of them listens on none of
// those, or cannot be seen.
func HostUsers(ports []int, listens map[int]string) (names []string, known bool) {
	all, err := net.Connections("tcp")
	if err != nil {
		return nil, false
	}
	return hostUsers(all, ports, listens)
}

func hostUsers(all []net.ConnectionStat, ports []int, listens map[int]string) (names []string, known bool) {
	service := map[int32]string{}
	servers := map[int32]bool{}
	for _, c := range all {
		if c.Status != "LISTEN" {
			continue
		}
		if name := listens[int(c.Laddr.Port)]; name != "" && c.Pid != 0 {
			service[c.Pid] = name
		}
		if slices.Contains(ports, int(c.Laddr.Port)) {
			servers[c.Pid] = true
		}
	}
	known = true
	for _, c := range all {
		// Docker's own end of the connection has the port on its side.
		if c.Status != "ESTABLISHED" || !slices.Contains(ports, int(c.Raddr.Port)) || c.Pid != 0 && servers[c.Pid] {
			continue
		}
		if name := service[c.Pid]; name != "" {
			names = append(names, name)
		} else {
			known = false
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	return names, known && len(names) > 0
}
