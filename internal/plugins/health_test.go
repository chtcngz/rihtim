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

func TestProbeRedis(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/databases/rihtim-ws-shop/overview":
			w.Write([]byte(`{"version":"7.4.12","totalKeys":7,"usedMemory":1240208}`))
		case "/api/databases/rihtim-cluster/overview":
			w.Write([]byte(`{"version":"7.4.12","totalKeys":null}`))
		case "/api/databases/rihtim-badpw/overview":
			w.WriteHeader(424)
			w.Write([]byte(`{"message":"Failed to authenticate, please check the username or password.","error":"RedisConnectionUnauthorizedException","statusCode":424}`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"Invalid database instance id.","statusCode":404}`))
		}
	}))
	defer srv.Close()

	got := ProbeRedis(context.Background(), srv.URL, []string{"ws-shop", "cluster", "badpw", "new"})
	if h := got[0]; !h.OK || h.Keys != 7 || h.Name != "ws-shop" {
		t.Errorf("ws-shop: %+v", h)
	}
	if h := got[1]; !h.OK || h.Keys != 0 {
		t.Errorf("cluster: %+v", h)
	}
	if h := got[2]; h.OK || h.Starting || h.Error != "Failed to authenticate, please check the username or password." {
		t.Errorf("badpw: %+v", h)
	}
	// Not set up yet: RedisInsight reads databases.json as it starts.
	if h := got[3]; h.OK || !h.Starting || h.Error != "RedisInsight is not answering yet" {
		t.Errorf("new: %+v", h)
	}
}
