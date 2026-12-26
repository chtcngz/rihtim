package docker

import (
	"net"
	"net/url"
	"os"
	"strings"
)

// EngineIsLocal tells whether the engine publishes ports on this computer (Docker Desktop, an engine
// here or in its WSL), not on another host: only then does a port taken here keep a container from
// starting, and only then is a port published on 127.0.0.1 reached from here.
func EngineIsLocal() bool {
	cl := DefaultManager().ActiveClient()
	return cl == nil || cl.IsLocal()
}

// IsLocal tells it of this client's engine. An address alone does not make an engine remote: Docker
// Desktop's tcp://localhost:2375 and an engine in WSL are this computer's.
func (c *Client) IsLocal() bool {
	u, err := url.Parse(c.EffectiveHost())
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "unix", "npipe", "":
		return true
	case "ssh": // localhost is a tunnel or a virtual machine there: its ports are not here
		return false
	}
	return isThisComputer(u.Hostname())
}

// engineAt gives the address published ports are reached at, and whether the engine is this computer's.
func engineAt(c *Client) (address string, local bool) {
	if c == nil {
		return "localhost", true
	}
	return c.HostAddress(), c.IsLocal()
}

// iface is a network interface's name and addresses.
type iface struct {
	name  string
	addrs []net.Addr
}

// ownInterfaces are this computer's; a variable for the tests.
var ownInterfaces = func() []iface {
	list, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []iface
	for _, i := range list {
		if addrs, err := i.Addrs(); err == nil {
			out = append(out, iface{i.Name, addrs})
		}
	}
	return out
}

// isThisComputer tells whether a host name or address is this computer. No name is looked up in the
// DNS: the answer is waited for by the window.
func isThisComputer(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	switch host {
	case "", "localhost", "host.docker.internal", "kubernetes.docker.internal": // Docker Desktop's names of it
		return true
	}
	if own, err := os.Hostname(); err == nil && strings.EqualFold(own, host) {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	for _, i := range ownInterfaces() {
		// Windows' adapter to WSL, "vEthernet (WSL (Hyper-V firewall))": what is behind it is WSL,
		// whose published ports Windows passes on from its own localhost.
		wsl := strings.HasPrefix(i.name, "vEthernet (WSL")
		for _, a := range i.addrs {
			if n, ok := a.(*net.IPNet); ok && (n.IP.Equal(ip) || wsl && n.Contains(ip)) {
				return true
			}
		}
	}
	return false
}
