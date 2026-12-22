package docker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

// The registries `docker login` signed in to, read from the CLI's config.json (DOCKER_CONFIG, else
// ~/.docker): its auths, and its credential helpers (credsStore, credHelpers), asked as the CLI asks
// them. The engine's API knows none of these: a pull through it carries the login in X-Registry-Auth.

// RegistryLogin is a registry's login as the engine takes it (X-Registry-Auth).
type RegistryLogin struct {
	Username      string `json:"username,omitempty"`
	Password      string `json:"password,omitempty"`
	IdentityToken string `json:"identitytoken,omitempty"`
	ServerAddress string `json:"serveraddress,omitempty"`
}

type cliConfig struct {
	Auths map[string]struct {
		Auth          string `json:"auth"`
		IdentityToken string `json:"identitytoken"`
	} `json:"auths"`
	CredsStore  string            `json:"credsStore"`
	CredHelpers map[string]string `json:"credHelpers"`
}

// configPath is the CLI's config.json.
var configPath = func() string {
	if d := strings.TrimSpace(os.Getenv("DOCKER_CONFIG")); d != "" {
		return filepath.Join(d, "config.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".docker", "config.json")
}

func readCLIConfig() cliConfig {
	var c cliConfig
	if p := configPath(); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(data, &c)
		}
	}
	return c
}

// credHelper runs docker-credential-<name> with its action and input, as the CLI does.
var credHelper = func(name, action, input string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := run.Command(ctx, "docker-credential-"+name, action)
	cmd.Stdin = strings.NewReader(input)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && out.Len() > 0 {
			return nil, errors.New(strings.TrimSpace(out.String()))
		}
		return nil, fmt.Errorf("docker-credential-%s %s: %w %s", name, action, err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}

// IsDockerHub tells whether a registry's name is Docker Hub's.
func IsDockerHub(server string) bool {
	switch registryHost(server) {
	case "", "docker.io", "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		return true
	}
	return false
}

// registryHost is a server as config.json may spell it ("https://nexus:8443/v1/") as a host:port.
func registryHost(server string) string {
	s := strings.TrimSpace(strings.ToLower(server))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	return s
}

// Login is a registry `docker login` signed in to, and where config.json keeps it.
type Login struct {
	Registry string `json:"registry"` // host[:port]
	// Via: "auths" (config.json itself), "credHelpers:<helper>" or "credsStore:<helper>".
	Via string `json:"via"`
}

// Logins are the registries other than Docker Hub that `docker login` signed in to, sorted.
func Logins() []Login {
	c := readCLIConfig()
	via := map[string]string{}
	add := func(server, how string) {
		if h := registryHost(server); h != "" && !IsDockerHub(h) {
			if _, ok := via[h]; !ok {
				via[h] = how
			}
		}
	}
	for s, h := range c.CredHelpers {
		add(s, "credHelpers:"+h)
	}
	if c.CredsStore != "" {
		if out, err := credHelper(c.CredsStore, "list", ""); err == nil {
			var list map[string]string
			if json.Unmarshal(out, &list) == nil {
				for s := range list {
					add(s, "credsStore:"+c.CredsStore)
				}
			}
		}
	}
	for s := range c.Auths {
		add(s, "auths")
	}
	out := make([]Login, 0, len(via))
	for h, how := range via {
		out = append(out, Login{Registry: h, Via: how})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Registry < out[j].Registry })
	return out
}

// LoggedInRegistries are the registries other than Docker Hub that `docker login` signed in to,
// as host[:port], sorted.
func LoggedInRegistries() []string {
	var out []string
	for _, l := range Logins() {
		out = append(out, l.Registry)
	}
	return out
}

// RefRegistry is the registry a reference names: "nexus:8082/a/b:t" is nexus:8082, "a/b" Docker Hub
// ("docker.io").
func RefRegistry(ref string) string { return refRegistry(ref) }

