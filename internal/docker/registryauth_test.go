package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withConfig makes config.json (DOCKER_CONFIG) hold text, and credential helpers answer from creds
// (helper -> server -> {Username, Secret}); a helper's list is its servers.
func withConfig(t *testing.T, text string, creds map[string]map[string][2]string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", dir)
	old := credHelper
	credHelper = func(name, action, input string) ([]byte, error) {
		h, ok := creds[name]
		if !ok {
			return nil, fmt.Errorf("docker-credential-%s: not found", name)
		}
		switch action {
		case "list":
			list := map[string]string{}
			for s, c := range h {
				list[s] = c[0]
			}
			return json.Marshal(list)
		case "get":
			c, ok := h[input]
			if !ok {
				return nil, errors.New("credentials not found in native keychain")
			}
			return json.Marshal(map[string]string{"ServerURL": input, "Username": c[0], "Secret": c[1]})
		}
		return nil, errors.New("unknown action")
	}
	t.Cleanup(func() { credHelper = old })
}

func TestLoggedInRegistries(t *testing.T) {
	withConfig(t, `{
		"auths": {"https://index.docker.io/v1/": {}, "nexus.corp:8082": {"auth": "`+base64.StdEncoding.EncodeToString([]byte("dev:pw"))+`"}},
		"credsStore": "desktop",
		"credHelpers": {"ghcr.io": "gh"}
	}`, map[string]map[string][2]string{
		"desktop": {"https://index.docker.io/v1/": {"me", "hub"}, "https://harbor.corp/": {"robot", "tok"}},
	})
	got := strings.Join(LoggedInRegistries(), ",")
	if got != "ghcr.io,harbor.corp,nexus.corp:8082" {
		t.Fatalf("logged in: %s", got)
	}
}

// Logins say where each login is kept: a helper of its own before the store, the store before
// config.json's auths.
func TestLoginsSayWhereTheyAreKept(t *testing.T) {
	withConfig(t, `{
		"auths": {"nexus.corp:8082": {"auth": "`+base64.StdEncoding.EncodeToString([]byte("dev:pw"))+`"}, "harbor.corp": {}},
		"credsStore": "desktop",
		"credHelpers": {"ghcr.io": "gh"}
	}`, map[string]map[string][2]string{
		"desktop": {"https://harbor.corp/": {"robot", "tok"}, "docker.io": {"me", "hub"}},
	})
	var got []string
	for _, l := range Logins() {
		got = append(got, l.Registry+"="+l.Via)
	}
	if s := strings.Join(got, " "); s != "ghcr.io=credHelpers:gh harbor.corp=credsStore:desktop nexus.corp:8082=auths" {
		t.Fatalf("logins: %s", s)
	}
	if RefRegistry("nexus.corp:8082/a/b:1") != "nexus.corp:8082" || RefRegistry("postgres:16") != "docker.io" {
		t.Fatal("RefRegistry")
	}
}

func TestLoginFor(t *testing.T) {
	withConfig(t, `{
		"auths": {"nexus.corp:8082": {"auth": "`+base64.StdEncoding.EncodeToString([]byte("dev:p:w"))+`"}, "harbor.corp": {}, "tok.corp": {"identitytoken": "idt"}},
		"credHelpers": {"harbor.corp": "secure"}
	}`, map[string]map[string][2]string{
		"secure": {"harbor.corp": {"robot", "s3"}},
	})
	cases := map[string]RegistryLogin{
		"nexus.corp:8082":        {ServerAddress: "nexus.corp:8082", Username: "dev", Password: "p:w"},
		"https://harbor.corp/v2": {ServerAddress: "harbor.corp", Username: "robot", Password: "s3"},
		"tok.corp":               {ServerAddress: "tok.corp", IdentityToken: "idt"},
	}
	for server, want := range cases {
		if got, ok := LoginFor(server); !ok || got != want {
			t.Errorf("LoginFor(%q) = %+v %v, want %+v", server, got, ok, want)
		}
	}
	if _, ok := LoginFor("other.corp"); ok {
		t.Error("a login for a registry never logged in to")
	}
	// The header the engine takes: for the reference's registry; none for Docker Hub.
	h := registryAuthHeader("nexus.corp:8082/getccapps/datacc:latest")
	raw, _ := base64.URLEncoding.DecodeString(h)
	var l RegistryLogin
	if json.Unmarshal(raw, &l) != nil || l.Username != "dev" || l.ServerAddress != "nexus.corp:8082" {
		t.Errorf("header %q", raw)
	}
	if h := registryAuthHeader("getccapps/datacc:latest"); h != "" {
		t.Errorf("Docker Hub got a header: %q", h)
	}
}

