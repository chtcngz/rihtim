package explorer

import (
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestHTTPAt(t *testing.T) {
	on := func(name, ip string, aliases ...string) Target {
		return Target{ID: "c", Name: "shop-orders-1", NetworkMode: name, Networks: map[string]docker.NetworkEndpoint{name: {IP: ip, Aliases: aliases}}}
	}
	cases := []struct {
		name, service string
		target        Target
		here          bool
		network, base string
	}{
		{"by its name", "orders", on("shop_default", "172.20.0.5", "orders", "shop-orders-1"), false, "shop_default", "http://orders:8080"},
		{"a name Tomcat refuses", "order_service", on("shop_default", "172.20.0.5", "order_service"), false, "shop_default", "http://172.20.0.5:8080"},
		{"not known there by that name", "orders", on("shop_default", "172.20.0.5"), false, "shop_default", "http://172.20.0.5:8080"},
		{"the default bridge has no names", "orders", on("bridge", "172.17.0.3", "orders"), false, "bridge", "http://172.17.0.3:8080"},
		{"on this computer's network", "orders", Target{ID: "c", NetworkMode: "host"}, false, "bridge", "http://host.docker.internal:8080"},
		{"in the IDE, its container stopped", "orders", on("shop_default", "", "orders"), true, "shop_default", "http://host.docker.internal:8080"},
		{"in the IDE, without a container", "orders", Target{}, true, "bridge", "http://host.docker.internal:8080"},
	}
	for _, c := range cases {
		network, base, err := HTTPAt(c.target, c.service, 8080, c.here)
		if err != nil || network != c.network || base != c.base {
			t.Errorf("%s: %s %s %v", c.name, network, base, err)
		}
	}
	if _, _, err := HTTPAt(Target{ID: "c", NetworkMode: "none"}, "orders", 8080, false); err == nil {
		t.Error("a container without a network")
	}
}

// The API client opens on the service's network, as a panel of its container, with no service's login.
func TestOpenHTTP(t *testing.T) {
	m, eng := newTestManager(t)
	done := make(chan SessionInfo, 8)
	m.OnStatus = func(s SessionInfo) {
		if s.Phase == PhaseReady || s.Phase == PhaseError {
			done <- s
		}
	}
	open := func(target Target, network string) SessionInfo {
		t.Helper()
		if _, err := m.OpenHTTP(target, "orders", network); err != nil {
			t.Fatal(err)
		}
		return <-done
	}
	s := open(Target{ID: "c1", Name: "shop-orders-1"}, "shop_default")
	if e := envOf2(eng.specs[0]); s.Phase != PhaseReady || s.Type != "http" || s.Target != "orders" || s.TargetID != "c1" || e["DEFAULT_ENGINE"] != "http" || eng.specs[0].Network != "shop_default" {
		t.Fatalf("%+v %v", s, e)
	}
	if s = open(Target{}, "bridge"); !strings.HasPrefix(s.TargetID, externalTarget) {
		t.Fatalf("%+v", s)
	}
}

func TestOldDataccTakesNoRequests(t *testing.T) {
	_, eng := versionsManager(t, "", "0.26.0")
	if err := knowsKind(t.Context(), eng, dataccImage, "http"); err == nil || !strings.Contains(err.Error(), dataccTakesRequests) {
		t.Error(err)
	}
	if err := knowsKind(t.Context(), eng, dataccImage, "kafka"); err != nil {
		t.Error(err)
	}
	eng.named[dataccImage] = dataccOf(dataccTakesRequests)
	if err := knowsKind(t.Context(), eng, dataccImage, "http"); err != nil {
		t.Error(err)
	}
}
