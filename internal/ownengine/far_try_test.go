package ownengine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
)

// The company of TestHardVPN works by itself: its name server, its web and its registry are found
// through the tunnel, and not while its end is away.
func TestFarEnd(t *testing.T) {
	f := newFarEnd(t)
	inside, s := newWire(t)
	inside.tunnel(t, fmt.Sprintf("private_key=%s\npublic_key=%s\nendpoint=127.0.0.1:%d\nallowed_ip=0.0.0.0/0\n",
		hex.EncodeToString(f.client.Bytes()), hex.EncodeToString(f.private.PublicKey().Bytes()), f.port))
	me := tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4([4]byte{10, 77, 0, 2})}
	at := func(ip string, port uint16) tcpip.FullAddress {
		return tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFromSlice(net.ParseIP(ip).To4()), Port: port}
	}

	u, err := gonet.DialUDP(s, &me, &tcpip.FullAddress{NIC: 1, Addr: at(farDNS, 53).Addr, Port: 53}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: 7}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("git." + farZone + "."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	b, _ := q.Pack()
	_ = u.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := u.Write(b); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 1500)
	n, err := u.Read(got)
	var a dnsmessage.Message
	if err != nil || a.Unpack(got[:n]) != nil || len(a.Answers) != 1 || a.Answers[0].Body.GoString() != (&dnsmessage.AResource{A: [4]byte{10, 77, 1, 10}}).GoString() {
		t.Fatalf("%v %+v", err, a)
	}

	trusts := x509.NewCertPool()
	trusts.AddCert(f.ca)
	web := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: trusts},
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			port := uint16(443)
			if strings.HasSuffix(address, ":80") {
				port = 80
			}
			return gonet.DialContextTCP(ctx, s, at(farHost, port), ipv4.ProtocolNumber)
		}}}
	page := func(url string) (string, error) {
		r, err := web.Get(url)
		if err != nil {
			return "", err
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		return string(b), err
	}
	for url, want := range map[string]string{"http://git.sirket.example/": "from-the-company git.sirket.example", "https://git.sirket.example/v2/team/app/manifests/1": string(farImage().manifest)} {
		if got, err := page(url); err != nil || got != want {
			t.Errorf("%s: %q %v", url, got, err)
		}
	}
	if got, err := page("https://git.sirket.example/big"); err != nil || len(got) != 50<<20 {
		t.Error(len(got), err)
	}
	back := f.away()
	web.Timeout = time.Second
	if _, err := page("http://git.sirket.example/"); err == nil {
		t.Error("it answers while it is away")
	}
	back()
	web.Timeout = 15 * time.Second
	if _, err := page("http://git.sirket.example/"); err != nil {
		t.Error("it does not come back: ", err)
	}
}
