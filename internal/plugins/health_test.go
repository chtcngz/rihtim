package plugins

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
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

// AKHQ waits in vain for a broker that sends it on to localhost: the card says so.
func TestExplain(t *testing.T) {
	late := Health{Name: "ws-shop", Error: "Kafka did not answer in time", timedOut: true}
	for _, c := range []struct {
		conn Conn
		h    Health
		want string
	}{
		{Conn{homebound: "kafka"}, late, "kafka tells its clients to come to localhost"},
		{Conn{Connection: Connection{Bootstrap: "host.docker.internal:9092"}}, late, "it likely tells its clients to come to localhost"},
		{Conn{Connection: Connection{Bootstrap: "kafka:9092"}}, late, "Kafka did not answer in time"},
		{Conn{homebound: "kafka"}, Health{Error: "Topic authorization failed."}, "Topic authorization failed."},
		{Conn{homebound: "kafka"}, Health{OK: true}, ""},
	} {
		h := c.h
		h.explain(c.conn)
		if !strings.Contains(h.Error, c.want) || c.want == "" && h.Error != "" {
			t.Errorf("%+v: %q", c.conn, h.Error)
		}
	}
}

func TestHomebound(t *testing.T) {
	for image, cases := range map[string]map[string]bool{
		"apache/kafka:3.9.0": {
			"": true, "PLAINTEXT://localhost:9092": true, "PLAINTEXT://kafka:9092": false,
			"INTERNAL://kafka:29092,EXTERNAL://localhost:9092": false,
		},
		"bitnami/kafka:3.7": {"": false, "PLAINTEXT://127.0.0.1:9092": true},
	} {
		for adv, want := range cases {
			s := &config.Service{Name: "kafka", Image: image}
			if adv != "" {
				s.Env = append(s.Env, config.Pair{Key: "KAFKA_ADVERTISED_LISTENERS", Value: adv})
			}
			if got := homebound(s); got != want {
				t.Errorf("%s %q: %v", image, adv, got)
			}
		}
	}
}
