package docker

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Finding images in registries: Docker Hub, and any other (Nexus, Harbor, GitLab, a plain
// registry:2…), signed in to or not. Docker Hub is asked through the engine. Another registry has no
// search every one of them answers, so it is asked in the ways there are, until one does:
//
//   - its list of repositories (/v2/_catalog), filtered here: Nexus, registry:2, Artifactory;
//   - docker's old search (/v1/search): a Nexus with "Docker V1 API" on finds what its proxy
//     repositories have not cached yet, too;
//   - Harbor's and Nexus's own search;
//   - the name itself, asked for its tags: a registry that lists nothing (ghcr.io, GitLab) still
//     tells whether an image is there.
//
// It is this computer that asks, not the engine: a registry only the engine reaches is not found.

// FoundImage is an image a search found.
type FoundImage struct {
	// What docker pull takes, without a tag.
	Ref         string `json:"ref"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Stars       int    `json:"stars"`
	Official    bool   `json:"official"`
}

// Found is a registry's answer.
type Found struct {
	Registry string       `json:"registry"`
	Images   []FoundImage `json:"images"`
	// There are more than these.
	More bool `json:"more"`
	// The registry was asked with the login docker keeps for it.
	SignedIn bool `json:"signedIn"`
	// It does not list its images: only an exact name can be found in it.
	NoList bool `json:"noList"`
	// A Nexus asked at its own address: the repositories in it whose images match, but which docker
	// reaches at another address (their connector's port).
	Elsewhere []string `json:"elsewhere"`
}

const (
	maxFound     = 200
	catalogPage  = 1000
	catalogPages = 30
)

// SearchImages looks for term in a registry (docker.io: Docker Hub).
func SearchImages(ctx context.Context, registry, term string) (Found, error) {
	term = strings.TrimSpace(term)
	plain := strings.HasPrefix(strings.ToLower(strings.TrimSpace(registry)), "http://")
	host, err := CleanRegistry(registry)
	if err != nil {
		return Found{}, err
	}
	if host == HubHost {
		return searchHub(ctx, term)
	}
	plainHosts.Store(host, plain)
	r := newRegistry(ctx, host, plain)
	return r.search(ctx, term)
}

// plainHosts are the registries last searched, and whether http:// was typed for them: an image's name
// (nexus:8082/team/app), all that is known when its tags are asked for, does not say.
var plainHosts sync.Map // host -> bool

func searchHub(ctx context.Context, term string) (Found, error) {
	out := Found{Registry: HubHost, Images: []FoundImage{}, Elsewhere: []string{}}
	if term == "" {
		return out, errors.New("type a part of the image's name to search Docker Hub")
	}
	c, err := engineClient(ctx)
	if err != nil {
		return out, err
	}
	var raw []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Stars       int    `json:"star_count"`
		Official    bool   `json:"is_official"`
	}
	const limit = 100
	if err := c.DoJSON(ctx, http.MethodGet, "/images/search?limit="+strconv.Itoa(limit)+"&term="+url.QueryEscape(term), nil, &raw); err != nil {
		return out, err
	}
	for _, r := range raw {
		out.Images = append(out.Images, FoundImage{Ref: r.Name, Name: r.Name, Description: r.Description, Stars: r.Stars, Official: r.Official})
	}
	out.More = len(raw) >= limit
	return out, nil
}

// --- a registry over HTTP ------------------------------------------------------------------------------

// registry speaks to a registry as docker does: https, plain http only where docker would allow it or
// nothing secret is sent, and the token (or the basic login) it asks for.
type registry struct {
	host     string
	base     string // scheme://host, once it is known
	plain    bool   // http:// was typed
	insecure bool   // this computer itself, or in the engine's insecure-registries
	login    RegistryLogin
	signedIn bool
	gave     bool // the login was sent: over plain http it may be held back
	client   *http.Client

	mu     sync.Mutex
	tokens map[string]string // scope -> Authorization
}

func newRegistry(ctx context.Context, host string, plain bool) *registry {
	if was, ok := plainHosts.Load(host); ok && was.(bool) {
		plain = true
	}
	r := &registry{host: host, plain: plain, tokens: map[string]string{}}
	r.login, r.signedIn = LoginFor(host)
	r.insecure = isLoopback(host) || engineTrusts(ctx, host)
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: registryCAs(host), InsecureSkipVerify: r.insecure}
	tr.DialContext = (&net.Dialer{Timeout: 8 * time.Second}).DialContext
	tr.DisableKeepAlives = true // one search's client: nothing is to stay open after it
	r.client = &http.Client{Transport: tr, Timeout: 40 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// A login sent over https does not follow the registry to plain http.
		if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("it redirects from https to http")
		}
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	}}
	return r
}

func isLoopback(host string) bool {
	h := host
	if n, _, err := net.SplitHostPort(host); err == nil {
		h = n
	}
	h = strings.Trim(h, "[]")
	ip := net.ParseIP(h)
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || (ip != nil && ip.IsLoopback())
}

// engineTrusts tells whether the engine is told to use the registry without TLS, or without checking
// its certificate (insecure-registries in daemon.json).
var engineTrusts = func(ctx context.Context, host string) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := engineClient(ctx)
	if err != nil {
		return false
	}
	var info struct {
		RegistryConfig struct {
			IndexConfigs map[string]struct{ Secure bool }
		}
	}
	if c.DoJSON(ctx, http.MethodGet, "/info", nil, &info) != nil {
		return false
	}
	x, ok := info.RegistryConfig.IndexConfigs[host]
	return ok && !x.Secure
}

// certFolder is the registry's folder in certs.d: docker leaves the colon out on Windows, where a
// folder's name cannot have one.
func certFolder(host string) string {
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(host, ":", "")
	}
	return host
}

// registryCAs are the system's certificate authorities and those docker is given for the registry
// (certs.d/<host>/*.crt).
func registryCAs(host string) *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	dirs := []string{"/etc/docker/certs.d"}
	if p := configPath(); p != "" {
		dirs = append(dirs, filepath.Join(filepath.Dir(p), "certs.d"))
	}
	for _, d := range dirs {
		files, _ := filepath.Glob(filepath.Join(d, certFolder(host), "*.crt"))
		for _, f := range files {
			if pem, err := os.ReadFile(f); err == nil {
				pool.AppendCertsFromPEM(pem)
			}
		}
	}
	return pool
}

// statusError is a registry's answer other than 200.
type statusError struct {
	host   string
	status int
}

func (e *statusError) Error() string {
	switch e.status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Sprintf("%s does not let this login (or no login) in: sign in to it, or ask for the right to see its images", e.host)
	case http.StatusTooManyRequests:
		return fmt.Sprintf("%s: too many requests for now, try again later", e.host)
	}
	return fmt.Sprintf("%s answered %d %s", e.host, e.status, http.StatusText(e.status))
}

func statusOf(err error) int {
	var s *statusError
	if errors.As(err, &s) {
		return s.status
	}
	return 0
}

// connect finds out whether the registry is spoken to over https or http.
func (r *registry) connect(ctx context.Context) error {
	if r.base != "" {
		return nil
	}
	try := func(base string) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v2/", nil)
		if err != nil {
			return err
		}
		resp, err := r.client.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		r.base = base
		return nil
	}
	if r.plain {
		return r.unreachable(try("http://" + r.host))
	}
	err := try("https://" + r.host)
	if err == nil {
		return nil
	}
	// It speaks http on that port, or docker is told that it may.
	if strings.Contains(err.Error(), "server gave HTTP response to HTTPS client") || r.insecure {
		if try("http://"+r.host) == nil {
			return nil
		}
	}
	return r.unreachable(err)
}

func (r *registry) unreachable(err error) error {
	if err == nil {
		return nil
	}
	var unknown x509.UnknownAuthorityError
	if errors.As(err, &unknown) {
		return fmt.Errorf("%s has a certificate this computer does not trust: add its authority to the system, or to certs.d/%s/ca.crt in docker's folder", r.host, certFolder(r.host))
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("%s cannot be reached: %w", r.host, err)
}

// secretsOK: a login goes to an address only over https, or where docker itself would send it.
func (r *registry) secretsOK(u *url.URL) bool { return u.Scheme == "https" || r.insecure }

// get asks the registry for a path, answering its challenge once, and decodes the JSON it sends. It
// returns the answer's headers.
func (r *registry) get(ctx context.Context, p, scope string, into any) (http.Header, error) {
	if err := r.connect(ctx); err != nil {
		return nil, err
	}
	ask := func(auth string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+p, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		return r.client.Do(req)
	}
	r.mu.Lock()
	known := r.tokens[scope]
	r.mu.Unlock()
	resp, err := ask(known)
	if err != nil {
		return nil, r.unreachable(err)
	}
	if resp.StatusCode == http.StatusUnauthorized && known == "" {
		challenges := resp.Header.Values("WWW-Authenticate")
		resp.Body.Close()
		auth, err := r.authorize(ctx, challenges, scope)
		if err != nil {
			return nil, err
		}
		if auth == "" {
			return nil, &statusError{r.host, http.StatusUnauthorized}
		}
		r.mu.Lock()
		r.tokens[scope] = auth
		r.mu.Unlock()
		if resp, err = ask(auth); err != nil {
			return nil, r.unreachable(err)
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.Header, &statusError{r.host, resp.StatusCode}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(into); err != nil {
		return resp.Header, fmt.Errorf("%s: not a registry's answer", r.host)
	}
	return resp.Header, nil
}

var challengeParam = regexp.MustCompile(`([a-zA-Z_]+)="([^"]*)"`)

