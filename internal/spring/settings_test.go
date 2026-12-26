package spring

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

const environment = `{"propertySources":[
	{"name":"server.ports","properties":{"local.server.port":{"value":8081}}},
	{"name":"spring.application.json","properties":{"spring.jpa.show-sql":{"value":"true"}}},
	{"name":"systemProperties","properties":{"java.home":{"value":"/opt"}}},
	{"name":"systemEnvironment","properties":{"SHOP_MAX_ITEMS":{"value":"7"},"SPRING_PROFILES_ACTIVE":{"value":"dev"},"DB_URL":{"value":"x"},"PATH":{"value":"/bin"}}},
	{"name":"Config resource 'class path resource [config/application-dev.yml]' via location 'optional:classpath:/'","properties":{"shop.timeout":{"value":3000}}},
	{"name":"Config resource 'class path resource [application.yml]' via location 'optional:classpath:/'","properties":{
		"shop.timeout":{"value":1},"shop.max-items":{"value":5},"spring.jpa.showSql":{"value":false},"spring.datasource.password":{"value":"p4ss"},
		"spring.data.mongodb.uri":{"value":"mongodb://u:p4ss@h/x"},"shop.login":{"value":"a"},"shop.log.in":{"value":"b"}}}]}`

func find(t *testing.T, list []Setting, key string) Setting {
	t.Helper()
	i := slices.IndexFunc(list, func(s Setting) bool { return s.Key == key })
	if i < 0 {
		t.Fatalf("no %s in %+v", key, list)
	}
	return list[i]
}

func TestSettingsList(t *testing.T) {
	b := newBoot("org.springframework.cloud.context")
	b.gives = map[string]string{"/env": environment}
	m := look(t, b)
	v, err := m.Settings(t.Context(), "k")
	if err != nil || !v.Open || !v.Shown || !v.Cloud || v.Live {
		t.Fatalf("%+v %v", v, err)
	}
	for _, want := range []Setting{
		{Key: "shop.timeout", Value: "3000", From: "file", Name: "application-dev.yml", Own: true, Live: true},
		{Key: "shop.max-items", Value: "7", From: "env", Name: "SHOP_MAX_ITEMS", Own: true, Live: true},
		{Key: "shop.login", Value: "a", From: "file", Name: "application.yml", Own: true, Live: true},
		{Key: "shop.log.in", Value: "b", From: "file", Name: "application.yml", Own: true, Live: true},
		{Key: "spring.jpa.show-sql", Value: "true", From: "json", Own: true},
		{Key: "spring.datasource.password", Secret: true, From: "file", Name: "application.yml", Own: true},
		{Key: "spring.data.mongodb.uri", Secret: true, From: "file", Name: "application.yml", Own: true},
		{Key: "SPRING_PROFILES_ACTIVE", Value: "dev", From: "env", Name: "SPRING_PROFILES_ACTIVE", Own: true, Fixed: true},
		{Key: "SHOP_MAX_ITEMS", Value: "7", From: "env", Name: "SHOP_MAX_ITEMS", Fixed: true},
		{Key: "PATH", Value: "/bin", From: "env", Name: "PATH", Fixed: true},
		{Key: "java.home", Value: "/opt", From: "system", Fixed: true},
	} {
		if got := find(t, v.List, want.Key); got != want {
			t.Errorf("%+v\nwant %+v", got, want)
		}
	}
	if text, _ := json.Marshal(v); strings.Contains(string(text), "p4ss") {
		t.Error("a password is told without being asked for")
	}
	if got, err := m.Secret(t.Context(), "k", "spring.datasource.password"); err != nil || got != "p4ss" {
		t.Error(got, err)
	}

	b.mu.Lock()
	b.gives["/env"] = regexp.MustCompile(`"value":[^}]+`).ReplaceAllString(environment, `"value":"******"`)
	b.mu.Unlock()
	if v, err = m.Settings(t.Context(), "k"); err != nil || v.Shown || !find(t, v.List, "shop.timeout").Masked || find(t, v.List, "shop.timeout").Value != "" {
		t.Errorf("%+v %v", v, err)
	}
	b.mu.Lock()
	b.gives = nil
	b.mu.Unlock()
	if v, err = m.Settings(t.Context(), "k"); err != nil || v.Open || v.List == nil || v.Changes == nil {
		t.Errorf("%+v %v", v, err)
	}
}

// cloud takes changes of its environment, as Spring Cloud does.
type cloud struct {
	*boot
	mu     sync.Mutex
	given  map[string]string
	calls  []string
	refuse int
}

