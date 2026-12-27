package outside

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

type book struct{ Resolver }

func (book) LookupIPAddr(_ context.Context, h string) ([]net.IPAddr, error) {
	switch h {
	case "git.company.example":
		return []net.IPAddr{{IP: net.ParseIP("10.1.2.3")}, {IP: net.ParseIP("fd00::7")}}, nil
	case "slow.example":
		return nil, &net.DNSError{Err: "timeout", IsTimeout: true}
	}
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}

func (book) LookupTXT(context.Context, string) ([]string, error) {
	return []string{strings.Repeat("x", 600)}, nil
}

func (book) LookupAddr(_ context.Context, a string) ([]string, error) {
	return []string{"back-" + strings.NewReplacer(".", "-", ":", "-").Replace(a) + ".example."}, nil
}

func question(t *testing.T, name string, kind dnsmessage.Type) []byte {
	b, err := (&dnsmessage.Message{Header: dnsmessage.Header{ID: 7, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: kind, Class: dnsmessage.ClassINET}}}).Pack()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestNames(t *testing.T) {
	v4 := false
	n := &Names{Resolver: book{}, OnlyV4: func() bool { return v4 }, Fixed: map[string]netip.Addr{"host.docker.internal": netip.MustParseAddr("192.168.65.254")}}
	ask := func(name string, kind dnsmessage.Type) dnsmessage.Message {
		t.Helper()
		a, err := n.Answer(t.Context(), question(t, name, kind))
		if err != nil {
			t.Fatal(name, err)
		}
		var m dnsmessage.Message
		if err := m.Unpack(a); err != nil {
			t.Fatal(name, err)
		}
		if m.ID != 7 || !m.Response || len(m.Questions) != 1 {
			t.Errorf("%s: %+v", name, m.Header)
		}
		return m
	}
	if m := ask("Git.Company.example.", dnsmessage.TypeA); len(m.Answers) != 1 || m.Answers[0].Body.(*dnsmessage.AResource).A != [4]byte{10, 1, 2, 3} {
		t.Errorf("%+v", m)
	}
	if name, made := n.NameOf(netip.MustParseAddr("10.1.2.3")); name != "git.company.example" || made {
		t.Error(name, made)
	}
	if m := ask("git.company.example.", dnsmessage.TypeAAAA); len(m.Answers) != 1 {
		t.Errorf("%+v", m)
	}
	v4 = true
	if m := ask("git.company.example.", dnsmessage.TypeAAAA); len(m.Answers) != 0 || m.RCode != dnsmessage.RCodeSuccess {
		t.Errorf("no IPv6 goes by way of Windows: %+v", m)
	}
	if m := ask("host.docker.internal.", dnsmessage.TypeA); len(m.Answers) != 1 {
		t.Errorf("%+v", m)
	}
	if m := ask("nobody.example.", dnsmessage.TypeA); m.RCode != dnsmessage.RCodeNameError {
		t.Errorf("%+v", m)
	}
	if m := ask("slow.example.", dnsmessage.TypeA); m.RCode != dnsmessage.RCodeServerFailure {
		t.Errorf("a name server that does not answer is not a name that is not there: %+v", m)
	}
	if m := ask("a.example.", dnsmessage.TypeTXT); len(m.Answers) != 1 || len(strings.Join(m.Answers[0].Body.(*dnsmessage.TXTResource).TXT, "")) != 600 {
		t.Errorf("%+v", m)
	}
	if m := ask("4.3.2.1.in-addr.arpa.", dnsmessage.TypePTR); m.Answers[0].Body.(*dnsmessage.PTRResource).PTR.String() != "back-1-2-3-4.example." {
		t.Errorf("%+v", m)
	}
	if _, err := n.Answer(t.Context(), question(t, "a.example.", dnsmessage.TypeSOA)); !errors.Is(err, ErrNotOurs) {
		t.Error(err)
	}
	long, _ := n.Answer(t.Context(), question(t, "a.example.", dnsmessage.TypeTXT))
	var m dnsmessage.Message
	if err := m.Unpack(Short(long, 512)); err != nil || !m.Truncated || len(m.Answers) != 0 {
		t.Errorf("%v %+v", err, m.Header)
	}
	if err := m.Unpack(Failed(question(t, "a.example.", dnsmessage.TypeA))); err != nil || m.RCode != dnsmessage.RCodeServerFailure || !m.Response {
		t.Errorf("%v %+v", err, m.Header)
	}
}

// In a network whose name servers know nothing of the internet, the proxy is told the name.
func TestNamesBehindAProxy(t *testing.T) {
	n := &Names{Resolver: book{}, Proxy: func(u *url.URL) (*url.URL, error) {
		if strings.HasSuffix(u.Host, ".company.example") {
			return nil, nil
		}
		return &url.URL{Scheme: "http", Host: "proxy:8080"}, nil
	}}
	at := func(name string) (netip.Addr, bool) {
		a, err := n.Answer(t.Context(), question(t, name, dnsmessage.TypeA))
		if err != nil {
			t.Fatal(err)
		}
		var m dnsmessage.Message
		if err := m.Unpack(a); err != nil || len(m.Answers) == 0 {
			return netip.Addr{}, false
		}
		return netip.AddrFrom4(m.Answers[0].Body.(*dnsmessage.AResource).A), true
	}
	ip, ok := at("registry.example.")
	if name, made := n.NameOf(ip); !ok || name != "registry.example" || !made {
		t.Error(ip, name, made)
	}
	if again, _ := at("registry.example."); again != ip {
		t.Error("another address for the same name: ", again)
	}
	if other, _ := at("other.example."); other == ip {
		t.Error("one address for two names")
	}
	for _, name := range []string{"service.", "gone.company.example.", "printer.local."} {
		if ip, ok := at(name); ok {
			t.Errorf("%s got %s", name, ip)
		}
	}
}

func TestReversed(t *testing.T) {
	for in, want := range map[string]string{
		"1.0.0.127.in-addr.arpa": "127.0.0.1", "0.127.in-addr.arpa": "", "a.example": "",
		"1." + strings.Repeat("0.", 27) + "0.0.d.f.ip6.arpa": "fd00::1",
	} {
		ip, ok := reversed(in)
		if ok != (want != "") || ok && ip.String() != want {
			t.Errorf("reversed(%s) = %v %v", in, ip, ok)
		}
	}
}

// It does not grow without end, and an address of ours keeps its name: without it, it leads nowhere.
func TestOldNamesAreForgotten(t *testing.T) {
	n := &Names{}
	given := n.give("behind.example")
	for i := range 3 * keepNames {
		n.remember(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}), "x")
	}
	if len(n.known) > keepNames+1 {
		t.Error(len(n.known))
	}
	if name, made := n.NameOf(given); name != "behind.example" || !made {
		t.Error(name, made)
	}
	last := 3*keepNames - 1
	if name, _ := n.NameOf(netip.AddrFrom4([4]byte{10, byte(last >> 16), byte(last >> 8), byte(last)})); name != "x" {
		t.Error("the newest is gone")
	}
}