// authorize gives the Authorization a challenge asks for ("": it cannot be given).
func (r *registry) authorize(ctx context.Context, challenges []string, scope string) (string, error) {
	base, _ := url.Parse(r.base)
	for _, ch := range challenges {
		kind, rest, _ := strings.Cut(strings.TrimSpace(ch), " ")
		switch strings.ToLower(kind) {
		case "basic":
			if r.signedIn && r.login.Password != "" && r.secretsOK(base) {
				req := &http.Request{Header: http.Header{}}
				req.SetBasicAuth(r.login.Username, r.login.Password)
				r.gave = true
				return req.Header.Get("Authorization"), nil
			}
		case "bearer":
			params := map[string]string{}
			for _, m := range challengeParam.FindAllStringSubmatch(rest, -1) {
				params[strings.ToLower(m[1])] = m[2]
			}
			token, err := r.token(ctx, params, scope)
			if err != nil {
				return "", err
			}
			return "Bearer " + token, nil
		}
	}
	return "", nil
}

// token asks the registry's token service for one, with the login or without.
func (r *registry) token(ctx context.Context, params map[string]string, scope string) (string, error) {
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Host == "" || (realm.Scheme != "https" && realm.Scheme != "http") {
		return "", fmt.Errorf("%s asks for a login in a way that is not understood", r.host)
	}
	if params["scope"] != "" {
		scope = params["scope"]
	}
	q := realm.Query()
	if params["service"] != "" {
		q.Set("service", params["service"])
	}
	var req *http.Request
	secret := r.signedIn && r.secretsOK(realm)
	r.gave = r.gave || secret
	if secret && r.login.IdentityToken != "" {
		q.Set("scope", scope)
		q.Set("grant_type", "refresh_token")
		q.Set("client_id", "rihtim")
		q.Set("refresh_token", r.login.IdentityToken)
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, realm.String(), strings.NewReader(q.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	} else {
		if scope != "" {
			q.Set("scope", scope)
		}
		realm.RawQuery = q.Encode()
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
		if err == nil && secret {
			req.SetBasicAuth(r.login.Username, r.login.Password)
		}
	}
	if err != nil {
		return "", err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return "", r.unreachable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &statusError{r.host, http.StatusUnauthorized}
	}
	var out struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("%s: its login service's answer is not understood", r.host)
	}
	if out.Token == "" {
		out.Token = out.AccessToken
	}
	if out.Token == "" {
		return "", &statusError{r.host, http.StatusUnauthorized}
	}
	return out.Token, nil
}

