package outside

import (
	"context"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// Resolver is what Go's net.Resolver offers. On Windows that asks Windows: its hosts file, the name
// servers a VPN brought and the rules for a company's names are all honoured.
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupCNAME(ctx context.Context, host string) (string, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupNS(ctx context.Context, name string) ([]*net.NS, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
}

// Names answers the engine's DNS questions with what this computer finds.
type Names struct {
	Resolver Resolver
	// Fixed are names that are not looked up (host.docker.internal).
	Fixed map[string]netip.Addr
	// OnlyV4 leaves IPv6 addresses out: the way through Windows carries none, and a program that tries
	// one first would wait for it.
	OnlyV4 func() bool
	// Proxy tells whether an address is reached through the network's proxy. In a network whose name
	// servers do not know the internet, a name behind the proxy is given an address of ours, and what
	// is sent there goes to the proxy with its name.
	Proxy func(*url.URL) (*url.URL, error)

	mu    sync.Mutex
	known map[netip.Addr]named // whose address a container asked for
	given map[string]netip.Addr
	next  uint32
}

type named struct {
	name string
	at   time.Time
}

const (
	answerTTL = 10 // seconds: the network may change under it
	keepNames = 4096
)

// ours is a range that is never on the internet (RFC 2544).
var ours = netip.MustParsePrefix("198.18.0.0/15")

// NameOf is the name a container knows an address by; made up tells that the address is ours and leads
// nowhere without the name.
func (n *Names) NameOf(ip netip.Addr) (name string, madeUp bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.known[ip.Unmap()].name, ours.Contains(ip.Unmap())
}

func (n *Names) remember(ip netip.Addr, name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.known == nil {
		n.known = map[netip.Addr]named{}
	}
	if len(n.known) >= keepNames { // the older half goes, but not those that lead nowhere without their name
		var times []time.Time
		for _, x := range n.known {
			times = append(times, x.at)
		}
		mid := middle(times)
		for k, x := range n.known {
			if x.at.Before(mid) && !ours.Contains(k) {
				delete(n.known, k)
			}
		}
	}
	n.known[ip.Unmap()] = named{name, time.Now()}
}

func middle(t []time.Time) time.Time {
	lo, hi := t[0], t[0]
	for _, x := range t {
		if x.Before(lo) {
			lo = x
		}
		if x.After(hi) {
			hi = x
		}
	}
	return lo.Add(hi.Sub(lo) / 2)
}

func (n *Names) give(name string) netip.Addr {
	n.mu.Lock()
	ip, ok := n.given[name]
	if !ok {
		if n.given == nil {
			n.given = map[string]netip.Addr{}
		}
		n.next = n.next%(1<<17-2) + 1
		a := ours.Addr().As4()
		v := uint32(a[0])<<24 | uint32(a[1])<<16 + n.next
		ip = netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
		n.given[name] = ip
	}
	n.mu.Unlock()
	n.remember(ip, name)
	return ip
}

// ErrNotOurs is a kind of question this computer has no way to ask.
var ErrNotOurs = errors.New("not a question Windows answers")

// Answer gives the answer to one DNS message.
func (n *Names) Answer(ctx context.Context, question []byte) ([]byte, error) {
	var p dnsmessage.Parser
	head, err := p.Start(question)
	if err != nil {
		return nil, err
	}
	q, err := p.Question()
	if err != nil {
		return nil, err
	}
	if q.Class != dnsmessage.ClassINET || head.OpCode != 0 {
		return nil, ErrNotOurs
	}
	rows, code, err := n.find(ctx, q)
	if err != nil {
		return nil, err
	}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: head.ID, Response: true, RecursionDesired: head.RecursionDesired, RecursionAvailable: true, RCode: code})
	b.EnableCompression()
	if err := errors.Join(b.StartQuestions(), b.Question(q), b.StartAnswers()); err != nil {
		return nil, err
	}
	for _, r := range rows {
		h := dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: answerTTL}
		switch r := r.(type) {
		case *dnsmessage.AResource:
			err = b.AResource(h, *r)
		case *dnsmessage.AAAAResource:
			err = b.AAAAResource(h, *r)
		case *dnsmessage.CNAMEResource:
			err = b.CNAMEResource(h, *r)
		case *dnsmessage.MXResource:
			err = b.MXResource(h, *r)
		case *dnsmessage.NSResource:
			err = b.NSResource(h, *r)
		case *dnsmessage.TXTResource:
			err = b.TXTResource(h, *r)
		case *dnsmessage.SRVResource:
			err = b.SRVResource(h, *r)
		case *dnsmessage.PTRResource:
			err = b.PTRResource(h, *r)
		}
		if err != nil {
			return nil, err
		}
	}
	return b.Finish()
}

