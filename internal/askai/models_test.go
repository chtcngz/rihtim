package askai

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReadSetup(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	user := write("user", "\ufeff"+`{"model":"from-model","env":{"ANTHROPIC_BASE_URL":"https://user","ANTHROPIC_AUTH_TOKEN":"key","TIMEOUT":5}}`)
	managed := write("managed", `{"apiKeyHelper":"x","env":{"ANTHROPIC_BASE_URL":"https://company"}}`)
	s, err := readSetup([]string{"ANTHROPIC_BASE_URL=https://own", "OWN=1"}, user, managed, filepath.Join(dir, "none"))
	if err != nil || s.Env["ANTHROPIC_BASE_URL"] != "https://company" || s.Env["ANTHROPIC_AUTH_TOKEN"] != "key" || s.Env["TIMEOUT"] != "5" || s.Env["OWN"] != "1" || s.Default != "from-model" || !s.Helper {
		t.Errorf("%+v, %v", s, err)
	}
	if s, _ := readSetup([]string{"ANTHROPIC_MODEL=from-env"}, user); s.Default != "from-env" {
		t.Errorf("the default is %q", s.Default)
	}
	if _, err := readSetup(nil, write("broken", `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-secret" oops`)); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("a broken file: %v", err)
	}
}

func TestListModels(t *testing.T) {
	var got http.Header
	var path, body string
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, path = r.Header, r.URL.Path
		if status == 302 {
			w.Header().Set("Location", "http://127.0.0.1:1/elsewhere")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	setup := func(more ...string) Setup {
		s := Setup{Default: "qwen", Env: map[string]string{"ANTHROPIC_BASE_URL": srv.URL + "/gate/", "ANTHROPIC_AUTH_TOKEN": "tok"}}
		for i := 0; i < len(more); i += 2 {
			s.Env[more[i]] = more[i+1]
		}
		return s
	}

	body = `{"data":[{"id":"qwen3-coder"},{"id":"GLM-4.6"},{"id":"openai/gpt-oss:120b"},{"id":"qwen3-coder"},{"id":"bad\" & calc"},{"id":""}],"has_more":false}`
	m, err := ListModels(t.Context(), setup("ANTHROPIC_API_KEY", "k2", "ANTHROPIC_CUSTOM_HEADERS", "X-Team: shop\nbroken\nX-Two: a:b"))
	if err != nil || !slices.Equal(m.Names, []string{"GLM-4.6", "openai/gpt-oss:120b", "qwen3-coder"}) || m.Default != "qwen" || m.Server != strings.TrimPrefix(srv.URL, "http://") {
		t.Errorf("%+v, %v", m, err)
	}
	if path != "/gate/v1/models" || got.Get("Authorization") != "Bearer tok" || got.Get("X-Api-Key") != "k2" || got.Get("X-Team") != "shop" || got.Get("X-Two") != "a:b" || got.Get("Anthropic-Version") == "" {
		t.Errorf("asked %s with %v", path, got)
	}

	for _, c := range []struct {
		status     int
		body, want string
	}{{401, "", "refused the key"}, {404, "", "does not list"}, {200, "<html>", "does not list"}, {500, "", "answered 500"}, {302, "", "answered 302"}} {
		status, body = c.status, c.body
		if _, err := ListModels(t.Context(), setup()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%d: %v", c.status, err)
		}
	}
	status = 401
	if _, err := ListModels(t.Context(), Setup{Helper: true, Env: map[string]string{"ANTHROPIC_BASE_URL": srv.URL}}); err == nil || !strings.Contains(err.Error(), "apiKeyHelper") {
		t.Errorf("a key from a command: %v", err)
	}
	for _, bad := range []string{"not an address", "ftp://x", "http://"} {
		if _, err := ListModels(t.Context(), setup("ANTHROPIC_BASE_URL", bad)); err == nil || !strings.Contains(err.Error(), "not valid") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := ListModels(t.Context(), setup("ANTHROPIC_BASE_URL", "http://user:pass-word@127.0.0.1:1")); err == nil || strings.Contains(err.Error(), "pass-word") {
		t.Errorf("a server that is not there: %v", err)
	}
	got = nil
	if m, err := ListModels(t.Context(), Setup{Env: map[string]string{"ANTHROPIC_API_KEY": "k"}}); err != nil || m.Server != "" || !slices.Contains(m.Names, "opus") || got != nil {
		t.Errorf("with no server of its own: %+v, %v", m, err)
	}
}

func TestValidModel(t *testing.T) {
	for name, want := range map[string]bool{"qwen3-coder": true, "claude-sonnet-5-6[1m]": true, "openai/gpt-oss:120b": true, "us.anthropic.x@2": true,
		"": false, "-p": false, "a b": false, `a"b`: false, "a&calc": false, "a%PATH%": false, "a\nb": false, "ş": false} {
		if ValidModel(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}

func TestModelIsPassedOn(t *testing.T) {
	_, err, _, g := ask(t, t.Context(), Ask{Text: "x", Model: "qwen3-coder"}, whole, "")
	if i := slices.Index(g.Args, "--model"); err != nil || i < 0 || g.Args[i+1] != "qwen3-coder" {
		t.Errorf("%q, %v", g.Args, err)
	}
	if _, _, _, g := ask(t, t.Context(), Ask{Text: "x"}, whole, ""); slices.Contains(g.Args, "--model") {
		t.Errorf("a model nobody chose: %q", g.Args)
	}
	if _, err, _, _ := ask(t, t.Context(), Ask{Text: "x", Model: "a & b"}, whole, ""); err == nil {
		t.Error("a name with a command in it is taken")
	}
}