// nextPage is the path of a list's next page (Link: </v2/_catalog?last=x&n=1000>; rel="next"), on the
// same registry whatever host it names.
func nextPage(h http.Header) string {
	for _, l := range h.Values("Link") {
		for _, part := range strings.Split(l, ",") {
			if !strings.Contains(part, `rel="next"`) && !strings.Contains(part, "rel=next") {
				continue
			}
			from, to := strings.Index(part, "<"), strings.Index(part, ">")
			if from < 0 || to < from {
				continue
			}
			u, err := url.Parse(part[from+1 : to])
			if err != nil {
				continue
			}
			p := u.RequestURI()
			if !strings.HasPrefix(p, "/") {
				continue
			}
			return p
		}
	}
	return ""
}

// --- searching one ----------------------------------------------------------------------------------------

// found collects names, each once.
type found struct {
	list []FoundImage
	seen map[string]bool
	more bool
	// Nexus repositories docker does not reach at this address.
	elsewhere []string
}

func (f *found) add(im FoundImage) {
	if f.seen[im.Ref] {
		return
	}
	if len(f.list) >= maxFound {
		f.more = true
		return
	}
	f.seen[im.Ref] = true
	f.list = append(f.list, im)
}

// nameMatches: every word of the term is in the name.
func nameMatches(name, term string) bool {
	name = strings.ToLower(name)
	for _, w := range strings.Fields(strings.ToLower(term)) {
		if !strings.Contains(name, w) {
			return false
		}
	}
	return true
}

