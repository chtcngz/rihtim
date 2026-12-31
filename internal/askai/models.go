package askai

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// Setup is what the CLI is set up with, as far as Rıhtım needs it to ask the same server for its models.
type Setup struct {
	Env     map[string]string // the settings' env over this program's own
	Default string            // the model it takes when none is said, "" when the CLI picks one
	Helper  bool              // a command gives the key (apiKeyHelper)
}

// Models are what can be chosen.
type Models struct {
	Server  string   `json:"server"` // host of the server they are from, "" for the CLI's own names
	Names   []string `json:"names"`
	Default string   `json:"default"`
	Error   string   `json:"error,omitempty"` // why there are no names (AIModels)
}

// The names every CLI knows, for one that is signed in and has no server of its own set.
var aliases = []string{"sonnet", "opus", "haiku"}

const (
	modelsWait = 10 * time.Second
	modelsMost = 8 << 20
)

// SettingsPath is the user's settings file of the CLI.
func SettingsPath() string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	return filepath.Join(dir, "settings.json")
}

// managedPath is the settings file a company puts on its computers; it wins over the user's.
func managedPath(goos string) string {
	switch goos {
	case "windows":
		return `C:\Program Files\ClaudeCode\managed-settings.json`
	case "darwin":
		return "/Library/Application Support/ClaudeCode/managed-settings.json"
	}
	return "/etc/claude-code/managed-settings.json"
}

// ReadSetup reads the settings the CLI goes by.
func ReadSetup() (Setup, error) {
	return readSetup(os.Environ(), SettingsPath(), managedPath(runtime.GOOS))
}

func readSetup(environ []string, files ...string) (Setup, error) {
	s := setupOf(environ)
	for _, f := range files {
		if err := s.takeFile(f); err != nil {
			return s, err
		}
	}
	return s.done(), nil
}

func setupOf(environ []string) Setup {
	s := Setup{Env: map[string]string{}}
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			s.Env[k] = v
		}
	}
	return s
}

func (s *Setup) takeFile(path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.take(b, path)
}

// take lays a settings file over what is known.
func (s *Setup) take(b []byte, path string) error {
	var got struct {
		Env    map[string]any
		Model  string
		Helper string `json:"apiKeyHelper"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\ufeff")), &got); err != nil {
		// Not err itself: it may quote the file, and the key is in there.
		return fmt.Errorf("the Claude CLI's settings file is not valid JSON: %s", path)
	}
	for k, v := range got.Env {
		s.Env[k] = fmt.Sprint(v)
	}
	if got.Model != "" {
		s.Default = got.Model
	}
	s.Helper = s.Helper || got.Helper != ""
	return nil
}

func (s Setup) done() Setup {
	if m := s.Env["ANTHROPIC_MODEL"]; m != "" {
		s.Default = m
	}
	return s
}

// ListModels asks the server the CLI is set up with for its models. The key goes to that server only.
func ListModels(ctx context.Context, s Setup) (Models, error) {
	out := Models{Names: aliases, Default: s.Default}
	base, token, key := s.Env["ANTHROPIC_BASE_URL"], s.Env["ANTHROPIC_AUTH_TOKEN"], s.Env["ANTHROPIC_API_KEY"]
	if base == "" {
		return out, nil // Anthropic's own: these names are always the newest ones
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/v1/models?limit=1000")
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return out, errors.New("the server's address in the Claude CLI's settings is not valid")
	}
	out.Server, out.Names = u.Host, []string{}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return out, errors.New("the server's address in the Claude CLI's settings is not valid")
	}
	req.Header.Set("anthropic-version", "2023-06-01")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("x-api-key", key)
	}
	for _, l := range strings.Split(s.Env["ANTHROPIC_CUSTOM_HEADERS"], "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) != "" {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	res, err := client(s.Env).Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // without the address: it may hold a password
		}
		return out, fmt.Errorf("the AI server could not be reached: %w", err)
	}
	defer res.Body.Close()
	switch {
	case (res.StatusCode == 401 || res.StatusCode == 403) && s.Helper && token == "" && key == "":
		return out, errors.New("the key of the AI server comes from a command (apiKeyHelper), so its models cannot be listed here: write the model's name")
	case res.StatusCode == 401 || res.StatusCode == 403:
		return out, errors.New("the AI server refused the key")
	case res.StatusCode == 404 || res.StatusCode == 405:
		return out, errors.New("the AI server does not list its models: write the model's name")
	case res.StatusCode != 200:
		return out, fmt.Errorf("the AI server answered %d instead of its models", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, modelsMost))
	if err != nil {
		return out, fmt.Errorf("the AI server could not be reached: %w", err)
	}
	var got struct{ Data []struct{ ID string } }
	if json.Unmarshal(b, &got) != nil {
		return out, errors.New("the AI server does not list its models: write the model's name")
	}
	for _, m := range got.Data {
		if ValidModel(m.ID) && !slices.Contains(out.Names, m.ID) {
			out.Names = append(out.Names, m.ID)
		}
	}
	slices.SortFunc(out.Names, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out, nil
}

// client goes the way the CLI goes: through its proxy, with the company's own certificate.
func client(env map[string]string) *http.Client {
	either := func(name string) string { return orElse(env[strings.ToLower(name)], env[name]) }
	proxy := (&httpproxy.Config{HTTPProxy: either("HTTP_PROXY"), HTTPSProxy: either("HTTPS_PROXY"), NoProxy: either("NO_PROXY")}).ProxyFunc()
	t := &http.Transport{Proxy: func(r *http.Request) (*url.URL, error) { return proxy(r.URL) }, DisableKeepAlives: true}
	if f := env["NODE_EXTRA_CA_CERTS"]; f != "" {
		if pem, err := os.ReadFile(f); err == nil {
			pool, err := x509.SystemCertPool()
			if err != nil {
				pool = x509.NewCertPool()
			}
			pool.AppendCertsFromPEM(pem)
			t.TLSClientConfig = &tls.Config{RootCAs: pool}
		}
	}
	return &http.Client{Transport: t, Timeout: modelsWait,
		// Another address would get the key.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+\[\]-]{0,199}$`)

// ValidModel: a name that is safe as an argument, also through Windows' command prompt (claude.cmd).
func ValidModel(name string) bool { return modelName.MatchString(name) }
