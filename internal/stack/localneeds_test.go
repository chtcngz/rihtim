package stack

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
)

// The environment made for the developer's machine has the files mounted into the container where
// they are here, and the port the service listens on.
func TestMachineValues(t *testing.T) {
	root := t.TempDir()
	bind := func(source, target string) map[string]any {
		return map[string]any{"type": "bind", "source": source, "target": target}
	}
	svc := &config.Service{Name: "api", Port: 8080, LocalPort: 18080, Compose: map[string]any{"volumes": []any{
		bind(filepath.Join(root, "conf"), "/config"), bind(filepath.Join(root, "key.pem"), "/config/key.pem"),
		map[string]any{"type": "volume", "source": "data", "target": "/data"},
	}}}
	c := &config.Config{Root: root, Home: root, Services: []*config.Service{svc}}
	docker := config.Pairs{
		{Key: "SERVER_PORT", Value: "8080"}, {Key: "MAX", Value: "8080"},
		{Key: "SPRING_CONFIG_IMPORT", Value: "optional:file:/config/app.yml"},
		{Key: "KEY", Value: "/config/key.pem"}, {Key: "BOTH", Value: "/config:/config/key.pem"},
		{Key: "OTHER", Value: "/configuration/x"}, {Key: "INNER", Value: "/etc/config/x"}, {Key: "URL", Value: "http://host/config/x"},
		{Key: "VOLUME", Value: "/data/x"},
	}
	at := filepath.ToSlash(root)
	want := map[string]string{
		"SERVER_PORT": "18080", "SPRING_CONFIG_IMPORT": "optional:file:" + at + "/conf/app.yml",
		"KEY": at + "/key.pem", "BOTH": at + "/conf:" + at + "/key.pem",
	}
	if got := machineValues(c, svc, docker); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	// SERVER_PORT has it already; without such a variable the developer is told.
	if n := localNeeds(c, svc, docker, nil, 18080); len(n) != 0 {
		t.Errorf("%+v", n)
	}
	if n := localNeeds(c, svc, nil, nil, 18080); !reflect.DeepEqual(n, []LocalNeed{{Kind: "port", Value: "18080"}}) {
		t.Errorf("%+v", n)
	}
	if n := localNeeds(c, svc, nil, config.Pairs{{Key: "PORT", Value: "18080"}}, 18080); len(n) != 0 {
		t.Errorf("settled: %+v", n)
	}
}

// A service the machine does not reach is the developer's to see to, until host_env gives its variable.
func TestLocalNeedsOfAServiceNotReached(t *testing.T) {
	svc := &config.Service{Name: "api"}
	c := &config.Config{Services: []*config.Service{svc, {Name: "db"}}}
	docker := config.Pairs{{Key: "DB_URL", Value: "postgres://db:5432/app"}}
	if n := localNeeds(c, svc, docker, nil, 0); len(n) != 1 || n[0].Kind != "closed" || n[0].Key != "DB_URL" || n[0].Service != "db" {
		t.Errorf("%+v", n)
	}
	if n := localNeeds(c, svc, docker, config.Pairs{{Key: "DB_URL", Value: "x"}}, 0); len(n) != 0 {
		t.Errorf("%+v", n)
	}
}

func TestUnreachedLong(t *testing.T) {
	now := time.Now()
	key := t.Name()
	for _, x := range []struct {
		unreached bool
		after     time.Duration
		want      bool
	}{{true, 0, false}, {true, 3 * time.Second, false}, {true, 7 * time.Second, true}, {false, 8 * time.Second, false}, {true, 9 * time.Second, false}} {
		if got := unreachedLong(key, x.unreached, now.Add(x.after)); got != x.want {
			t.Errorf("%+v: %v", x, got)
		}
	}
}
