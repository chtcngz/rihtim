package plugins

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ws-shop/topic/name":
			w.Write([]byte(`["orders","payments","users"]`))
		case "/api/empty/topic/name":
			w.Write([]byte(`[]`))
		case "/api/down/topic/name":
			w.WriteHeader(500)
			w.Write([]byte(`{"message":"org.apache.kafka.common.errors.TimeoutException: Timed out waiting for a node assignment. Call: listTopics"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	got := Probe(context.Background(), srv.URL, []string{"ws-shop", "empty", "down", "gone"})
	if h := got[0]; !h.OK || h.Topics != 3 || h.Name != "ws-shop" {
		t.Errorf("ws-shop: %+v", h)
	}
	if h := got[1]; !h.OK || h.Topics != 0 {
		t.Errorf("empty: %+v", h)
	}
	if h := got[2]; h.OK || h.Starting || h.Error != "Timed out waiting for a node assignment. Call: listTopics" {
		t.Errorf("down: %+v", h)
	}
	if h := got[3]; h.OK || h.Error != "AKHQ answered 404" {
		t.Errorf("gone: %+v", h)
	}

	// Nothing listens: AKHQ is still starting.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	if h := Probe(context.Background(), "http://"+addr, []string{"x"})[0]; h.OK || !h.Starting {
		t.Errorf("closed port: %+v", h)
	}
}
