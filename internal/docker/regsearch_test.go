package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// fakeRegistry is a registry on this computer: its repositories, how it lets one in ("", basic,
// bearer) and what else it serves (path -> JSON).
type fakeRegistry struct {
	srv     *httptest.Server
	host    string
	repos   []string
	auth    string
	noList  bool // no catalog: 404
	anyone  bool // bearer: a token without a login does too
	page    int
	extra   map[string]string
	scopes  []string
	secrets []string // Authorization headers that carried a login
}

func newFakeRegistry(t *testing.T, f *fakeRegistry) *fakeRegistry {
	t.Helper()
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	f.host = strings.TrimPrefix(f.srv.URL, "http://")
	old := engineTrusts
	engineTrusts = func(context.Context, string) bool { return false }
	t.Cleanup(func() { engineTrusts = old })
	return f
}

func (f *fakeRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, pass, basic := r.BasicAuth()
	if basic {
		f.secrets = append(f.secrets, user+":"+pass)
	}
	right := user == "dev" && pass == "pw"
	if r.URL.Path == "/token" {
		if !right && !f.anyone {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.scopes = append(f.scopes, r.URL.Query().Get("scope"))
		fmt.Fprint(w, `{"token":"t0k"}`)
		return
	}
	if body, ok := f.extra[r.URL.Path]; ok {
		fmt.Fprint(w, body)
		return
	}
	switch f.auth {
	case "basic":
		if !right {
			w.Header().Set("WWW-Authenticate", `Basic realm="Sonatype Nexus Repository Manager"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	case "bearer":
		if r.Header.Get("Authorization") != "Bearer t0k" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+f.srv.URL+`/token",service="reg"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	switch {
	case r.URL.Path == "/v2/":
		fmt.Fprint(w, `{}`)
	case r.URL.Path == "/v2/_catalog" && !f.noList:
		from := 0
		last := r.URL.Query().Get("last")
		for i, n := range f.repos {
			if n == last {
				from = i + 1
			}
		}
		to := len(f.repos)
		if f.page > 0 && from+f.page < to {
			to = from + f.page
			w.Header().Set("Link", `</v2/_catalog?last=`+f.repos[to-1]+`&n=2>; rel="next"`)
		}
		json.NewEncoder(w).Encode(map[string]any{"repositories": f.repos[from:to]})
	case strings.HasPrefix(r.URL.Path, "/v2/") && strings.HasSuffix(r.URL.Path, "/tags/list"):
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v2/"), "/tags/list")
		for _, n := range f.repos {
			if n == name {
				fmt.Fprint(w, `{"tags":["1.9","latest","1.10","dev","1.10-alpine"]}`)
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

func names(f Found) string {
	var out []string
	for _, im := range f.Images {
		out = append(out, im.Name)
	}
	return strings.Join(out, ",")
}

func TestSearchCatalog(t *testing.T) {
	withConfig(t, `{}`, nil)
	reg := newFakeRegistry(t, &fakeRegistry{repos: []string{"team/api", "team/api-gateway", "tools/apicurio", "web", "z/api"}, page: 2})
	got, err := SearchImages(context.Background(), "http://"+reg.host+"/", "api")
	if err != nil {
		t.Fatal(err)
	}
	// Every page is read; the image named so comes first.
	if names(got) != "team/api,z/api,team/api-gateway,tools/apicurio" || got.NoList || got.SignedIn || got.More {
		t.Errorf("%+v", got)
	}
	if got.Images[0].Ref != reg.host+"/team/api" {
		t.Errorf("ref %q", got.Images[0].Ref)
	}
	if got, _ := SearchImages(context.Background(), reg.host, "team gate"); names(got) != "team/api-gateway" {
		t.Errorf("two words: %s", names(got))
	}
	if got, _ := SearchImages(context.Background(), reg.host, ""); len(got.Images) != 5 {
		t.Errorf("no term lists all: %s", names(got))
	}
	if got, _ := SearchImages(context.Background(), reg.host, reg.host+"/web"); names(got) != "web" {
		t.Errorf("a whole reference typed: %s", names(got))
	}
}

func TestSearchWithLogin(t *testing.T) {
	for _, auth := range []string{"basic", "bearer"} {
		t.Run(auth, func(t *testing.T) {
			reg := newFakeRegistry(t, &fakeRegistry{repos: []string{"team/api"}, auth: auth})
			withConfig(t, `{}`, nil)
			got, err := SearchImages(context.Background(), reg.host, "api")
			if err != nil || !got.NoList || len(got.Images) != 0 || got.SignedIn {
				t.Errorf("without a login: %+v %v", got, err)
			}
			withConfig(t, `{"auths":{"`+reg.host+`":{"auth":"ZGV2OnB3"}}}`, nil) // dev:pw
			got, err = SearchImages(context.Background(), reg.host, "api")
			if err != nil || names(got) != "team/api" || !got.SignedIn {
				t.Errorf("with the login: %+v %v", got, err)
			}
			if auth == "bearer" && (len(reg.scopes) == 0 || reg.scopes[0] != "registry:catalog:*") {
				t.Errorf("asked for %v", reg.scopes)
			}
		})
	}
}

// ghcr.io, GitLab: nothing is listed, an anonymous token reads a public image.
func TestSearchExactName(t *testing.T) {
	withConfig(t, `{}`, nil)
	reg := newFakeRegistry(t, &fakeRegistry{repos: []string{"team/api"}, noList: true, auth: "bearer", anyone: true})
	got, err := SearchImages(context.Background(), reg.host, "team/api:1.9")
	if err != nil || names(got) != "team/api" || !got.NoList {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := SearchImages(context.Background(), reg.host, "team"); err != nil || len(got.Images) != 0 || !got.NoList {
		t.Errorf("%+v %v", got, err)
	}
}

func TestSearchProducts(t *testing.T) {
	withConfig(t, `{}`, nil)
	ctx := context.Background()
	// Nexus with docker's old search on: what its proxies can fetch is found beside what they have.
	nexus := newFakeRegistry(t, &fakeRegistry{repos: []string{"redis"}, extra: map[string]string{
		"/v1/search": `{"results":[{"name":"bitnami/redis","description":"Redis","star_count":7},{"name":"redis"}]}`}})
	if got, err := SearchImages(ctx, nexus.host, "redis"); err != nil || names(got) != "bitnami/redis,redis" || got.Images[0].Stars != 7 {
		t.Errorf("nexus: %+v %v", got, err)
	}
	harbor := newFakeRegistry(t, &fakeRegistry{noList: true, extra: map[string]string{
		"/api/v2.0/search": `{"project":[],"repository":[{"repository_name":"library/redis"},{"repository_name":"library/nginx"}]}`}})
	if got, err := SearchImages(ctx, harbor.host, "redis"); err != nil || names(got) != "library/redis" || got.NoList {
		t.Errorf("harbor: %+v %v", got, err)
	}
	// Nexus's own address: only what docker can pull from it is given.
	ui := newFakeRegistry(t, &fakeRegistry{noList: true, repos: []string{"docker-hosted/team/redis"}, extra: map[string]string{
		"/service/rest/v1/search": `{"items":[{"repository":"docker-hosted","name":"team/redis"},{"repository":"elsewhere","name":"redis"}],"continuationToken":null}`}})
	if got, err := SearchImages(ctx, ui.host, "redis"); err != nil || names(got) != "docker-hosted/team/redis" || strings.Join(got.Elsewhere, ",") != "elsewhere" {
		t.Errorf("nexus's address: %+v %v", got, err)
	}
}

func TestSearchFailures(t *testing.T) {
	withConfig(t, `{}`, nil)
	ctx := context.Background()
	gone := httptest.NewServer(http.NotFoundHandler())
	host := strings.TrimPrefix(gone.URL, "http://")
	gone.Close()
	if _, err := SearchImages(ctx, host, "x"); err == nil || !strings.Contains(err.Error(), "cannot be reached") {
		t.Errorf("a registry that is off: %v", err)
	}
	if _, err := SearchImages(ctx, "not a host", "x"); err == nil {
		t.Error("a bad address")
	}
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer busy.Close()
	if _, err := SearchImages(ctx, strings.TrimPrefix(busy.URL, "http://"), "x"); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("a failing registry is not an empty one: %v", err)
	}
}

// A login is not sent in the clear to a registry docker would not send it to either.
func TestNoLoginOverPlainHTTP(t *testing.T) {
	reg := newFakeRegistry(t, &fakeRegistry{repos: []string{"a"}, auth: "basic"})
	withConfig(t, `{"auths":{"`+reg.host+`":{"auth":"ZGV2OnB3"}}}`, nil)
	r := newRegistry(context.Background(), reg.host, false)
	r.insecure = false // as a registry elsewhere, not in insecure-registries
	if got, err := r.search(context.Background(), "a"); err != nil || len(got.Images) != 0 {
		t.Errorf("%+v %v", got, err)
	}
	if len(reg.secrets) != 0 {
		t.Fatalf("the login went over http: %v", reg.secrets)
	}
}

func TestSearchHub(t *testing.T) {
	got := scripted(t, answers{"GET /images/search": {200, `[{"name":"nginx","description":"web","star_count":9,"is_official":true}]`}})
	f, err := SearchImages(context.Background(), "docker.io", " nginx ")
	if err != nil || len(f.Images) != 1 || !f.Images[0].Official || f.Images[0].Ref != "nginx" {
		t.Fatalf("%+v %v", f, err)
	}
	if !strings.Contains((*got)[0].path, "term=nginx") {
		t.Error((*got)[0].path)
	}
}

func TestImageTags(t *testing.T) {
	withConfig(t, `{}`, nil)
	reg := newFakeRegistry(t, &fakeRegistry{repos: []string{"team/api"}})
	got, err := ImageTags(context.Background(), reg.host+"/team/api")
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, x := range got.Tags {
		order = append(order, x.Name)
	}
	if s := strings.Join(order, " "); s != "latest 1.10 1.10-alpine 1.9 dev" {
		t.Errorf("order %q", s)
	}
	if _, err := ImageTags(context.Background(), reg.host+"/none"); err == nil || !strings.Contains(err.Error(), "no image named none") {
		t.Errorf("%v", err)
	}

	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/repositories/library/nginx/tags" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"next":"more","results":[{"name":"1.27","full_size":70,"last_updated":"2026-01-02T00:00:00Z"}]}`)
	}))
	defer hub.Close()
	old := hubAPI
	hubAPI = hub.URL
	defer func() { hubAPI = old }()
	for _, ref := range []string{"nginx", "docker.io/nginx", "library/nginx"} {
		if got, err := ImageTags(context.Background(), ref); err != nil || !got.More || len(got.Tags) != 1 || got.Tags[0].Size != 70 {
			t.Errorf("%s: %+v %v", ref, got, err)
		}
	}
	if _, err := ImageTags(context.Background(), "../x"); err == nil {
		t.Error("a path passed for an image")
	}
}

// Harbor 2 as it is for a login that is no administrator's: no catalog, no empty search, its search
// blind to the projects a robot account is given, and a list of repositories that has them all.
func TestSearchHarborList(t *testing.T) {
	withConfig(t, `{}`, nil)
	all := []string{"gizli/payroll", "gizli/billing", "open/team/billing", "open/web"}
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/v2/":
			w.WriteHeader(http.StatusOK)
		case "/api/v2.0/search":
			if q.Get("q") == "" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			w.Write([]byte(`{"project":[],"repository":[{"repository_name":"open/team/billing"}]}`))
		case "/api/v2.0/repositories":
			var list []string
			for _, n := range all {
				if strings.Contains(n, strings.TrimPrefix(q.Get("q"), "name=~")) {
					list = append(list, n)
				}
			}
			// Two a page, whatever is asked for.
			page, _ := strconv.Atoi(q.Get("page"))
			page = max(page, 1)
			from := min((page-1)*2, len(list))
			to := min(from+2, len(list))
			if to < len(list) {
				q.Set("page", strconv.Itoa(page+1))
				w.Header().Set("Link", `</api/v2.0/repositories?`+q.Encode()+`>; rel="next"`)
			}
			out := []map[string]string{}
			for _, n := range list[from:to] {
				out = append(out, map[string]string{"name": n})
			}
			json.NewEncoder(w).Encode(out)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer h.Close()
	host := strings.TrimPrefix(h.URL, "http://")
	for term, want := range map[string]string{
		"":          "gizli/billing,gizli/payroll,open/team/billing,open/web",
		"billing":   "gizli/billing,open/team/billing",
		"team bill": "open/team/billing",
		"yok":       "",
	} {
		got, err := SearchImages(context.Background(), host, term)
		if err != nil || got.NoList {
			t.Errorf("%q: %+v %v", term, got, err)
		}
		list := []string{}
		for _, im := range got.Images {
			list = append(list, im.Name)
		}
		sort.Strings(list)
		if strings.Join(list, ",") != want {
			t.Errorf("%q: %v, want %s", term, list, want)
		}
	}
}

// http:// typed for a registry holds for its tags too: their address has no place for it, and one on
// port 80 does not answer https at all.
func TestTagsOfPlainRegistry(t *testing.T) {
	withConfig(t, `{}`, nil)
	reg := newFakeRegistry(t, &fakeRegistry{repos: []string{"team/app"}})
	if _, err := SearchImages(context.Background(), "http://"+reg.host, "app"); err != nil {
		t.Fatal(err)
	}
	if r := newRegistry(context.Background(), reg.host, false); !r.plain {
		t.Error("the registry is asked over https again")
	}
	// https typed later is taken at its word.
	if _, err := SearchImages(context.Background(), "https://"+reg.host, "app"); err != nil {
		t.Fatal(err)
	}
	if r := newRegistry(context.Background(), reg.host, false); r.plain {
		t.Error("http is still held to")
	}
}

// A login that was changed or ran out is said, not taken for a registry that lists nothing.
func TestSearchLoginNoLongerRight(t *testing.T) {
	for _, auth := range []string{"basic", "bearer"} {
		// As Harbor: with a wrong password its own API goes on as for a visitor.
		reg := newFakeRegistry(t, &fakeRegistry{auth: auth, repos: []string{"team/app"}, extra: map[string]string{
			"/api/v2.0/repositories": `[{"name":"open/app"}]`}})
		withConfig(t, `{"auths":{"`+reg.host+`":{"auth":"`+base64.StdEncoding.EncodeToString([]byte("dev:old"))+`"}}}`, nil)
		if _, err := SearchImages(context.Background(), reg.host, "app"); err == nil || !strings.Contains(err.Error(), "sign out") {
			t.Errorf("%s: %v", auth, err)
		}
	}
}