func (r *registry) search(ctx context.Context, term string) (Found, error) {
	out := Found{Registry: r.host, SignedIn: r.signedIn, Images: []FoundImage{}, Elsewhere: []string{}}
	// The registry's own address typed before the name (nexus:8082/team/app) is left out of it.
	term = strings.TrimPrefix(strings.TrimPrefix(term, r.host), "/")
	if err := r.connect(ctx); err != nil {
		return out, err
	}
	f := &found{seen: map[string]bool{}}
	listed, listErr := r.catalog(ctx, term, f)
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if st := statusOf(listErr); r.gave && (st == http.StatusUnauthorized || st == http.StatusForbidden) {
		// Refused at the door too, not only the list: it is the login that is not right. (Harbor's own
		// API would go on as for a visitor, and what the login may see would be missing unsaid.)
		if _, err := r.get(ctx, "/v2/", "", new(any)); statusOf(err) == http.StatusUnauthorized {
			return out, fmt.Errorf("%s no longer takes the login docker keeps for it: sign out of it and sign in again", r.host)
		}
	}
	if term != "" {
		r.v1Search(ctx, term, f)
	}
	if !listed {
		listed = r.harborList(ctx, term, f) || r.harborSearch(ctx, term, f) || r.nexusSearch(ctx, term, f)
	}
	if len(f.list) == 0 && term != "" {
		name, _ := splitRef(strings.ToLower(term))
		if repoPattern.MatchString(name) {
			if tags, err := r.tags(ctx, name); err == nil && len(tags) > 0 {
				f.add(FoundImage{Ref: r.host + "/" + name, Name: name})
			}
		}
	}
	if len(f.list) == 0 && !listed {
		// A registry that lists nothing is no failure: its images are found by their exact names.
		switch statusOf(listErr) {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		default:
			return out, listErr
		}
	}
	out.NoList = !listed
	out.More = f.more
	out.Elsewhere = append(out.Elsewhere, f.elsewhere...)
	out.Images = append(out.Images, f.list...)
	sortFound(out.Images, term)
	return out, nil
}

// sortFound puts the names whose last part is the term first, then those beginning with it.
func sortFound(list []FoundImage, term string) {
	term = strings.ToLower(term)
	rank := func(im FoundImage) int {
		last := strings.ToLower(im.Name[strings.LastIndex(im.Name, "/")+1:])
		switch {
		case last == term || strings.ToLower(im.Name) == term:
			return 0
		case term != "" && strings.HasPrefix(last, term):
			return 1
		}
		return 2
	}
	sort.SliceStable(list, func(i, j int) bool {
		if a, b := rank(list[i]), rank(list[j]); a != b {
			return a < b
		}
		return list[i].Name < list[j].Name
	})
}

// catalog goes through the registry's repositories. It tells whether the registry lists them.
func (r *registry) catalog(ctx context.Context, term string, f *found) (bool, error) {
	p := "/v2/_catalog?n=" + strconv.Itoa(catalogPage)
	for page := 0; p != ""; page++ {
		if page == catalogPages || f.more {
			f.more = true
			return true, nil
		}
		var out struct {
			Repositories []string `json:"repositories"`
		}
		h, err := r.get(ctx, p, "registry:catalog:*", &out)
		if err != nil {
			if page > 0 { // what was read is kept
				f.more = true
				return true, nil
			}
			return false, err
		}
		for _, name := range out.Repositories {
			if nameMatches(name, term) {
				f.add(FoundImage{Ref: r.host + "/" + name, Name: name})
			}
		}
		next := nextPage(h)
		if next == p {
			break
		}
		p = next
	}
	return true, nil
}

// v1Search is what docker search nexus:8082/term asks.
func (r *registry) v1Search(ctx context.Context, term string, f *found) bool {
	var out struct {
		Results []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Stars       int    `json:"star_count"`
			Official    bool   `json:"is_official"`
		} `json:"results"`
	}
	if _, err := r.get(ctx, "/v1/search?n=100&q="+url.QueryEscape(term), "v1", &out); err != nil {
		return false
	}
	for _, x := range out.Results {
		name := strings.TrimPrefix(x.Name, r.host+"/")
		if repoPattern.MatchString(name) {
			f.add(FoundImage{Ref: r.host + "/" + name, Name: name, Description: x.Description, Stars: x.Stars, Official: x.Official})
		}
	}
	return true
}

