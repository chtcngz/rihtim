package ownengine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fronted is a Proxy before engine, and its address.
func fronted(t testing.TB, engine http.Handler) (*Proxy, *httptest.Server) {
	t.Helper()
	behind := httptest.NewServer(engine)
	p := NewProxy(func() (net.Conn, error) { return net.Dial("tcp", behind.Listener.Addr().String()) },
		func(context.Context) error { return nil }, func(int) string { return "" })
	front := httptest.NewServer(p)
	t.Cleanup(func() { front.Close(); behind.Close() })
	return p, front
}

func call(t testing.TB, method, url, body string) (int, string) {
	t.Helper()
	q, _ := http.NewRequest(method, url, strings.NewReader(body))
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b)
}

func TestProxyTranslatesBothWays(t *testing.T) {
	_, front := fronted(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method == "POST" {
			if int64(len(b)) != r.ContentLength || r.URL.RawQuery != "name=a%2Fb" || r.Header.Get("X-Forwarded-For") != "" {
				t.Error(r.ContentLength, r.URL, r.Header)
			}
			w.WriteHeader(201)
			w.Write(b)
			return
		}
		io.WriteString(w, `{"Mounts":[{"Type":"bind","Source":"/mnt/c/x"}]}`)
	}))
	if code, b := call(t, "POST", front.URL+"/v1.51/containers/create?name=a%2Fb", `{"HostConfig":{"Binds":["C:\\x:/x"]}}`); code != 201 || !strings.Contains(b, `/mnt/c/x:/x`) {
		t.Error(code, b)
	}
	if _, b := call(t, "GET", front.URL+"/containers/a/json", ""); !strings.Contains(b, `C:\\x`) {
		t.Error(b)
	}
}

func TestProxyPassesOutputAsItComes(t *testing.T) {
	more := make(chan bool)
	_, front := fronted(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "one")
		w.(http.Flusher).Flush()
		<-more
		fmt.Fprintln(w, "two")
	}))
	r, err := http.Get(front.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	in := bufio.NewReader(r.Body)
	if l, _ := in.ReadString('\n'); l != "one\n" {
		t.Fatal(l)
	}
	close(more)
	if l, _ := in.ReadString('\n'); l != "two\n" {
		t.Error(l)
	}
}

// docker run -i: a connection of its own, whose input ends before its output.
func TestProxyUpgrades(t *testing.T) {
	_, front := fronted(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, _ := io.ReadAll(r.Body)
		c, buf, _ := http.NewResponseController(w).Hijack()
		fmt.Fprint(c, "HTTP/1.1 101 UPGRADED\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
		in, _ := io.ReadAll(buf)
		fmt.Fprintf(c, "%s|%s", start, in)
		c.Close()
	}))
	c, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(c, "POST /exec/1/start HTTP/1.1\r\nHost: docker\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: 2\r\n\r\n{}")
	in := bufio.NewReader(c)
	r, err := http.ReadResponse(in, nil)
	if err != nil || r.StatusCode != 101 {
		t.Fatal(r, err)
	}
	fmt.Fprint(c, "typed")
	c.(*net.TCPConn).CloseWrite()
	if b, err := io.ReadAll(in); string(b) != "{}|typed" || err != nil {
		t.Errorf("%q %v", b, err)
	}
}

func TestProxyTellsWhyTheEngineIsAway(t *testing.T) {
	p, front := fronted(t, http.NotFoundHandler())
	p.Wait = func(context.Context) error { return errors.New("the disk is full") }
	if code, b := call(t, "GET", front.URL+"/_ping", ""); code != 503 || b != `{"message":"the disk is full"}`+"\n" {
		t.Error(code, b)
	}
	p.Wait = func(context.Context) error { return nil }
	p.Dial = func() (net.Conn, error) { return nil, errors.New("gone") }
	if code, b := call(t, "GET", front.URL+"/_ping", ""); code != 502 || !strings.Contains(b, "gone") {
		t.Error(code, b)
	}
}

// "docker run --rm" waits until its container is gone, also when its start was refused.
func TestProxyRemovesWhatCouldNotStart(t *testing.T) {
	for _, rm := range []bool{true, false} {
		deleted := ""
		p, front := fronted(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "DELETE" {
				deleted = r.URL.Path
				w.WriteHeader(204)
				return
			}
			fmt.Fprintf(w, `{"HostConfig":{"AutoRemove":%v,"PortBindings":{"80/tcp":[{"HostPort":"8081"}]}}}`, rm)
		}))
		p.Owner = func(int) string { return "node.exe" }
		if code, b := call(t, "POST", front.URL+"/v1.51/containers/a/start", ""); code != 500 {
			t.Error(code, b)
		}
		if (deleted == "/v1.51/containers/a") != rm || !rm && deleted != "" {
			t.Errorf("--rm %v: removed %q", rm, deleted)
		}
	}
}

// The engine does not see a program of Windows on the port: the start is refused, with its name.
func TestProxyRefusesATakenPort(t *testing.T) {
	started, runs := 0, false
	p, front := fronted(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			started++
			w.WriteHeader(204)
			return
		}
		fmt.Fprintf(w, `{"State":{"Running":%v},"HostConfig":{"PortBindings":{"53/udp":[{"HostPort":"8080"}],"80/tcp":[{"HostPort":""},{"HostPort":"8081"}]}}}`, runs)
	}))
	p.Owner = func(port int) string {
		if port == 8080 {
			return "udp.exe"
		}
		return "node.exe (12)"
	}
	if code, b := call(t, "POST", front.URL+"/v1.51/containers/a/start", ""); code != 500 || !strings.Contains(b, "ports are not available") || !strings.Contains(b, "8081: address already in use on Windows by node.exe (12)") || started != 0 {
		t.Error(code, b, started)
	}
	runs = true // it holds the port itself
	if code, _ := call(t, "POST", front.URL+"/v1.51/containers/a/restart", ""); code != 204 {
		t.Error(code)
	}
	runs = false
	p.Owner = func(int) string { return "" }
	if code, _ := call(t, "POST", front.URL+"/containers/a/start", ""); code != 204 || started != 2 {
		t.Error(code, started)
	}
}
