package stack

import (
	"net"
	"reflect"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
)

func TestComposePorts(t *testing.T) {
	got, err := composePorts(`
services:
  gateway:
    ports: ["80:80", "127.0.0.1:8090:8080/tcp"]
  postgres:
    ports:
      - "5432:5432"
      - 9000
  kafka:
    ports:
      - target: 9092
        published: "29092"
  range:
    ports: ["7000-7002:7000-7002"]
  random:
    ports: ["3000"]
`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{80: "gateway", 8090: "gateway", 5432: "postgres", 29092: "kafka", 7000: "range", 7001: "range", 7002: "range"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestProgramHolds(t *testing.T) {
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if why := programHolds(port); why == "" {
		t.Errorf("port %d is held by this test, programHolds says free", port)
	}
	l.Close()
	if why := programHolds(port); why != "" {
		t.Errorf("port %d is free, programHolds says %q", port, why)
	}
}

// A service whose port is held does not start, nor one that depends on it (through others too); a
// dependency that is not required holds nothing back.
func TestHeldServices(t *testing.T) {
	c := &config.Config{Services: []*config.Service{
		{Name: "traefik"},
		{Name: "db"},
		{Name: "api", Compose: map[string]any{"depends_on": map[string]any{"db": map[string]any{"condition": "service_healthy"}, "traefik": map[string]any{}}}},
		{Name: "web", Compose: map[string]any{"depends_on": []any{"api"}}},
		{Name: "worker", Compose: map[string]any{"depends_on": map[string]any{"traefik": map[string]any{"required": false}, "db": map[string]any{}}}},
	}}
	got := heldServices(c, []string{"traefik", "db", "api", "web", "worker"}, []PortClash{{Port: 80, Service: "traefik", Reason: "address already in use"}})
	want := map[string]string{
		"traefik": "port 80 is held by a program on this computer (address already in use)",
		"api":     "depends on traefik",
		"web":     "depends on api",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

// A paused container still holds its ports: the clash names it (it can be stopped from the app), not
// "a program on this computer"; and the workspace's own paused container is no clash at all.
func TestPortClashesPausedContainer(t *testing.T) {
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	ports := map[int]string{port: "traefik"}

	for _, state := range []string{"running", "restarting", "paused"} {
		containers := []docker.Container{{ID: "c1", Name: "shop-traefik-1", State: state, Project: "shop", Ports: []docker.Port{{Public: port, Private: 80}}}}
		if got := portClashes(containers, "shop", ports); len(got) != 0 {
			t.Errorf("%s, own container: got %v, want no clash", state, got)
		}
		want := []PortClash{{Port: port, Service: "traefik", Container: "shop-traefik-1", ContainerID: "c1", Project: "shop"}}
		if got := portClashes(containers, "other", ports); !reflect.DeepEqual(got, want) {
			t.Errorf("%s, another project's container: got %v, want %v", state, got, want)
		}
	}
}
