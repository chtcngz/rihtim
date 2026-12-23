package docker

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// regServer is a registry that answers as h does, reached over http on this computer, with no login.
func regServer(t *testing.T, h http.HandlerFunc) (*registry, *httptest.Server) {
	t.Helper()
	old := engineTrusts
	engineTrusts = func(context.Context, string) bool { return false }
	t.Cleanup(func() { engineTrusts = old })
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return newRegistry(context.Background(), strings.TrimPrefix(srv.URL, "http://"), true), srv
}

func says(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %v, want %q", what, err, want)
	}
}

func TestSearchHubFailures(t *testing.T) {
	ctx := context.Background()
	scripted(t, answers{"GET /images/search": {500, `{"message":"hub is away"}`}})
	_, err := SearchImages(ctx, "docker.io", " ")
	says(t, "nothing typed", err, "type a part")
	_, err = SearchImages(ctx, "docker.io", "redis")
	says(t, "hub away", err, "hub is away")
	_, err = SearchImages(ctx, "a b", "redis")
	says(t, "no address", err, "not a registry's address")
}

func TestEngineTrusts(t *testing.T) {
	scripted(t, answers{"GET /info": {200, `{"RegistryConfig":{"IndexConfigs":{"lan:5000":{"Secure":false},"docker.io":{"Secure":true}}}}`}})
	for host, want := range map[string]bool{"lan:5000": true, "docker.io": false, "other": false} {
		if got := engineTrusts(context.Background(), host); got != want {
			t.Errorf("%s: %v", host, got)
		}
	}
	scripted(t, answers{})
	if engineTrusts(context.Background(), "lan:5000") {
		t.Error("trusted by an engine that does not say")
	}
}

// Docker keeps a registry's authorities in certs.d/<host:port>; a folder's name has no colon on
// Windows, and docker leaves it out there.
func TestRegistryCAs(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	folder := "nexus.corp:8443"
	if runtime.GOOS == "windows" {
		folder = "nexus.corp8443"
	}
	os.MkdirAll(filepath.Join(dir, "certs.d", folder), 0o755)
	os.WriteFile(filepath.Join(dir, "certs.d", folder, "ca.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644)
	trusts := func(host string) bool {
		_, err := srv.Certificate().Verify(x509.VerifyOptions{Roots: registryCAs(host)})
		return err == nil
	}
	if !trusts("nexus.corp:8443") {
		t.Error("the registry's own authority is not used")
	}
	if trusts("other.corp:8443") {
		t.Error("used for another registry")
	}
	err := (&registry{host: "nexus.corp:8443"}).unreachable(&url.Error{Err: x509.UnknownAuthorityError{}})
	says(t, "unknown authority", err, "certs.d/"+folder+"/ca.crt")
}

func TestStatusErrorSays(t *testing.T) {
	for status, want := range map[int]string{401: "sign in", 403: "sign in", 429: "too many requests", 502: "answered 502 Bad Gateway"} {
		says(t, fmt.Sprint(status), &statusError{"r", status}, want)
	}
}

func TestRedirects(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed to plain http") }))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.RedirectHandler(plain.URL, http.StatusFound))
	defer secure.Close()
	r, _ := regServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Path, http.StatusFound) })
	says(t, "round and round", r.connect(context.Background()), "too many redirects")
	_, err := r.client.Get(secure.URL)
	says(t, "https to http", err, "from https to http")
}

