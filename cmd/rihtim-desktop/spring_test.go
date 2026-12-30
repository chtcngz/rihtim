package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/spring"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// A Spring service that runs in the IDE: found by its build file, asked at its local port alone.
func TestSpringInIDE(t *testing.T) {
	open, level := false, "INFO"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		one := fmt.Sprintf(`{"configuredLevel":%q,"effectiveLevel":%q}`, level, level)
		switch {
		case r.URL.Path == "/actuator/health":
			fmt.Fprint(w, `{"status":"UP"}`)
		case !open:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost:
			level = "DEBUG"
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/actuator/loggers/ROOT":
			fmt.Fprint(w, one)
		default:
			fmt.Fprintf(w, `{"loggers":{"ROOT":%s}}`, one)
		}
	}))
	defer srv.Close()
	root := t.TempDir()
	text := fmt.Sprintf("project: rihtim-spring-test\nservices:\n  shop:\n    build: {context: shop, dockerfile: Dockerfile}\n    port: 8080\n    local_port: %d\n    switch: true\n  web:\n    image: demo\n", srv.Listener.Addr().(*net.TCPAddr).Port)
	for name, content := range map[string]string{"rihtim.yaml": text, "shop/pom.xml": "<groupId>org.springframework.boot</groupId>", "shop/Dockerfile": "FROM x"} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{ctx: t.Context(), contexts: docker.DefaultManager(), stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	defer a.spring.Close()

	if app, err := a.SpringApp(root, "shop"); err != nil || !app.Spring || app.Where != "ide" {
		t.Fatal(app, err)
	}
	if app, err := a.SpringApp(root, "web"); err != nil || app.Spring {
		t.Fatal(app, err)
	}
	if _, err := a.SpringApp(root, "gone"); err == nil {
		t.Fatal("a service there is not")
	}
	v, err := a.SpringLook(root, "shop")
	if err != nil || v.State != spring.Closed || len(v.Values) != 1 || !strings.Contains(v.Values[spring.ExposeKey], "loggers") {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := a.SpringOpen(root, "shop", true); err == nil {
		t.Fatal("no container to open")
	}
	open = true
	if v, err = a.SpringLook(root, "shop"); err != nil || v.State != spring.Ready {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := a.SpringLevel(root, "shop", "ROOT", "DEBUG"); err != nil || len(v.Changes) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := a.SpringTopic(root, "shop", "sql", true); err == nil {
		t.Fatalf("%+v", v)
	}
	if v, err := a.SpringThreads(root, "shop"); err != nil || v.List == nil {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := a.SpringSettings(root, "shop"); err != nil || v.Shown || v.CanSave || v.CanAllow || v.Saved == nil {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := a.SpringAllow(root, "shop", "values", true); err == nil {
		t.Fatal("on the port of the service itself")
	}
	if o, err := a.SpringOverview(root, "shop"); err != nil || o.Health != "UP" || o.Metrics {
		t.Fatalf("%+v %v", o, err)
	}
	other := t.TempDir()
	if _, err := a.SpringOverview(other, "shop"); err == nil {
		t.Fatal("another workspace")
	}
	if _, err := a.SpringLevel(other, "shop", "ROOT", "INFO"); err == nil {
		t.Fatal("another workspace")
	}
	if a.SpringLogin(other, "shop", "u", "p") == nil {
		t.Fatal("another workspace")
	}
	if err := a.SpringLogin(root, "shop", "u", "p"); err != nil {
		t.Fatal(err)
	}
	if !springOpened(map[string]string{spring.ExposeKey: v.Values[spring.ExposeKey] + ",prometheus"}) || springOpened(map[string]string{spring.ExposeKey: "health"}) {
		t.Fatal("what was opened from here")
	}
}

func TestSpringApart(t *testing.T) {
	for _, c := range []struct {
		port, server string
		ports        []int
		want         bool
	}{{"18901", "8080", []int{8080}, true}, {"", "", nil, false}, {"8080", "8080", nil, false}, {"9001", "8080", []int{8080, 9001}, false}, {"-1", "", nil, false}} {
		if got := springApart(map[string]string{spring.PortKey: c.port, "SERVER_PORT": c.server}, c.ports); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestSpringSaved(t *testing.T) {
	s := springService{SpringApp: SpringApp{Where: "container"}, service: &config.Service{Name: "shop"}}
	view := func(kept, inContainer string) SpringSettings {
		s.state.Env = map[string]map[string]string{"shop": {}}
		if kept != "" {
			s.state.Env["shop"][spring.JSONKey] = kept
		}
		s.container.Env = map[string]string{spring.JSONKey: inContainer, spring.PortKey: "18901"}
		v, err := s.settings(spring.Settings{})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := view(`{"shop.password":"s3cret","shop.a":"1"}`, `{"shop.a":"1"}`)
	if !v.CanSave || !v.CanAllow || len(v.Saved) != 2 || v.Saved[0] != (SpringSaved{Key: "shop.a", Value: "1"}) || v.Saved[1] != (SpringSaved{Key: "shop.password", Secret: true}) {
		t.Errorf("%+v", v)
	}
	if v = view("", `{"its":"own"}`); v.CanSave {
		t.Error("the service's own variable would be lost")
	}
	if v = view("{", "{"); v.CanSave {
		t.Error("what is there is not readable")
	}
	if v = view("", ""); !v.CanSave {
		t.Error("nothing saved yet")
	}
}

func TestConfigService(t *testing.T) {
	c := &config.Config{Services: []*config.Service{
		{Name: "orders", LocalPort: 9000},
		{Name: "config", LocalPort: 8888, Compose: map[string]any{"container_name": "ayar", "ports": []any{"18888:8888"}}},
	}}
	for _, x := range []struct {
		at   string
		ide  bool
		want string
	}{
		{"http://config:8888", false, "config"},
		{"http://ayar:8888/x", false, "config"},
		{"http://localhost:8888", false, ""}, // the container itself
		{"http://localhost:8888", true, "config"},
		{"http://localhost:18888", true, "config"},
		{"http://host.docker.internal:18888", false, "config"},
		{"http://localhost:9000", true, ""},
		{"https://config.example.com", false, ""},
		{"://", false, ""},
	} {
		if got := configService(c, "orders", x.ide, []string{x.at}); got != x.want {
			t.Errorf("%+v: %q", x, got)
		}
	}
	if configService(c, "orders", false, nil) != "" {
		t.Error("no address")
	}
}

func TestSpringSQLSettings(t *testing.T) {
	s := springService{SpringApp: SpringApp{Where: "container"}, service: &config.Service{Name: "shop"}}
	read := func(kept string, inContainer map[string]string) SpringSQL {
		s.state.Env = map[string]map[string]string{"shop": {}}
		if kept != "" {
			s.state.Env["shop"][spring.JSONKey] = kept
		}
		s.container.Env = inContainer
		return s.sql()
	}
	if v := read(`{"decorator.datasource.enabled":"true","a.p6spy.excluded":"com.x","shop.password":"s3cret"}`, nil); v.On != "true" || !v.CanSave || v.Saved["a.p6spy.excluded"] != "com.x" || len(v.Saved) != 2 {
		t.Errorf("%+v", v)
	}
	if v := read("", map[string]string{"DECORATOR_DATASOURCE_ENABLED": "false"}); v.On != "false" || !v.CanSave {
		t.Errorf("its own variable: %+v", v)
	}
	if v := read("", map[string]string{spring.JSONKey: "{}"}); v.On != "" || v.CanSave {
		t.Errorf("the service's own JSON would be lost: %+v", v)
	}
	v := read("", nil)
	v.take(spring.Program{P6Spy: "3.9.1", Settings: map[string]string{"decorator.datasource.enabled": "false", "a.p6spy.excluded[0]": "com.x", "a.password": "s3cret"}})
	if v.On != "false" || v.P6Spy != "3.9.1" || v.Project["a.p6spy.excluded[0]"] != "com.x" || len(v.Project) != 2 {
		t.Errorf("the project's own: %+v", v)
	}
}