// harborList goes through the repositories Harbor lets the login see (without one: the public ones).
// Unlike its search it needs no term, and it has the projects a robot account is given.
func (r *registry) harborList(ctx context.Context, term string, f *found) bool {
	p := "/api/v2.0/repositories?page_size=100"
	// Its query language has signs of its own (, = [ ]): a word with others is looked for here alone.
	if w := strings.ToLower(firstWord(term)); harborWord.MatchString(w) {
		p += "&q=" + url.QueryEscape("name=~"+w)
	}
	for page := 0; p != ""; page++ {
		if page == catalogPages || f.more {
			f.more = true
			return true
		}
		var out []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		h, err := r.getBasic(ctx, p, &out)
		if err != nil {
			f.more = f.more || page > 0 // what was read is kept
			return page > 0
		}
		for _, x := range out {
			if repoPattern.MatchString(x.Name) && nameMatches(x.Name, term) {
				f.add(FoundImage{Ref: r.host + "/" + x.Name, Name: x.Name, Description: x.Description})
			}
		}
		next := nextPage(h)
		if next == p {
			break
		}
		p = next
	}
	return true
}

var harborWord = regexp.MustCompile(`^[a-z0-9._/\-]+$`)

// harborSearch is the search of an older Harbor, which does not list them: the public projects', and with a login those it may see.
func (r *registry) harborSearch(ctx context.Context, term string, f *found) bool {
	var out struct {
		Repository *[]struct {
			Name string `json:"repository_name"`
		} `json:"repository"`
	}
	if _, err := r.getBasic(ctx, "/api/v2.0/search?q="+url.QueryEscape(firstWord(term)), &out); err != nil || out.Repository == nil {
		return false
	}
	for _, x := range *out.Repository {
		if nameMatches(x.Name, term) {
			f.add(FoundImage{Ref: r.host + "/" + x.Name, Name: x.Name})
		}
	}
	return true
}

func firstWord(term string) string {
	if w := strings.Fields(term); len(w) > 0 {
		return w[0]
	}
	return ""
}

// nexusSearch is Nexus's REST search, on an address that serves Nexus itself. Its docker repositories
// may be reached there by their paths (nexus/repository-name/image) or be on ports of their own: a
// name is given only once docker can pull it from this address.
func (r *registry) nexusSearch(ctx context.Context, term string, f *found) bool {
	prefix := map[string]string{} // Nexus repository -> what comes before the image's name; "-": not here
	next := ""
	for page := 0; page < 10; page++ {
		q := url.Values{"format": {"docker"}}
		if w := firstWord(term); w != "" {
			q.Set("name", "*"+w+"*")
		}
		if next != "" {
			q.Set("continuationToken", next)
		}
		var out struct {
			Items *[]struct {
				Repository string `json:"repository"`
				Name       string `json:"name"`
			} `json:"items"`
			Next string `json:"continuationToken"`
		}
		if _, err := r.getBasic(ctx, "/service/rest/v1/search?"+q.Encode(), &out); err != nil || out.Items == nil {
			return page > 0
		}
		for _, x := range *out.Items {
			if !repoPattern.MatchString(x.Name) || !nameMatches(x.Name, term) {
				continue
			}
			pre, asked := prefix[x.Repository]
			if !asked {
				pre = "-"
				for _, p := range []string{x.Repository + "/", ""} {
					if tags, err := r.tags(ctx, p+x.Name); err == nil && len(tags) > 0 {
						pre = p
						break
					}
				}
				prefix[x.Repository] = pre
				if pre == "-" {
					f.elsewhere = append(f.elsewhere, x.Repository)
				}
			}
			if pre != "-" {
				f.add(FoundImage{Ref: r.host + "/" + pre + x.Name, Name: pre + x.Name, Description: x.Repository})
			}
		}
		if next = out.Next; next == "" {
			return true
		}
	}
	f.more = true
	return true
}

// getBasic is get for a product's own API: it takes the login as it is, and answers without one too.
func (r *registry) getBasic(ctx context.Context, p string, into any) (http.Header, error) {
	const scope = "basic"
	base, _ := url.Parse(r.base)
	if r.signedIn && r.login.Password != "" && r.secretsOK(base) {
		req := &http.Request{Header: http.Header{}}
		req.SetBasicAuth(r.login.Username, r.login.Password)
		r.mu.Lock()
		r.tokens[scope] = req.Header.Get("Authorization")
		r.mu.Unlock()
	}
	return r.get(ctx, p, scope, into)
}