func TestRegistryUnreachable(t *testing.T) {
	r, srv := regServer(t, http.NotFound)
	srv.Close()
	ctx := context.Background()
	if _, err := r.get(ctx, "/v2/", "", new(any)); err == nil {
		t.Error("a registry that is not there")
	}
	r.base = srv.URL // it goes away after the first answer
	_, err := r.get(ctx, "/v2/", "", new(any))
	says(t, "gone", err, "cannot be reached")
	if _, err := r.token(ctx, map[string]string{"realm": srv.URL}, ""); err == nil {
		t.Error("a token of a service that is not there")
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.search(stop, "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestTokenService(t *testing.T) {
	ctx := context.Background()
	answer, form, status := "", url.Values{}, 200
	r, srv := regServer(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		form = r.Form
		form.Set("method", r.Method)
		w.WriteHeader(status)
		io.WriteString(w, answer)
	})
	for _, realm := range []string{"", "token", "ftp://x/token"} {
		_, err := r.token(ctx, map[string]string{"realm": realm}, "")
		says(t, "realm "+realm, err, "not understood")
	}
	p := map[string]string{"realm": srv.URL + "/token", "service": "reg", "scope": "their:scope"}
	answer = `{"access_token":"a1"}`
	if tok, err := r.token(ctx, p, "mine"); err != nil || tok != "a1" || form.Get("scope") != "their:scope" || form.Get("service") != "reg" {
		t.Errorf("%q %v %v", tok, err, form)
	}
	// docker login may have kept a token in place of a password: it is posted.
	r.signedIn, r.login = true, RegistryLogin{IdentityToken: "id-t0k"}
	if _, err := r.token(ctx, p, ""); err != nil || form.Get("method") != "POST" || form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "id-t0k" {
		t.Errorf("%v %v", err, form)
	}
	answer = "<html>"
	_, err := r.token(ctx, p, "")
	says(t, "a page", err, "not understood")
	answer = `{}`
	if _, err = r.token(ctx, p, ""); statusOf(err) != 401 {
		t.Errorf("no token: %v", err)
	}
	if auth, err := r.authorize(ctx, []string{"Negotiate"}, ""); auth != "" || err != nil {
		t.Errorf("a way in we do not have: %q %v", auth, err)
	}
}

func TestNextPage(t *testing.T) {
	for link, want := range map[string]string{
		`</v2/_catalog?last=x&n=2>; rel="next"`:           "/v2/_catalog?last=x&n=2",
		`<http://elsewhere/v2/_catalog?last=x>; rel=next`: "/v2/_catalog?last=x",
		`</first>; rel="first", </v2/next>; rel="next"`:   "/v2/next",
		`</first>; rel="first"`:                           "",
		`/v2/x; rel="next"`:                               "",
		`<%zz>; rel="next"`:                               "",
		`<mailto:x>; rel="next"`:                          "",
	} {
		if got := nextPage(http.Header{"Link": {link}}); got != want {
			t.Errorf("%s: %q, want %q", link, got, want)
		}
	}
}

// What a registry listed before it failed is kept and said to be a part; one that goes round ends.
func TestListsThatBreakOff(t *testing.T) {
	ctx := context.Background()
	mode := "fail"
	r, _ := regServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" && mode == "fail" {
			w.WriteHeader(500)
			return
		}
		if mode != "last" {
			w.Header().Set("Link", "<"+r.URL.Path+"?page=2>; rel=\"next\"")
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "_catalog"):
			io.WriteString(w, `{"repositories":["team/app"]}`)
		case strings.HasSuffix(r.URL.Path, "tags/list"):
			io.WriteString(w, `{"tags":["1"]}`)
		default:
			io.WriteString(w, `[{"name":"team/app"},{"name":"NOT A NAME"}]`)
		}
	})
	if err := r.connect(ctx); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"fail", "round"} {
		mode = m
		a, b := &found{seen: map[string]bool{}}, &found{seen: map[string]bool{}}
		ok, err := r.catalog(ctx, "", a)
		if !ok || err != nil || len(a.list) != 1 || a.more != (m == "fail") {
			t.Errorf("%s: catalog %v %v %+v", m, ok, err, a)
		}
		if !r.harborList(ctx, "app", b) || len(b.list) != 1 || b.more != (m == "fail") {
			t.Errorf("%s: harbor %+v", m, b)
		}
		want := map[string]int{"fail": 1, "round": 2}[m]
		if tags, err := r.tags(ctx, "team/app"); err != nil || len(tags) != want {
			t.Errorf("%s: tags %v %v", m, tags, err)
		}
	}
	full := &found{seen: map[string]bool{}, more: true}
	if ok, _ := r.catalog(ctx, "", full); !ok || len(full.list) != 0 {
		t.Error("a list that is full is read on")
	}
	if !r.harborList(ctx, "", full) || len(full.list) != 0 {
		t.Error("a list that is full is read on (harbor)")
	}
}

