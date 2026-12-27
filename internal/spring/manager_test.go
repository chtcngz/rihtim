package spring

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
)

// boot is a Spring Boot app as far as its loggers go.
type boot struct {
	mu         sync.Mutex
	configured map[string]string
	names      []string
	closed     bool   // shows its health alone
	pass       string // asked for
	readOnly   bool   // its security refuses changes
	calls      []string
	gives      map[string]string // answers by path and query
	hangs      bool              // its health does not answer
}

func newBoot(names ...string) *boot {
	return &boot{configured: map[string]string{"ROOT": "INFO"}, names: append([]string{"ROOT"}, names...)}
}

func (b *boot) level(name string) string {
	for n := name; ; {
		if l := b.configured[n]; l != "" {
			return l
		}
		i := strings.LastIndex(n, ".")
		if i < 0 {
			return b.configured["ROOT"]
		}
		n = n[:i]
	}
}

func (b *boot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	hangs := b.hangs && r.URL.Path == "/actuator/health"
	b.mu.Unlock()
	if hangs {
		<-r.Context().Done()
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, r.Method+" "+r.URL.Path)
	if _, pass, _ := r.BasicAuth(); b.pass != "" && pass != b.pass {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	one := func(n string) map[string]any {
		return map[string]any{"configuredLevel": b.configured[n], "effectiveLevel": b.level(n)}
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/actuator")
	name, isLogger := strings.CutPrefix(path, "/loggers/")
	if q := r.URL.RawQuery; q != "" {
		path += "?" + q
	}
	if answer := b.gives[path]; ok && answer != "" {
		fmt.Fprint(w, answer)
		return
	}
	switch {
	case ok && path == "/health":
		fmt.Fprint(w, `{"status":"UP"}`)
	case !ok || b.closed:
		w.WriteHeader(http.StatusNotFound)
	case isLogger && r.Method == http.MethodPost:
		if b.readOnly {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var in struct{ ConfiguredLevel string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		b.configured[name] = in.ConfiguredLevel
		w.WriteHeader(http.StatusNoContent)
	case isLogger:
		_ = json.NewEncoder(w).Encode(one(name))
	case path == "/loggers":
		all := map[string]any{}
		for _, n := range b.names {
			all[n] = one(n)
		}
		for n := range b.configured {
			all[n] = one(n)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"loggers": all})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// fakeWay leads each of its ports to a server.
type fakeWay struct {
	ports  map[int]*httptest.Server
	closed int
}

func (f *fakeWay) Listening(context.Context) ([]int, error) {
	var out []int
	for p := range f.ports {
		out = append(out, p)
	}
	slices.Sort(out)
	return out, nil
}

func (f *fakeWay) Dial(ctx context.Context, port int) (net.Conn, error) {
	if s := f.ports[port]; s != nil {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", s.Listener.Addr().String())
	}
	return nil, errRefused
}

func (f *fakeWay) Close() { f.closed++ }

func serve(t *testing.T, h http.Handler) *httptest.Server {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func configured(v View, name string) string {
	for _, l := range v.Loggers {
		if l.Name == name {
			return l.Configured
		}
	}
	return "?"
}

func TestLevels(t *testing.T) {
	app := newBoot("com.example", "com.example.Shop", "org.hibernate.SQL")
	app.configured["com.example"] = "WARN"
	way := &fakeWay{ports: map[int]*httptest.Server{8080: serve(t, http.NotFoundHandler()), 18900: serve(t, app)}}
	var m Manager
	target := Target{Key: "shop", ID: "1"}
	look := func() View {
		t.Helper()
		v, err := m.Look(t.Context(), target, func() Way { return way })
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if _, err := m.SetLevel(t.Context(), "shop", "com.example", "DEBUG"); err == nil {
		t.Fatal("changed before it was read")
	}
	v := look()
	if v.State != Ready || v.Port != 18900 || v.Loggers[0].Name != "ROOT" || v.Changes == nil {
		t.Fatalf("%+v", v)
	}
	set := func(name, level string) View {
		t.Helper()
		v, err := m.SetLevel(t.Context(), "shop", name, level)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	set("com.example", "DEBUG")
	set("com.example.Shop", "TRACE")
	v = set("com.example", "TRACE") // twice: what it had first is what comes back
	if want := []Change{{Name: "com.example.Shop", Level: "TRACE", From: "DEBUG"}, {Name: "com.example", Level: "TRACE", Was: "WARN", From: "WARN"}}; !slices.Equal(v.Changes, want) {
		t.Fatalf("%+v", v.Changes)
	}
	set("com.example.Shop", "")
	if v = set("com.example", ""); len(v.Changes) != 0 || configured(v, "com.example") != "WARN" || configured(v, "com.example.Shop") != "" {
		t.Fatalf("%+v", v)
	}
	if _, err := m.SetLevel(t.Context(), "shop", "com.example", "LOUD"); err == nil {
		t.Fatal("no such level")
	}

	// The app started again by itself: its own levels are back, and nothing is left to undo.
	set("com.example", "DEBUG")
	app.mu.Lock()
	app.configured["com.example"] = "WARN"
	app.mu.Unlock()
	if v = look(); len(v.Changes) != 0 {
		t.Fatalf("%+v", v.Changes)
	}
	// Another container.
	set("com.example", "DEBUG")
	target.ID = "2"
	if v = look(); len(v.Changes) != 0 || way.closed != 1 {
		t.Fatalf("%+v, closed %d times", v.Changes, way.closed)
	}
	m.Close()
	if way.closed != 2 {
		t.Fatal("the way stays open")
	}
	if v = look(); v.State != Ready {
		t.Fatal("not usable after Close:", v.State)
	}

	app.readOnly = true
	if _, err := m.SetLevel(t.Context(), "shop", "com.example", "DEBUG"); err == nil || !strings.Contains(err.Error(), "Spring Security") {
		t.Fatal(err)
	}
}

func TestLevelOfPackage(t *testing.T) {
	app := newBoot("com.example", "com.example.order", "com.example.order.Shop", "com.examples")
	start := map[string]string{"ROOT": "INFO", "com.example.order": "INFO", "com.example.pay": "ERROR", "com.example.log": "DEBUG", "com.examples": "WARN"}
	app.configured = maps.Clone(start)
	var m Manager
	if _, err := m.Look(t.Context(), Target{Key: "k"}, func() Way { return &fakeWay{ports: map[int]*httptest.Server{8080: serve(t, app)}} }); err != nil {
		t.Fatal(err)
	}
	set := func(name, level string, want map[string]string) View {
		t.Helper()
		v, err := m.SetLevel(t.Context(), "k", name, level)
		if err != nil {
			t.Fatal(err)
		}
		for n, l := range want {
			i := slices.IndexFunc(v.Loggers, func(x Logger) bool { return x.Name == n })
			if v.Loggers[i].Level != l {
				t.Errorf("%s %s: %s is %s, want %s", name, level, n, v.Loggers[i].Level, l)
			}
		}
		return v
	}
	debug := map[string]string{"com.example": "DEBUG", "com.example.order": "DEBUG", "com.example.order.Shop": "DEBUG", "com.example.pay": "DEBUG", "com.example.log": "DEBUG", "com.examples": "WARN"}
	v := set("com.example", "DEBUG", debug)
	if len(v.Changes) != 3 || v.Changes[1].Under != "com.example" || v.Changes[1].Was != "INFO" {
		t.Errorf("%+v", v.Changes)
	}
	set("com.example", "TRACE", map[string]string{"com.example.pay": "TRACE", "com.example.log": "TRACE"})
	set("com.example", "", map[string]string{"com.example": "INFO", "com.example.order": "INFO", "com.example.pay": "ERROR", "com.example.log": "DEBUG"})

	// Given one by one before: that is what comes back, and one changed after stays.
	set("com.example.pay", "WARN", nil)
	set("com.example.order.Shop", "TRACE", nil)
	set("com.example.order", "DEBUG", map[string]string{"com.example.order.Shop": "DEBUG"})
	set("com.example", "ERROR", map[string]string{"com.example.pay": "ERROR", "com.example.order": "ERROR", "com.example.order.Shop": "ERROR"})
	set("com.example.log", "WARN", map[string]string{"com.example": "ERROR"})
	set("com.example", "", map[string]string{"com.example": "INFO", "com.example.pay": "WARN", "com.example.order": "DEBUG", "com.example.order.Shop": "DEBUG", "com.example.log": "WARN"})
	set("com.example.order", "", map[string]string{"com.example.order": "INFO", "com.example.order.Shop": "TRACE"})
	set("com.example.order.Shop", "", nil)
	set("com.example.pay", "", nil)
	v = set("com.example.log", "", nil)
	maps.DeleteFunc(app.configured, func(_, l string) bool { return l == "" })
	if len(v.Changes) != 0 || !maps.Equal(app.configured, start) {
		t.Errorf("%+v %v", v.Changes, app.configured)
	}

	// The whole app leaves each its own.
	set("ROOT", "DEBUG", map[string]string{"com.example": "DEBUG", "com.example.pay": "ERROR"})
}

func TestTopicSwitch(t *testing.T) {
	const sql, jdbc = "org.hibernate.SQL", "org.springframework.jdbc.core"
	app := newBoot(sql, jdbc)
	way := &fakeWay{ports: map[int]*httptest.Server{8080: serve(t, app)}}
	var m Manager
	if _, err := m.Look(t.Context(), Target{Key: "k"}, func() Way { return way }); err != nil {
		t.Fatal(err)
	}
	flip := func(on bool) View {
		t.Helper()
		v, err := m.SetTopic(t.Context(), "k", "sql", on)
		if err != nil {
			t.Fatal(err)
		}
		if v.Topics[0].ID != "sql" || v.Topics[0].On != on {
			t.Fatalf("%+v", v.Topics)
		}
		return v
	}
	if v := flip(true); configured(v, sql) != "DEBUG" || configured(v, jdbc) != "DEBUG" || len(v.Changes) != 2 {
		t.Fatalf("%+v", v.Changes)
	}
	if v := flip(false); configured(v, sql) != "" || configured(v, jdbc) != "" || len(v.Changes) != 0 {
		t.Fatalf("%+v", v.Changes)
	}
	// On by the app's own settings: silenced, then as it was.
	app.configured[sql] = "DEBUG"
	if v := flip(false); configured(v, sql) != "INFO" || len(v.Changes) != 1 {
		t.Fatalf("%+v", v.Changes)
	}
	if v := flip(true); configured(v, sql) != "DEBUG" || len(v.Changes) != 0 {
		t.Fatalf("%+v", v.Changes)
	}
	if _, err := m.SetTopic(t.Context(), "k", "gone", true); err == nil {
		t.Fatal("no such topic")
	}
}

func TestStates(t *testing.T) {
	closed, locked := newBoot(), newBoot()
	closed.closed, locked.pass = true, "secret"
	cases := map[string]struct {
		ports map[int]*httptest.Server
		want  string
	}{
		"closed":   {map[int]*httptest.Server{8080: serve(t, closed)}, Closed},
		"login":    {map[int]*httptest.Server{8080: serve(t, locked)}, Login},
		"missing":  {map[int]*httptest.Server{8080: serve(t, http.NotFoundHandler())}, Missing},
		"starting": {nil, Starting},
	}
	for name, c := range cases {
		var m Manager
		v, err := m.Look(t.Context(), Target{Key: "k"}, func() Way { return &fakeWay{ports: c.ports} })
		if err != nil || v.State != c.want {
			t.Errorf("%s: %q %v", name, v.State, err)
		}
	}
	// The service answers, its Actuator's own port is not up yet.
	early := func(started time.Time) string {
		var m Manager
		v, err := m.Look(t.Context(), Target{Key: "k", Env: map[string]string{PortKey: "18900"}, Started: started}, func() Way { return &fakeWay{ports: cases["missing"].ports} })
		if err != nil {
			t.Fatal(err)
		}
		return v.State
	}
	if a, b := early(time.Now()), early(time.Now().Add(-time.Hour)); a != Starting || b != Missing {
		t.Fatal(a, b)
	}
	var m Manager
	m.SetLogin("k", "admin", "secret")
	v, err := m.Look(t.Context(), Target{Key: "k"}, func() Way { return &fakeWay{ports: cases["login"].ports} })
	if err != nil || v.State != Ready {
		t.Fatal(v.State, err)
	}
	m.Close()
	if v, _ = m.Look(t.Context(), Target{Key: "k"}, func() Way { return &fakeWay{ports: cases["login"].ports} }); v.State != Login {
		t.Fatal("the login outlived Close:", v.State)
	}
}

func TestCandidates(t *testing.T) {
	env := map[string]string{"MANAGEMENT_SERVER_PORT": "9001", "SERVER_PORT": "8081", "SERVER_SERVLET_CONTEXT_PATH": "/shop/",
		"JAVA_TOOL_OPTIONS": "-agentlib:jdwp=transport=dt_socket,server=y,suspend=n,address=*:5123"}
	got := candidates(Target{Env: env, Ports: []int{8081, 8443}}, []int{5005, 5123, 7000, 8081, 9001})
	want := []endpoint{{9001, "/actuator"}, {8081, "/shop/actuator"}, {8081, "/actuator"}, {7000, "/shop/actuator"}, {7000, "/actuator"}}
	if !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	// On the computer's own network the other ports are other programs'.
	got = candidates(Target{Known: true, Ports: []int{8080}, Env: map[string]string{"MANAGEMENT_ENDPOINTS_WEB_BASE_PATH": "/"}}, []int{22, 8080})
	if !slices.Equal(got, []endpoint{{8080, ""}}) {
		t.Error(got)
	}
}

func TestTopics(t *testing.T) {
	at := func(level string, names ...string) []Logger {
		out := []Logger{{Name: "ROOT", Configured: "INFO", Level: "INFO"}}
		for _, n := range names {
			out = append(out, Logger{Name: n, Level: level})
		}
		return out
	}
	cases := map[string]struct {
		loggers []Logger
		want    string
	}{
		"p6spy goes first":      {at("INFO", "p6spy", "org.hibernate.SQL"), "sql:p6spy:true"},
		"datasource-proxy":      {at("INFO", dsProxy), "sql:datasource-proxy:false"},
		"Hibernate":             {at("DEBUG", "org.hibernate.SQL", "org.springframework.web"), "sql:Hibernate:true values:Hibernate:false web::true"},
		"JdbcTemplate, Kafka":   {at("INFO", "org.springframework.jdbc.core.JdbcTemplate", "org.springframework.kafka.core"), "sql:JdbcTemplate:false values:JdbcTemplate:false kafka::false"},
		"none, nor look-alikes": {at("INFO", "org.hibernateful"), ""},
	}
	for name, c := range cases {
		var got []string
		for _, x := range Topics(c.loggers) {
			got = append(got, fmt.Sprintf("%s:%s:%v", x.ID, x.Tool, x.On))
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: %q, want %q", name, s, c.want)
		}
	}
}

func TestOpening(t *testing.T) {
	c := &config.Config{Services: []*config.Service{{Name: "db"}, {Name: "shop"}}}
	all := strings.Join(Endpoints, ",")
	get := func(c *config.Config, env map[string]string, check ...string) string {
		out := Opening(c, "shop", env, check)
		if p := out[PortKey]; p != nil {
			return *out[ExposeKey] + " " + *p
		}
		return *out[ExposeKey]
	}
	if got := get(c, nil); got != all+" 18901" {
		t.Error(got)
	}
	// The parts of its health are told on a port of its own alone.
	if p := Opening(c, "shop", nil, nil)[HealthKey]; p == nil || *p != "always" {
		t.Error(p)
	}
	if out := Opening(c, "shop", map[string]string{HealthKey: "never"}, nil); out[HealthKey] != nil {
		t.Error("its own choice stays")
	}
	if out := Opening(c, "shop", map[string]string{PortKey: "9001"}, nil); out[HealthKey] != nil {
		t.Error("a port others may reach")
	}
	if got := get(c, map[string]string{ExposeKey: "health, prometheus", PortKey: "9001"}); got != all+",prometheus" {
		t.Error("its own port and endpoints stay:", got)
	}
	if got := get(c, map[string]string{ExposeKey: "*"}); got != "* 18901" {
		t.Error(got)
	}
	// Whatever asks for its health finds it where it was.
	if got := get(c, nil, "CMD", "curl", "http://localhost:8080/actuator/health"); got != all {
		t.Error("healthcheck:", got)
	}
	c.Services[0].Compose = map[string]any{"command": "scrape shop:8080/actuator/prometheus"}
	if got := get(c, nil); got != all {
		t.Error("another service:", got)
	}
}
