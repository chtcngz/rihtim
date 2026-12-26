package docker

import (
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestEngineIsLocal(t *testing.T) {
	oldMgr, oldIfaces := DefaultManager(), ownInterfaces
	t.Cleanup(func() { SetDefaultManager(oldMgr); ownInterfaces = oldIfaces })
	at := func(name, cidr string) iface {
		ip, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		return iface{name, []net.Addr{&net.IPNet{IP: ip, Mask: n.Mask}}}
	}
	ownInterfaces = func() []iface {
		return []iface{at("Ethernet", "192.168.1.10/24"), at("vEthernet (WSL (Hyper-V firewall))", "172.29.0.1/20")}
	}
	cases := map[string]bool{
		"npipe:////./pipe/docker_engine":  true,
		"unix:///var/run/docker.sock":     true,
		"tcp://localhost:2375":            true,
		"tcp://127.0.0.1:2375":            true,
		"tcp://[::1]:2375":                true,
		"tcp://0.0.0.0:2375":              true,
		"tcp+tls://localhost:2376":        true,
		"tcp://host.docker.internal:2375": true,
		"tcp://192.168.1.10:2375":         true,  // this computer's own address
		"tcp://192.168.1.50:2375":         false, // a neighbour of it
		"tcp://172.29.5.6:2375":           true,  // the engine in WSL
		"tcp://docker.example.com:2376":   false,
		"ssh://me@192.168.1.50":           false,
		"ssh://me@localhost:2222":         false,
	}
	for host, want := range cases {
		t.Run(host, func(t *testing.T) {
			// As the developer's DOCKER_HOST, with the built-in context.
			t.Setenv("DOCKER_HOST", host)
			m := NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
			SetDefaultManager(m)
			if got := EngineIsLocal(); got != want {
				t.Errorf("DOCKER_HOST: %v, want %v", got, want)
			}
			// As an engine added in Rıhtım: it is the one used, whatever DOCKER_HOST says.
			t.Setenv("DOCKER_HOST", "ssh://me@elsewhere")
			if !want {
				t.Setenv("DOCKER_HOST", "")
			}
			c, err := m.Upsert(DockerContext{Name: "added", Host: host})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.Switch(c.ID); err != nil {
				t.Fatal(err)
			}
			if got := EngineIsLocal(); got != want {
				t.Errorf("added: %v, want %v", got, want)
			}
		})
	}
}

// The folders and files of an engine reached at 127.0.0.1 or in WSL are this computer's.
func TestSnapshotTellsLocalEngine(t *testing.T) {
	for host, want := range map[string]bool{"tcp+tls://127.0.0.1:2376": true, "tcp://192.0.2.7:2375": false} {
		t.Setenv("DOCKER_HOST", host)
		sc := NewStatsCollector(NewContextManager(filepath.Join(t.TempDir(), "contexts.json")), time.Hour)
		sc.ResetForContext()
		if got := sc.Latest(); got.Local != want {
			t.Errorf("%s: local %v, want %v", host, got.Local, want)
		}
	}
	if address, local := engineAt(nil); address != "localhost" || !local {
		t.Errorf("no engine: %s, %v", address, local)
	}
}