func TestFoundIsBounded(t *testing.T) {
	f := &found{seen: map[string]bool{}}
	for i := 0; i < maxFound+3; i++ {
		f.add(FoundImage{Ref: fmt.Sprint(i)})
	}
	f.add(FoundImage{Ref: "0"})
	if len(f.list) != maxFound || !f.more {
		t.Errorf("%d kept, more %v", len(f.list), f.more)
	}
}

func TestNexusPages(t *testing.T) {
	var asked []string
	endless := false
	r, _ := regServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/tags/list") {
			io.WriteString(w, `{"tags":["1"]}`)
			return
		}
		if r.URL.Path == "/v2/" {
			return
		}
		asked = append(asked, r.URL.Query().Get("continuationToken"))
		if len(asked) == 1 || endless {
			io.WriteString(w, `{"items":[{"repository":"hosted","name":"team/app"},{"repository":"hosted","name":"BAD NAME"}],"continuationToken":"p2"}`)
			return
		}
		io.WriteString(w, `{"items":[{"repository":"hosted","name":"team/web"}],"continuationToken":null}`)
	})
	ctx := context.Background()
	r.connect(ctx)
	r.signedIn, r.login = true, RegistryLogin{Username: "dev", Password: "pw"}
	f := &found{seen: map[string]bool{}}
	if !r.nexusSearch(ctx, "", f) || len(f.list) != 2 || f.more || !reflect.DeepEqual(asked, []string{"", "p2"}) {
		t.Errorf("%+v asked %q", f, asked)
	}
	if r.tokens["basic"] == "" {
		t.Error("asked without the login")
	}
	endless = true
	if f = (&found{seen: map[string]bool{}}); !r.nexusSearch(ctx, "", f) || !f.more {
		t.Error("a search without an end")
	}
}

func TestTagFailures(t *testing.T) {
	ctx := context.Background()
	body, status := "", 200
	r, srv := regServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/tags/list") || strings.Contains(r.URL.Path, "/repositories/") {
			w.WriteHeader(status)
			io.WriteString(w, body)
		}
	})
	old := hubAPI
	hubAPI = srv.URL
	defer func() { hubAPI = old }()
	_, err := ImageTags(ctx, "docker.io/BAD NAME")
	says(t, "not a name", err, "")
	body = "<html>"
	_, err = ImageTags(ctx, "redis")
	says(t, "hub's page", err, "Docker Hub")
	_, err = ImageTags(ctx, r.host+"/team/app")
	says(t, "a page", err, "not a registry's answer")
	status = 429
	_, err = ImageTags(ctx, "redis")
	says(t, "hub is busy", err, "too many requests")
	hubAPI = "http://127.0.0.1:1"
	_, err = ImageTags(ctx, "redis")
	says(t, "no hub", err, "cannot be reached")
	hubAPI = "::"
	if _, err = ImageTags(ctx, "redis"); err == nil {
		t.Error("no address")
	}
}

func TestNewerTag(t *testing.T) {
	for _, c := range [][2]string{{"latest", "9"}, {"1.10", "1.9"}, {"v2", "1"}, {"1", "alpha"}, {"alpha", "beta"}, {"1.27", "1.27-alpine"}, {"1-a", "1-b"}, {"01.2", "1.1"}} {
		if !newerTag(c[0], c[1]) || newerTag(c[1], c[0]) {
			t.Errorf("%s is to come before %s", c[0], c[1])
		}
	}
}
