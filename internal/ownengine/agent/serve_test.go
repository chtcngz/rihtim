//go:build !windows

package agent

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

func attached(t *testing.T, s *Server) channel.Session {
	t.Helper()
	x, y := net.Pipe()
	before := s.session()
	go s.Attach(y)
	for end := time.Now().Add(5 * time.Second); s.session() == before && time.Now().Before(end); { // else what comes next still meets the one before
		time.Sleep(time.Millisecond)
	}
	c, err := channel.Client(x)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestAttach(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "docker") }))
	s := &Server{Engine: keeper(t, `touch up; exec sleep 100`), Socket: sock}
	sess := attached(t, s)
	ask := func(sess channel.Session, k channel.Kind, method, path string) string {
		t.Helper()
		c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(context.Context, string, string) (net.Conn, error) { return sess.Dial(k, 0) }}}
		q, _ := http.NewRequest(method, "http://x"+path, nil)
		r, err := c.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return string(b)
	}
	if got := ask(sess, channel.Docker, "GET", "/"); got != "docker" {
		t.Error(got)
	}
	ask(sess, channel.Agent, "POST", "/start")
	until(t, s.Engine, Running)
	var st Status
	if err := json.Unmarshal([]byte(ask(sess, channel.Agent, "GET", "/status")), &st); err != nil || st.State != Running {
		t.Error(st, err)
	}

	// A newer helper: the engine goes on, and Windows' ports are asked of the new one.
	next := attached(t, s)
	got := make(chan int, 1)
	go next.Serve(func(k channel.Kind, port int, c net.Conn) {
		got <- port
		channel.Opened(c)
		io.WriteString(c, "ide")
		c.Close()
	})
	ask(next, channel.Agent, "GET", "/status")
	select {
	case <-sess.CloseChan():
	case <-time.After(5 * time.Second):
		t.Error("the helper before is still there")
	}
	near, err := s.Host(t.Context(), 8080)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(near); string(b) != "ide" || <-got != 8080 {
		t.Errorf("%q", b)
	}
	if s.Engine.Status().State != Running {
		t.Error("the engine did not go on")
	}
	ask(next, channel.Agent, "POST", "/stop")
	if st := s.Engine.Status().State; st != Stopped {
		t.Error(st)
	}
}

func TestHostWithoutAHelper(t *testing.T) {
	if c, err := (&Server{}).Host(t.Context(), 80); err == nil {
		c.Close()
		t.Error("a port of Windows is open, and nobody is there to open it")
	}
}