func (n *Names) find(ctx context.Context, q dnsmessage.Question) (rows []dnsmessage.ResourceBody, code dnsmessage.RCode, err error) {
	name := strings.ToLower(strings.TrimSuffix(q.Name.String(), "."))
	add := func(host string, make func(dnsmessage.Name) dnsmessage.ResourceBody) {
		if x, err := dnsmessage.NewName(strings.TrimSuffix(host, ".") + "."); err == nil {
			rows = append(rows, make(x))
		}
	}
	switch q.Type {
	case dnsmessage.TypeA, dnsmessage.TypeAAAA:
		var ips []netip.Addr
		if ip, ok := n.Fixed[name]; ok {
			ips = append(ips, ip)
		} else {
			var list []net.IPAddr
			list, err = n.Resolver.LookupIPAddr(ctx, name)
			for _, x := range list {
				if ip, ok := netip.AddrFromSlice(x.IP); ok {
					ips = append(ips, ip.Unmap())
				}
			}
			if err != nil && n.behindProxy(name) {
				ips, err = []netip.Addr{n.give(name)}, nil
			}
		}
		for _, ip := range ips {
			switch {
			case ip.Is4() && q.Type == dnsmessage.TypeA:
				n.remember(ip, name)
				rows = append(rows, &dnsmessage.AResource{A: ip.As4()})
			case ip.Is6() && q.Type == dnsmessage.TypeAAAA && (n.OnlyV4 == nil || !n.OnlyV4()):
				rows = append(rows, &dnsmessage.AAAAResource{AAAA: ip.As16()})
			}
		}
	case dnsmessage.TypeCNAME:
		var to string
		if to, err = n.Resolver.LookupCNAME(ctx, name); err == nil && !strings.EqualFold(strings.TrimSuffix(to, "."), name) {
			add(to, func(x dnsmessage.Name) dnsmessage.ResourceBody { return &dnsmessage.CNAMEResource{CNAME: x} })
		}
	case dnsmessage.TypeMX:
		var list []*net.MX
		list, err = n.Resolver.LookupMX(ctx, name)
		for _, m := range list {
			add(m.Host, func(x dnsmessage.Name) dnsmessage.ResourceBody {
				return &dnsmessage.MXResource{Pref: m.Pref, MX: x}
			})
		}
	case dnsmessage.TypeNS:
		var list []*net.NS
		list, err = n.Resolver.LookupNS(ctx, name)
		for _, s := range list {
			add(s.Host, func(x dnsmessage.Name) dnsmessage.ResourceBody { return &dnsmessage.NSResource{NS: x} })
		}
	case dnsmessage.TypeTXT:
		var list []string
		list, err = n.Resolver.LookupTXT(ctx, name)
		for _, t := range list {
			var parts []string
			for ; len(t) > 255; t = t[255:] {
				parts = append(parts, t[:255])
			}
			rows = append(rows, &dnsmessage.TXTResource{TXT: append(parts, t)})
		}
	case dnsmessage.TypeSRV:
		var list []*net.SRV
		_, list, err = n.Resolver.LookupSRV(ctx, "", "", name)
		for _, s := range list {
			add(s.Target, func(x dnsmessage.Name) dnsmessage.ResourceBody {
				return &dnsmessage.SRVResource{Priority: s.Priority, Weight: s.Weight, Port: s.Port, Target: x}
			})
		}
	case dnsmessage.TypePTR:
		ip, ok := reversed(name)
		if !ok {
			return nil, 0, ErrNotOurs
		}
		var list []string
		list, err = n.Resolver.LookupAddr(ctx, ip.String())
		for _, h := range list {
			add(h, func(x dnsmessage.Name) dnsmessage.ResourceBody { return &dnsmessage.PTRResource{PTR: x} })
		}
	default:
		return nil, 0, ErrNotOurs
	}
	if err != nil {
		if d, ok := errors.AsType[*net.DNSError](err); ok && d.IsNotFound {
			return nil, dnsmessage.RCodeNameError, nil
		}
		return nil, dnsmessage.RCodeServerFailure, nil
	}
	return rows, dnsmessage.RCodeSuccess, nil
}

func (n *Names) behindProxy(name string) bool {
	if n.Proxy == nil || !strings.Contains(name, ".") {
		return false // one without a dot is of this network, or a service that does not run
	}
	for _, end := range []string{".local", ".internal", ".arpa", ".localhost", ".lan"} {
		if strings.HasSuffix(name, end) {
			return false
		}
	}
	p, err := n.Proxy(&url.URL{Scheme: "https", Host: name, Path: "/"})
	return err == nil && p != nil
}

// reversed is the address of a name such as 4.3.2.1.in-addr.arpa.
func reversed(name string) (netip.Addr, bool) {
	if s, ok := strings.CutSuffix(name, ".in-addr.arpa"); ok {
		p := strings.Split(s, ".")
		if len(p) != 4 {
			return netip.Addr{}, false
		}
		ip, err := netip.ParseAddr(p[3] + "." + p[2] + "." + p[1] + "." + p[0])
		return ip, err == nil
	}
	s, ok := strings.CutSuffix(name, ".ip6.arpa")
	p := strings.Split(s, ".")
	if !ok || len(p) != 32 {
		return netip.Addr{}, false
	}
	var h strings.Builder
	for i := 31; i >= 0; i-- {
		h.WriteString(p[i])
	}
	b, err := hex.DecodeString(h.String())
	if err != nil {
		return netip.Addr{}, false
	}
	ip, ok := netip.AddrFromSlice(b)
	return ip, ok
}

// Failed is the answer to a question nobody could be asked.
func Failed(question []byte) []byte {
	if len(question) < 12 {
		return nil
	}
	b := append([]byte(nil), question...)
	b[2] |= 0x80
	b[3] = b[3]&0xf0 | byte(dnsmessage.RCodeServerFailure)
	return b
}

// Short is an answer for one datagram: one that does not fit tells to ask again over TCP.
func Short(answer []byte, limit int) []byte {
	if len(answer) <= limit {
		return answer
	}
	var p dnsmessage.Parser
	h, err := p.Start(answer)
	if err != nil {
		return answer[:limit]
	}
	q, err := p.Question()
	if err != nil {
		return answer[:limit]
	}
	h.Truncated = true
	b := dnsmessage.NewBuilder(nil, h)
	if err := errors.Join(b.StartQuestions(), b.Question(q)); err != nil {
		return nil
	}
	out, _ := b.Finish()
	return out
}
