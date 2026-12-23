package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStudioCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.Host != "api.localhost" || r.Header.Get("X-Debug") != "1" || string(b) != "{}" || r.URL.Query().Get("q") != "2" {
			t.Error(r.Method, r.Host, r.URL)
		}
		w.WriteHeader(201)
		io.WriteString(w, strings.Repeat("x", 70000))
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	c := StudioCall{Method: "POST", Host: "api.localhost", Path: "/demo?q=2", Headers: map[string]string{"X-Debug": "1"}, Body: "{}"}
	out, err := studioCall(context.Background(), port, c)
	if err != nil || out.Status != 201 || !out.Truncated || len(out.Body) != 65536 {
		t.Fatal(err, out.Status, len(out.Body))
	}
	for _, path := range []string{"//example.com", "https://example.com", "/x#frag"} {
		c.Path = path
		if _, err := studioCall(context.Background(), port, c); err == nil {
			t.Fatal(path)
		}
	}
}
