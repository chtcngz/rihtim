package explorer

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

// A NATS opens in datacc on its own network, published or not, with each login found, then with none.
func TestNATSOpensInDatacc(t *testing.T) {
	m, eng := newTestManager(t)
	eng.target = target("nats:2.11", nil, "--user", "own", "--pass", "o w\"n", "--port=4333")
	c, d := sibling("c1", "app", "app", map[string]string{"NATS_URL": "nats://client:pw@shop-db-1:4333"})
	c.State = "running"
	eng.listed, eng.others = []docker.Container{c}, map[string]docker.ContainerDetails{"c1": d}
	s := openReady(t, m)
	e := envOf2(eng.specs[0])
	if s.Type != "nats" || s.Tool != "datacc" || eng.specs[0].Network != "shop_default" || e["DEFAULT_ENGINE"] != "nats" || e["NATS_HOST"] != "shop-db-1" || e["NATS_PORT"] != "4333" {
		t.Fatalf("%+v %v", s, e)
	}
	var logins []map[string]string
	if err := json.Unmarshal([]byte(e["NATS_LOGINS"]), &logins); err != nil || len(logins) < 2 || logins[0]["password"] != "o w\"n" || len(logins[len(logins)-1]) != 0 {
		t.Fatalf("%v %s", err, e["NATS_LOGINS"])
	}
	if e["NATS_MANAGE"] != "" || e["NATS_TLS"] != "" {
		t.Fatalf("changes or TLS nobody asked for: %v", e)
	}
}

func TestNATSWithTLS(t *testing.T) {
	env := strings.Join(natsProvider{server: NATSServer{Port: 4222, TLS: true, First: true}}.env("nats"), "\n")
	if !strings.Contains(env, "NATS_TLS=true\nNATS_TLS_FIRST=true") || strings.Contains(env, "PINNED") {
		t.Fatal(env)
	}
}

// With no container there is only datacc's form, and no workspace whose services it is given.
func TestOpenPlain(t *testing.T) {
	m, eng := newTestManager(t)
	done := make(chan SessionInfo, 8)
	m.OnStatus = func(s SessionInfo) {
		if s.Phase == PhaseReady || s.Phase == PhaseError {
			done <- s
		}
	}
	if _, err := m.OpenPlain("nats"); err != nil {
		t.Fatal(err)
	}
	s := <-done
	e := envOf2(eng.specs[0])
	if s.Phase != PhaseReady || !strings.HasPrefix(s.TargetID, externalTarget) || e["DEFAULT_ENGINE"] != "nats" || e["NATS_HOST"] != "" || eng.specs[0].Network != "bridge" || len(eng.filters) != 0 {
		t.Fatalf("%+v %v", s, e)
	}
	if _, err := m.OpenPlain("postgres"); err == nil {
		t.Fatal("opened without a service")
	}
}

// A page's file goes to the developer's folder; only the session's own page may give one, and what was
// not saved is not said to be.
func TestSaveThroughTheProxy(t *testing.T) {
	m, _ := newTestManager(t)
	s := openReady(t, m)
	u, _ := url.Parse(s.URL)
	at := "http://" + u.Host + u.Path + "__rihtim/save?name=" + url.QueryEscape("a b.rnats")
	post := func(at string, hdr map[string]string) int {
		t.Helper()
		req, _ := http.NewRequest("POST", at, strings.NewReader("bytes"))
		req.Header.Set("Content-Type", "application/octet-stream")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := noRedirects().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := post(at, nil); got != http.StatusNotImplemented {
		t.Fatal("nobody saves", got)
	}
	var name, body string
	var fail error
	m.OnSave = func(n string, r io.Reader) error {
		b, _ := io.ReadAll(r)
		name, body = n, string(b)
		return fail
	}
	if got := post(at, map[string]string{"Origin": "http://" + u.Host}); got != http.StatusNoContent || name != "a b.rnats" || body != "bytes" {
		t.Fatal(got, name, body)
	}
	fail = ErrNotSaved
	if got := post(at, nil); got != http.StatusConflict {
		t.Fatal(got)
	}
	fail = errors.New("disk full")
	if got := post(at, nil); got != http.StatusInternalServerError {
		t.Fatal(got)
	}
	name = ""
	for what, got := range map[string]int{
		"another site":    post(at, map[string]string{"Origin": "http://evil.test"}),
		"a form":          post(at, map[string]string{"Content-Type": "text/plain"}),
		"another session": post(strings.Replace(at, s.ID, randomHex(12), 1), nil),
	} {
		if got != http.StatusForbidden || name != "" {
			t.Errorf("%s: %d %q", what, got, name)
		}
	}
}
