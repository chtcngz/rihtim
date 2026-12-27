package docker

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDomainName(t *testing.T) {
	for in, want := range map[string]string{
		"api.shop":              "api.shop.localhost",
		"My_App":                "my-app.localhost",
		"shop-web-1":            "shop-web-1.localhost",
		"--x__y--":              "x-y.localhost",
		"a..b":                  "a.b.localhost",
		"_":                     "",
		"":                      "",
		strings.Repeat("a", 70): strings.Repeat("a", 63) + ".localhost",
	} {
		if got := domainName(in); got != want {
			t.Errorf("domainName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDomainTable(t *testing.T) {
	pub := func(public, private int) Port {
		return Port{Host: "0.0.0.0", Public: public, Private: private, Protocol: "tcp"}
	}
	exposed := func(private int) Port { return Port{Private: private, Protocol: "tcp"} }
	cs := []Container{
		{ID: "a1", Name: "shop-api-1", State: "running", Project: "shop", Service: "api", Ports: []Port{pub(8081, 8080), {Host: "::", Public: 8081, Private: 8080, Protocol: "tcp"}}, IPs: []string{"172.18.0.2"}},
		{ID: "a2", Name: "shop-api-2", State: "running", Project: "shop", Service: "api", Ports: []Port{pub(8082, 8080)}, IPs: []string{"172.18.0.3"}},
		// Only a database port: no name.
		{ID: "db", Name: "shop-db-1", State: "running", Project: "shop", Service: "db", Ports: []Port{pub(5432, 5432)}},
		// Exposed only: a name only where its address is reached.
		{ID: "w", Name: "shop-web-1", State: "running", Project: "shop", Service: "web", Ports: []Port{exposed(80), exposed(5432)}, IPs: []string{"172.18.0.4"}},
		// The label's port, and its names; one of them is another's service name: the label wins.
		{ID: "x", Name: "extra", State: "running", Labels: map[string]string{LabelDomain: "store, api.shop.localhost", LabelDomainPort: "3000"},
			Ports: []Port{pub(9000, 9000), pub(3001, 3000)}},
		{ID: "s", Name: "stopped", State: "exited", Ports: []Port{pub(7000, 80)}},
		// HTTP ranks before a port of its own; udp is never one.
		{ID: "m", Name: "multi", State: "running", Ports: []Port{pub(9001, 9229), pub(8000, 8000), {Host: "0.0.0.0", Public: 53, Private: 80, Protocol: "udp"}}},
		// Published on this machine's loopback only.
		{ID: "l", Name: "loop", State: "running", Ports: []Port{{Host: "127.0.0.1", Public: 4443, Private: 443, Protocol: "tcp"}}},
	}

	hosts := func(ds []Domain) map[string]Domain {
		m := map[string]Domain{}
		for _, d := range ds {
			if _, dup := m[d.Host]; dup {
				t.Errorf("%s twice", d.Host)
			}
			m[d.Host] = d
		}
		return m
	}

	got := hosts(DomainTable(cs, "localhost", true, false))
	want := map[string]struct {
		id, target string
		port       int
	}{
		"store.localhost":      {"x", "localhost:3001", 3000},
		"api.shop.localhost":   {"x", "localhost:3001", 3000},
		"extra.localhost":      {"x", "localhost:3001", 3000},
		"shop-api-1.localhost": {"a1", "localhost:8081", 8080},
		"shop-api-2.localhost": {"a2", "localhost:8082", 8080},
		"multi.localhost":      {"m", "localhost:8000", 8000},
		"loop.localhost":       {"l", "127.0.0.1:4443", 443},
	}
	if len(got) != len(want) {
		t.Errorf("got %d names, want %d: %v", len(got), len(want), got)
	}
	for h, w := range want {
		d, ok := got[h]
		if !ok {
			t.Errorf("no %s", h)
			continue
		}
		if d.ID != w.id || d.Target != w.target || d.Port != w.port || d.Direct {
			t.Errorf("%s = %+v, want %+v", h, d, w)
		}
	}
	if !got["loop.localhost"].HTTPS || got["multi.localhost"].HTTPS {
		t.Errorf("https: only a container's 443 or 8443")
	}

	// Its address reached: the exposed port gets a name, the published one still goes by its port.
	direct := hosts(DomainTable(cs, "localhost", true, true))
	if d := direct["web.shop.localhost"]; d.Target != "172.18.0.4:80" || !d.Direct || d.Port != 80 {
		t.Errorf("web.shop.localhost = %+v", d)
	}
	if d := direct["shop-api-1.localhost"]; d.Target != "localhost:8081" || d.Direct {
		t.Errorf("shop-api-1.localhost = %+v", d)
	}

	// A remote engine: its host, and nothing published on its loopback.
	remote := hosts(DomainTable(cs, "10.0.0.5", false, true))
	if d := remote["shop-api-1.localhost"]; d.Target != "10.0.0.5:8081" {
		t.Errorf("remote shop-api-1.localhost = %+v", d)
	}
	if _, ok := remote["loop.localhost"]; ok {
		t.Errorf("a remote engine's loopback port got a name")
	}

	// This computer's engine at an address (tcp://127.0.0.1, WSL's own): its loopback is this one's.
	for _, addr := range []string{"127.0.0.1", "172.24.0.1"} {
		if d := hosts(DomainTable(cs, addr, true, false))["loop.localhost"]; d.Target != "127.0.0.1:4443" {
			t.Errorf("engine at %s: loop.localhost = %+v", addr, d)
		}
	}

	// A compose service's name goes to its first replica when no label takes it.
	only := hosts(DomainTable(cs[:2], "localhost", true, false))
	if only["api.shop.localhost"].ID != "a1" {
		t.Errorf("api.shop.localhost = %+v, want the first replica", only["api.shop.localhost"])
	}
	// A container's names together, in the containers' order.
	list := DomainTable(cs[:2], "localhost", true, false)
	if len(list) != 3 || list[0].Host != "api.shop.localhost" || list[1].Host != "shop-api-1.localhost" || list[2].Host != "shop-api-2.localhost" {
		t.Errorf("order: %+v", list)
	}
}

func TestDomainProxy(t *testing.T) {
	var seen *http.Request
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		_, _ = io.WriteString(w, "hello from "+r.URL.Path)
	}))
	defer app.Close()
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := dead.Addr().String()
	dead.Close()

	table := []Domain{
		{Host: "api.shop.localhost", ID: "a1", Name: "shop-api-1", Port: 8080, Target: strings.TrimPrefix(app.URL, "http://")},
		{Host: "gone.localhost", ID: "g", Name: "gone", Port: 80, Target: deadAddr},
	}
	proxy := httptest.NewServer(NewDomainProxy(func() []Domain { return table }, 7080))
	defer proxy.Close()

	get := func(host, path string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", proxy.URL+path, nil)
		req.Host = host
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}

	if code, body := get("API.shop.localhost:7080", "/x?y=1"); code != 200 || body != "hello from /x" {
		t.Errorf("proxied: %d %q", code, body)
	}
	if seen == nil || seen.Host != "API.shop.localhost:7080" || seen.Header.Get("X-Forwarded-Host") != "API.shop.localhost:7080" || seen.URL.RawQuery != "y=1" {
		t.Errorf("the app saw %+v", seen)
	}
	if code, body := get("nothing.localhost", "/"); code != 404 || !strings.Contains(body, "api.shop.localhost") || !strings.Contains(body, "http://api.shop.localhost:7080/") {
		t.Errorf("unknown name: %d %q", code, body)
	}
	if code, body := get("localhost:7080", "/"); code != 200 || !strings.Contains(body, "gone.localhost") {
		t.Errorf("index: %d %q", code, body)
	}
	if code, _ := get("evil.example", "/"); code != http.StatusMisdirectedRequest {
		t.Errorf("another name: %d", code)
	}
	if code, body := get("gone.localhost", "/"); code != http.StatusBadGateway || !strings.Contains(body, "did not answer") {
		t.Errorf("nothing listening: %d %q", code, body)
	}

	// A container started a moment ago: not in the table yet, in the fresh one.
	late := NewDomainProxy(func() []Domain { return table[:1] }, 7080)
	asked := 0
	late.Fresh = func(context.Context) []Domain {
		asked++
		return append(table[:1:1], Domain{Host: "late.localhost", Name: "late", Port: 80, Target: table[0].Target})
	}
	proxy.Config.Handler = late
	if code, body := get("late.localhost", "/new"); code != 200 || body != "hello from /new" || asked != 1 {
		t.Errorf("late: %d %q, read again %d times", code, body, asked)
	}
	if code, _ := get("api.shop.localhost", "/"); code != 200 || asked != 1 {
		t.Errorf("a name in the table read the containers again")
	}
}

