package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestStudioRepeat(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/demo" || r.Method != "GET" || r.Header.Get("Cookie") != "" {
			t.Error(r.URL.Path, r.Method)
		}
		http.Redirect(w, r, "/other", 302)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	ctx := context.Background()
	if code, err := studioRepeat(ctx, port, "GET", "/demo"); err != nil || code != 302 {
		t.Fatal(code, err)
	}
	for _, path := range []string{"//example.com", "/demo?token=a", "http://example.org", "/%2fother"} {
		if _, err := studioRepeat(ctx, port, "GET", path); err == nil {
			t.Fatal(path)
		}
	}
	if _, err := studioRepeat(ctx, port, "POST", "/demo"); err == nil || requests.Load() != 1 {
		t.Fatal(err, requests.Load())
	}
}