func (c *cloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch r.Method + r.URL.Path {
	case "POST/actuator/env":
		var in struct{ Name, Value string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if c.refuse > 0 {
			w.WriteHeader(c.refuse)
			return
		}
		c.given[in.Name] = in.Value
		c.calls = append(c.calls, in.Name+"="+in.Value)
	case "POST/actuator/refresh":
		c.calls = append(c.calls, "refresh")
	case "GET/actuator/env":
		props := map[string]any{}
		for k, v := range c.given {
			props[k] = map[string]string{"value": v}
		}
		manager, _ := json.Marshal(map[string]any{"name": "manager", "properties": props})
		_, _ = io.WriteString(w, strings.Replace(environment, `{"propertySources":[`,
			`{"propertySources":[`+string(manager)+`,{"name":"commandLineArgs","properties":{"management.endpoint.env.post.enabled":{"value":"true"}}},`, 1))
	default:
		c.boot.ServeHTTP(w, r)
	}
}

func TestSettingChange(t *testing.T) {
	c := &cloud{boot: newBoot("org.springframework.cloud.context"), given: map[string]string{}}
	m := &Manager{}
	defer m.Close()
	if v, err := m.Look(t.Context(), Target{Key: "k"}, func() Way { return &fakeWay{ports: map[int]*httptest.Server{8080: serve(t, c)}} }); err != nil || v.State != Ready {
		t.Fatal(v.State, err)
	}
	set := func(key, value string, undo bool) Settings {
		t.Helper()
		v, err := m.SetSetting(t.Context(), "k", key, value, undo)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	set("shop.timeout", "9", false)
	v := set("shop.timeout", "10", false)
	if !v.Live || len(v.Changes) != 1 || v.Changes[0] != (SettingChange{Key: "shop.timeout", Value: "10", Was: "3000", Undo: true}) || find(t, v.List, "shop.timeout").From != "live" {
		t.Fatalf("%+v", v)
	}
	// What it was is written again: taking the value out would not bring it back.
	if v = set("shop.timeout", "", true); len(v.Changes) != 0 || find(t, v.List, "shop.timeout").Value != "3000" {
		t.Fatalf("%+v", v)
	}
	if v = set("shop.new", "x", false); v.Changes[0].Undo {
		t.Error("it was not there before")
	}
	if _, err := m.SetSetting(t.Context(), "k", "shop.new", "", true); err == nil {
		t.Error("undone to something unknown")
	}
	if v = set("shop.token", "s3cret", false); v.Changes[1].Value != "" || !v.Changes[1].Secret {
		t.Errorf("%+v", v.Changes)
	}
	if got := strings.Join(c.calls[:4], " "); got != "shop.timeout=9 refresh shop.timeout=10 refresh" {
		t.Error(got)
	}
	n := len(c.calls)
	for _, k := range []string{"spring.cloud.bootstrap.location", "logging.config", "Management.x", "a b", ""} {
		if _, err := m.SetSetting(t.Context(), "k", k, "x", false); err == nil {
			t.Error("changed while it runs:", k)
		}
	}
	if len(c.calls) != n {
		t.Error("the service was asked:", c.calls[n:])
	}
	for _, code := range []int{403, 405, 500} {
		c.mu.Lock()
		c.refuse = code
		c.mu.Unlock()
		if _, err := m.SetSetting(t.Context(), "k", "shop.timeout", "1", false); err == nil {
			t.Error(code)
		}
	}
	// It started again: what was given is gone.
	c.mu.Lock()
	c.given = map[string]string{}
	c.mu.Unlock()
	if v, err := m.Settings(t.Context(), "k"); err != nil || len(v.Changes) != 0 {
		t.Errorf("%+v %v", v.Changes, err)
	}
}

func TestSave(t *testing.T) {
	p := func(s string) *string { return &s }
	text, err := Save("", map[string]*string{"logging.level.com.example.Shop": p("DEBUG"), "shop.html": p("<a&b>${X}")})
	if err != nil || *text != `{"logging.level.com.example.Shop":"DEBUG","shop.html":"<a&b>${X}"}` {
		t.Fatal(*text, err)
	}
	if text, err = Save(*text, map[string]*string{"shop.html": nil}); err != nil || *text != `{"logging.level.com.example.Shop":"DEBUG"}` {
		t.Fatal(*text, err)
	}
	if text, err = Save(*text, map[string]*string{"logging.level.com.example.Shop": nil}); err != nil || text != nil {
		t.Fatal(text, err)
	}
	// One written by hand keeps what it holds.
	if text, err = Save(`{"a":{"b":[1,{"c":true}]}}`, map[string]*string{"d": p("")}); err != nil || *text != `{"a.b[0]":"1","a.b[1].c":"true","d":""}` {
		t.Fatal(*text, err)
	}
	if _, err = Save("{", nil); err == nil {
		t.Error("not JSON")
	}
	if _, err = Save("", map[string]*string{"a b": p("")}); err == nil {
		t.Error("not a setting")
	}
}

func TestAllowing(t *testing.T) {
	on := Changing(true, map[string]string{ExposeKey: "health,env"})
	if *on[ExposeKey] != "health,env,refresh" || *on[PostKey] != "true" || *on[RegexKey] != liveKeys {
		t.Error(on)
	}
	if got := *Changing(true, map[string]string{ExposeKey: "*"})[ExposeKey]; got != "*" {
		t.Error(got)
	}
	off := Changing(false, map[string]string{ExposeKey: "health,env,refresh"})
	if *off[ExposeKey] != "health,env" || off[PostKey] != nil || off[RegexKey] != nil {
		t.Error(off)
	}
	for k := range map[string]bool{ShowKey: true, PostKey: true, RegexKey: true, ExposeKey: true, PortKey: true} {
		if v, ok := Closing()[k]; !ok || v != nil {
			t.Error("closing leaves", k)
		}
	}
	for key, want := range map[string]bool{"shop.password": true, "shop.api-key": true, "jwt.key": true, "shop.keyboard": false, "shop.timeout": false} {
		if Secretive(key, "x") != want {
			t.Error(key)
		}
	}
	if !Secretive("a", "jdbc:postgresql://h/x?user=a&password=b") || Secretive("a", "http://h:80/x@y") {
		t.Error("a password in a value")
	}
}