// --- tags ---------------------------------------------------------------------------------------------------

// repoPattern is an image's name in a registry.
var repoPattern = regexp.MustCompile(`^[a-z0-9]+([._\-]+[a-z0-9]+)*(/[a-z0-9]+([._\-]+[a-z0-9]+)*)*$`)

// Tag is an image's tag; its size and date where the registry tells them (Docker Hub).
type Tag struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Updated string `json:"updated"`
}

type Tags struct {
	Tags []Tag `json:"tags"`
	More bool  `json:"more"`
}

const maxTags = 1000

// hubAPI is Docker Hub's own API. Replaced in tests.
var hubAPI = "https://hub.docker.com"

// ImageTags are the tags of an image (its name as docker pull takes it, without a tag).
func ImageTags(ctx context.Context, ref string) (Tags, error) {
	host := refRegistry(ref)
	name := ref
	if host != HubHost {
		name = ref[len(host)+1:]
	} else {
		name = strings.TrimPrefix(name, "docker.io/")
	}
	if !repoPattern.MatchString(name) {
		return Tags{}, CheckRef("?" + ref)
	}
	if IsDockerHub(host) {
		return hubTags(ctx, name)
	}
	r := newRegistry(ctx, host, false)
	names, err := r.tags(ctx, name)
	if err != nil {
		return Tags{}, err
	}
	sort.SliceStable(names, func(i, j int) bool { return newerTag(names[i], names[j]) })
	out := Tags{Tags: []Tag{}, More: len(names) > maxTags}
	for _, n := range names[:min(len(names), maxTags)] {
		out.Tags = append(out.Tags, Tag{Name: n})
	}
	return out, nil
}

func hubTags(ctx context.Context, name string) (Tags, error) {
	if !strings.Contains(name, "/") {
		name = "library/" + name
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hubAPI+"/v2/repositories/"+name+"/tags?page_size=100", nil)
	if err != nil {
		return Tags{}, err
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return Tags{}, fmt.Errorf("Docker Hub cannot be reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Tags{}, &statusError{"Docker Hub", resp.StatusCode}
	}
	var raw struct {
		Next    string `json:"next"`
		Results []struct {
			Name    string `json:"name"`
			Size    int64  `json:"full_size"`
			Updated string `json:"last_updated"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&raw); err != nil {
		return Tags{}, fmt.Errorf("Docker Hub: %w", err)
	}
	out := Tags{Tags: []Tag{}, More: raw.Next != ""}
	for _, t := range raw.Results {
		out.Tags = append(out.Tags, Tag{Name: t.Name, Size: t.Size, Updated: t.Updated})
	}
	return out, nil
}

// tags are all the tags the registry lists for a repository.
func (r *registry) tags(ctx context.Context, name string) ([]string, error) {
	var all []string
	p := "/v2/" + name + "/tags/list"
	for page := 0; p != "" && page < catalogPages; page++ {
		var out struct {
			Tags []string `json:"tags"`
		}
		h, err := r.get(ctx, p, "repository:"+name+":pull", &out)
		if err != nil {
			if page > 0 {
				break
			}
			if statusOf(err) == http.StatusNotFound {
				return nil, fmt.Errorf("%s has no image named %s", r.host, name)
			}
			return nil, err
		}
		all = append(all, out.Tags...)
		next := nextPage(h)
		if next == p {
			break
		}
		p = next
	}
	return all, nil
}

var digits = regexp.MustCompile(`\d+|\D+`)

// newerTag orders tags as a person looks for them: latest, then by their numbers downwards
// (1.10 before 1.9), names without a number last.
func newerTag(a, b string) bool {
	if a == "latest" || b == "latest" {
		return a == "latest" && b != "latest"
	}
	num := func(s string) bool { t := strings.TrimPrefix(s, "v"); return t != "" && t[0] >= '0' && t[0] <= '9' }
	if num(a) != num(b) {
		return num(a)
	}
	if !num(a) {
		return a < b
	}
	pa, pb := digits.FindAllString(strings.TrimPrefix(a, "v"), -1), digits.FindAllString(strings.TrimPrefix(b, "v"), -1)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil {
			if na != nb {
				return na > nb
			}
			continue
		}
		return pa[i] < pb[i]
	}
	return len(pa) < len(pb) // 1.27 before 1.27-alpine
}