func TestRefParts(t *testing.T) {
	regs := map[string]string{
		"getccapps/datacc:latest":            "docker.io",
		"redis":                              "docker.io",
		"nexus.corp:8082/getccapps/datacc:1": "nexus.corp:8082",
		"localhost/a/b":                      "localhost",
		"host:5000/a":                        "host:5000",
	}
	for in, want := range regs {
		if got := refRegistry(in); got != want {
			t.Errorf("refRegistry(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string][2]string{
		"a/b":              {"a/b", "latest"},
		"a/b:1.2":          {"a/b", "1.2"},
		"host:5000/a/b":    {"host:5000/a/b", "latest"},
		"host:5000/a/b:v1": {"host:5000/a/b", "v1"},
	} {
		if n, tag := splitRef(in); n != want[0] || tag != want[1] {
			t.Errorf("splitRef(%q) = %q %q", in, n, tag)
		}
	}
	for in, want := range map[string]bool{"docker.io": true, "https://index.docker.io/v1/": true, "registry-1.docker.io": true, "nexus:8082": false, "ghcr.io": false} {
		if IsDockerHub(in) != want {
			t.Errorf("IsDockerHub(%q) != %v", in, want)
		}
	}
}

func TestPullProgress(t *testing.T) {
	stream := strings.Join([]string{
		`{"status":"Pulling from getccapps/datacc","id":"latest"}`,
		`{"status":"Pulling fs layer","id":"aaa"}`,
		`{"status":"Already exists","id":"bbb"}`,
		`{"status":"Downloading","id":"aaa","progressDetail":{"current":1048576,"total":4194304}}`,
		`{"status":"Download complete","id":"aaa"}`,
		`{"status":"Pull complete","id":"aaa"}`,
		`{"status":"Digest: sha256:abc"}`,
		`{"status":"Status: Downloaded newer image for getccapps/datacc:latest"}`,
	}, "\n")
	var seen []PullProgress
	if err := readPull(strings.NewReader(stream), "getccapps/datacc:latest", func(p PullProgress) { seen = append(seen, p) }); err != nil {
		t.Fatal(err)
	}
	last := seen[len(seen)-1]
	if last.Layers != 2 || last.Done != 2 || last.Current != 4194304 || last.Total != 4194304 || last.Ref != "getccapps/datacc:latest" {
		t.Fatalf("last %+v", last)
	}
	// An error in the stream is the pull's.
	err := readPull(strings.NewReader(`{"status":"Pulling fs layer","id":"a"}`+"\n"+`{"error":"unauthorized: authentication required"}`), "x", nil)
	if err == nil || !strings.Contains(err.Error(), "unauthorized") {
		t.Fatalf("error %v", err)
	}
}

// The engine is asked with the login of the image's registry, and always pulls (an older image
// under the tag is updated); its digest is asked of /distribution without a pull.
func TestPullAndDigestCarryTheLogin(t *testing.T) {
	withConfig(t, `{"auths": {"nexus.corp:8082": {"auth": "`+base64.StdEncoding.EncodeToString([]byte("dev:pw"))+`"}}}`, nil)
	var asked []string
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("X-Registry-Auth")
		raw, _ := base64.URLEncoding.DecodeString(auth)
		asked = append(asked, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+string(raw))
		switch {
		case strings.HasSuffix(r.URL.Path, "/images/create"):
			fmt.Fprintln(w, `{"status":"Pulling fs layer","id":"a"}`)
			fmt.Fprintln(w, `{"status":"Pull complete","id":"a"}`)
		case strings.Contains(r.URL.Path, "/distribution/"):
			fmt.Fprint(w, `{"Descriptor":{"digest":"sha256:feed"}}`)
		case strings.HasSuffix(r.URL.Path, "/json"):
			fmt.Fprint(w, `{"RepoDigests":["nexus.corp:8082/getccapps/datacc@sha256:old"]}`)
		case strings.HasSuffix(r.URL.Path, "/tag"):
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	c := DefaultManager().ActiveClient()
	if c == nil {
		t.Fatal("no client")
	}
	ctx := context.Background()
	var p PullProgress
	if err := c.ImagePull(ctx, "nexus.corp:8082/getccapps/datacc:latest", func(x PullProgress) { p = x }); err != nil {
		t.Fatal(err)
	}
	if p.Done != 1 {
		t.Errorf("progress %+v", p)
	}
	d, err := c.RegistryDigest(ctx, "nexus.corp:8082/getccapps/datacc:latest")
	if err != nil || d != "sha256:feed" {
		t.Fatalf("digest %q %v", d, err)
	}
	if i, err := c.ImageInfoAPI(ctx, "getccapps/datacc:latest"); err != nil || len(i.Digests) != 1 {
		t.Fatalf("repo digests %v %v", i, err)
	}
	if err := c.ImageTag(ctx, "nexus.corp:8082/getccapps/datacc:latest", "getccapps/datacc:latest"); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(asked, "\n")
	for _, want := range []string{
		"POST /images/create?fromImage=nexus.corp%3A8082%2Fgetccapps%2Fdatacc&tag=latest {\"username\":\"dev\",\"password\":\"pw\",\"serveraddress\":\"nexus.corp:8082\"}",
		"GET /distribution/nexus.corp:8082/getccapps/datacc:latest/json? {\"username\":\"dev\"",
		"tag?repo=getccapps%2Fdatacc&tag=latest",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("the engine was not asked %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "GET /images/nexus.corp:8082/getccapps/datacc:latest/json") {
		t.Error("the pull was skipped for an image already there")
	}
}

// The log sizes' helper image is pulled by the ensurer the app sets (internal/pull), not straight
// from Docker Hub; one the engine has is not pulled.
func TestHelperImageGoesThroughTheEnsurer(t *testing.T) {
	has := false
	var asked []string
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/images/alpine:latest/json") && has {
			fmt.Fprint(w, `{}`)
			return
		}
		http.NotFound(w, r)
	}))
	c := DefaultManager().ActiveClient()
	var got []string
	SetImageEnsurer(func(_ context.Context, cl *Client, image, reason string) error {
		if cl != c {
			t.Error("another client")
		}
		got = append(got, image+" for "+reason)
		return errors.New("manifest unknown")
	})
	t.Cleanup(func() { SetImageEnsurer(nil) })
	if err := c.ensureImage(context.Background(), "alpine", "latest"); err == nil || err.Error() != "manifest unknown" {
		t.Fatalf("err %v", err)
	}
	if strings.Join(got, ",") != LogHelperImage()+" for log sizes" {
		t.Fatalf("ensurer asked %v", got)
	}
	for _, a := range asked {
		if strings.Contains(a, "/images/create") {
			t.Fatalf("pulled by itself: %v", asked)
		}
	}
	has, got = true, nil
	if err := c.ensureImage(context.Background(), "alpine", "latest"); err != nil || len(got) != 0 {
		t.Fatalf("an image the engine has: %v %v", err, got)
	}
}

// A pull that is refused tells why, also where the answer is not the engine's JSON (Docker Desktop's
// proxy answers in plain text).
func TestRefusedPullTellsWhy(t *testing.T) {
	withConfig(t, `{}`, nil)
	for body, want := range map[string]string{
		`{"message":"pull access denied"}`:  "pull postgres:16: pull access denied",
		"registry access\nis not allowed\n": "400 Bad Request: registry access is not allowed",
		`{"error":"blocked by policy"}`:     `400 Bad Request: {"error":"blocked by policy"}`,
		"400 Bad Request":                   "tag=16: 400 Bad Request",
		"":                                  "tag=16: 400 Bad Request",
	} {
		useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, body)
		}))
		err := DefaultManager().ActiveClient().ImagePull(context.Background(), "postgres:16", nil)
		if err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%q: %v, want …%s", body, err, want)
		}
	}
}