// LoginFor is the login `docker login` keeps for a registry (host[:port]); ok false where none.
func LoginFor(server string) (RegistryLogin, bool) {
	host := registryHost(server)
	c := readCLIConfig()
	helper := c.CredsStore
	for s, h := range c.CredHelpers {
		if registryHost(s) == host {
			helper = h
		}
	}
	keys := []string{}
	for s := range c.Auths {
		if registryHost(s) == host {
			keys = append(keys, s)
		}
	}
	// The helper is asked for the server as it was logged in to (config.json's own spelling).
	if helper != "" {
		for _, k := range append(keys, host, "https://"+host) {
			out, err := credHelper(helper, "get", k)
			if err != nil {
				continue
			}
			var cred struct{ Username, Secret string }
			if json.Unmarshal(out, &cred) != nil || cred.Secret == "" {
				continue
			}
			l := RegistryLogin{ServerAddress: host, Username: cred.Username, Password: cred.Secret}
			if cred.Username == "<token>" {
				l = RegistryLogin{ServerAddress: host, IdentityToken: cred.Secret}
			}
			return l, true
		}
	}
	for _, k := range keys {
		a := c.Auths[k]
		if a.IdentityToken != "" {
			return RegistryLogin{ServerAddress: host, IdentityToken: a.IdentityToken}, true
		}
		raw, err := base64.StdEncoding.DecodeString(a.Auth)
		if err != nil {
			continue
		}
		if user, pass, ok := strings.Cut(string(raw), ":"); ok {
			return RegistryLogin{ServerAddress: host, Username: user, Password: pass}, true
		}
	}
	return RegistryLogin{}, false
}

// registryAuthHeader is X-Registry-Auth's value for a reference's registry ("": no login kept).
func registryAuthHeader(ref string) string {
	host := refRegistry(ref)
	if IsDockerHub(host) {
		return ""
	}
	l, ok := LoginFor(host)
	if !ok {
		return ""
	}
	data, _ := json.Marshal(l)
	return base64.URLEncoding.EncodeToString(data)
}

// refRegistry is the registry a reference names: "nexus:8082/a/b:t" is nexus:8082, "a/b" Docker Hub.
func refRegistry(ref string) string {
	first, _, ok := strings.Cut(ref, "/")
	if ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return strings.ToLower(first)
	}
	return "docker.io"
}

// splitRef is a reference's name and tag ("latest" where it names none).
func splitRef(ref string) (string, string) {
	name, tag := ref, "latest"
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		name, tag = ref[:i], ref[i+1:]
	}
	return name, tag
}

// doAuth is DoRaw with X-Registry-Auth set, where there is a login.
func (c *Client) doAuth(ctx context.Context, method, path, auth string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, nil)
	if err != nil {
		return nil, err
	}
	if auth != "" {
		req.Header.Set("X-Registry-Auth", auth)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		var msg struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &msg) == nil && msg.Message != "" {
			return nil, errors.New(msg.Message)
		}
		return nil, fmt.Errorf("docker API %s %s: %s", method, path, resp.Status)
	}
	return resp, nil
}

// PullProgress is how far a pull is: its layers, how many are there, and the bytes downloaded of
// those whose size the registry said.
type PullProgress struct {
	Ref     string `json:"ref"`
	Layers  int    `json:"layers"`
	Done    int    `json:"done"`
	Current int64  `json:"current"`
	Total   int64  `json:"total"`
	Status  string `json:"status"` // the engine's last word ("Downloading", "Extracting", …)
}

// pullTracker sums the engine's per-layer messages of a pull into a PullProgress.
type pullTracker struct {
	ref    string
	cur    map[string]int64
	total  map[string]int64
	done   map[string]bool
	order  []string
	status string
}

func newPullTracker(ref string) *pullTracker {
	return &pullTracker{ref: ref, cur: map[string]int64{}, total: map[string]int64{}, done: map[string]bool{}}
}

type pullMessage struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	Error          string `json:"error"`
	ProgressDetail struct {
		Current int64 `json:"current"`
		Total   int64 `json:"total"`
	} `json:"progressDetail"`
}