func TestDomainURL(t *testing.T) {
	if u := DomainURL("a.localhost", 80); u != "http://a.localhost/" {
		t.Error(u)
	}
	if u := DomainURL("a.localhost", 7080); u != "http://a.localhost:7080/" {
		t.Error(u)
	}
}

// An upgraded connection (a dev server's WebSocket, for hot reload) goes through both ways.
func TestDomainProxyUpgrade(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" {
			http.Error(w, "no upgrade", http.StatusBadRequest)
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		_ = rw.Flush()
		buf := make([]byte, 4)
		if _, err := io.ReadFull(rw, buf); err == nil {
			_, _ = rw.Write(append([]byte("echo:"), buf...))
			_ = rw.Flush()
		}
	}))
	defer app.Close()
	table := []Domain{{Host: "ws.localhost", Name: "ws", Port: 80, Target: strings.TrimPrefix(app.URL, "http://")}}
	proxy := httptest.NewServer(NewDomainProxy(func() []Domain { return table }, 7080))
	defer proxy.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(proxy.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "GET /hmr HTTP/1.1\r\nHost: ws.localhost:7080\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	head := make([]byte, 0, 256)
	one := make([]byte, 1)
	for !strings.HasSuffix(string(head), "\r\n\r\n") {
		if _, err := conn.Read(one); err != nil {
			t.Fatalf("read %q: %v", head, err)
		}
		head = append(head, one[0])
	}
	if !strings.HasPrefix(string(head), "HTTP/1.1 101") {
		t.Fatalf("answer: %q", head)
	}
	_, _ = io.WriteString(conn, "ping")
	got := make([]byte, 9)
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != "echo:ping" {
		t.Errorf("through the upgrade: %q %v", got, err)
	}
}