// add takes one message; it tells whether the progress changed in a way worth telling at once
// (a layer more, or done).
func (t *pullTracker) add(m pullMessage) bool {
	if m.Status != "" {
		t.status = m.Status
	}
	if m.ID == "" || strings.Contains(m.ID, ":") || strings.HasPrefix(m.Status, "Pulling from") || strings.HasPrefix(m.Status, "Digest") || strings.HasPrefix(m.Status, "Status") {
		return false
	}
	first := false
	if _, ok := t.cur[m.ID]; !ok {
		t.cur[m.ID] = 0
		t.order = append(t.order, m.ID)
		first = true
	}
	switch {
	case m.Status == "Downloading" && m.ProgressDetail.Total > 0:
		t.cur[m.ID], t.total[m.ID] = m.ProgressDetail.Current, m.ProgressDetail.Total
	case m.Status == "Download complete" || m.Status == "Verifying Checksum":
		if t.total[m.ID] > 0 {
			t.cur[m.ID] = t.total[m.ID]
		}
	case m.Status == "Pull complete" || m.Status == "Already exists":
		if t.total[m.ID] > 0 {
			t.cur[m.ID] = t.total[m.ID]
		}
		if !t.done[m.ID] {
			t.done[m.ID] = true
			return true
		}
	}
	return first
}

func (t *pullTracker) progress() PullProgress {
	p := PullProgress{Ref: t.ref, Layers: len(t.order), Done: len(t.done), Status: t.status}
	for _, id := range t.order {
		p.Current += t.cur[id]
		p.Total += t.total[id]
	}
	return p
}

// readPull reads a pull's message stream to its end, telling progress (at most every 150 ms, but
// for a layer more or done) where it is given.
func readPull(r io.Reader, ref string, progress func(PullProgress)) error {
	dec := json.NewDecoder(r)
	t := newPullTracker(ref)
	var last time.Time
	for {
		var msg pullMessage
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				if progress != nil {
					progress(t.progress())
				}
				return nil
			}
			return fmt.Errorf("pull %s: %w", ref, err)
		}
		if msg.Error != "" {
			return fmt.Errorf("pull %s: %s", ref, msg.Error)
		}
		if t.add(msg) || time.Since(last) > 150*time.Millisecond {
			if progress != nil {
				progress(t.progress())
			}
			last = time.Now()
		}
	}
}

// ImagePull pulls name:tag from its registry, with the login `docker login` keeps for it: its newest
// version, where the engine has an older one under the tag. progress, where given, is told how far
// it is.
func (c *Client) ImagePull(ctx context.Context, ref string, progress func(PullProgress)) error {
	name, tag := splitRef(ref)
	resp, err := c.doAuth(ctx, http.MethodPost, "/images/create?fromImage="+url.QueryEscape(name)+"&tag="+url.QueryEscape(tag), registryAuthHeader(ref))
	if err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	defer resp.Body.Close()
	return readPull(resp.Body, ref, progress)
}

// RegistryDigest is the tag's digest in its registry now (the manifest list's, as a pull records it
// in RepoDigests), asked by the engine with the login kept for it: nothing is pulled.
func (c *Client) RegistryDigest(ctx context.Context, ref string) (string, error) {
	resp, err := c.doAuth(ctx, http.MethodGet, "/distribution/"+ref+"/json", registryAuthHeader(ref))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		Descriptor struct {
			Digest string `json:"digest"`
		} `json:"Descriptor"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", err
	}
	if !strings.HasPrefix(out.Descriptor.Digest, "sha256:") {
		return "", errors.New("the registry did not name a digest")
	}
	return out.Descriptor.Digest, nil
}

// ImageRepoDigests are the digests the image was pulled by.
func (c *Client) ImageRepoDigests(ctx context.Context, ref string) ([]string, error) {
	var out struct {
		RepoDigests []string `json:"RepoDigests"`
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/images/"+ref+"/json", nil, &out); err != nil {
		return nil, err
	}
	return out.RepoDigests, nil
}

// ImageTag names the image src as ref too.
func (c *Client) ImageTag(ctx context.Context, src, ref string) error {
	name, tag := splitRef(ref)
	return c.DoJSON(ctx, http.MethodPost, "/images/"+src+"/tag?repo="+url.QueryEscape(name)+"&tag="+url.QueryEscape(tag), nil, nil)
}
