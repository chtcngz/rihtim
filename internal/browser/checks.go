package browser

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Answer is what the service answers at an address.
type Answer struct {
	Status int
	Header http.Header
	Body   []byte
}

// Check is one thing about how the page was built or is served, looked at from outside.
type Check struct {
	// env: a variable of the container the page was not built with; address: an address of the
	// developer's own computer in its scripts; deep: an address inside the page is not found when it is
	// reloaded; compress: scripts are sent as they are; cache: files that never change are asked for
	// again; stale: the page itself is kept, so a new version is not seen.
	Kind   string   `json:"kind"`
	OK     bool     `json:"ok"`
	Names  []string `json:"names"`  // env: the variables; address: the addresses; else the files or addresses it was seen at
	Places []Place  `json:"places"` // address: where in the source
	Size   int      `json:"size"`   // compress: all the scripts' bytes,
	Small  int      `json:"small"`  // and compressed
	Nginx  bool     `json:"nginx"`  // the server's settings can be named
}

type Checks struct {
	Dev     bool    `json:"dev"`     // a dev server: nothing was built, nothing is checked
	Scripts int     `json:"scripts"` // how many were read
	List    []Check `json:"list"`
	Parts   []Part  `json:"parts"` // what the scripts with a source map are made of, the largest first
}

// Checked is the page to look at.
type Checked struct {
	Page      string // its path at the gateway, "/shop/"
	Framework string
	Env       map[string]string // the container's
	Own       string            // the gateway's own host and port, "localhost:8080"
	Get       func(ctx context.Context, path string, header http.Header) (Answer, error)
	// Outside asks through the gateway, which may compress what the service does not. nil: it cannot.
	Outside func(ctx context.Context, path string, header http.Header) (Answer, error)

	maps map[string]*sourceMap // by script, once read
}

const (
	maxCheckedScripts = 60
	maxCheckedBytes   = 48 << 20
	worthCompressing  = 50 << 10
)

var (
	scriptTag = regexp.MustCompile(`(?i)<(?:script|link)\b[^>]*?\b(?:src|href)=["']?([^"'\s>]+\.m?js)(?:\?[^"'\s>]*)?["'\s>]`)
	chunkName = regexp.MustCompile("[\"'`](?:[\\w./-]*/)?([\\w.-]+\\.js)[\"'`]")
	devPage   = regexp.MustCompile(`/@vite/client|/@react-refresh|/_next/static/development/|/_nuxt/@vite/`)
	builtEnv  = regexp.MustCompile(`^(VITE_|REACT_APP_|NEXT_PUBLIC_|VUE_APP_|GATSBY_)`)
	// With a port: libraries carry a bare http://localhost for their own use.
	ownAddress = regexp.MustCompile("(?:https?|wss?)://(?:localhost|127\\.0\\.0\\.1|\\[::1\\]):\\d+(?:/[\\w./-]*)?")
	// A build puts a file's hash in its name, so the file at an address never changes.
	hashed = regexp.MustCompile(`[-.]([A-Za-z0-9_-]{8}|[0-9a-f]{8,20})\.(?:chunk\.)?m?js$`)
	maxAge = regexp.MustCompile(`(?:^|[\s,])max-age=(\d+)`)
)

// These answer an address by themselves: one that is not there is not found, as it should be.
var routed404 = []string{"Next.js", "Nuxt", "SvelteKit", "Astro", "Gatsby"}

// Look reads the page and its scripts, and tells what is wrong with how it was built and is served.
func Look(ctx context.Context, c Checked) (Checks, error) {
	page, err := c.Get(ctx, c.Page, http.Header{"Accept": {"text/html"}})
	if err != nil {
		return Checks{}, err
	}
	out := Checks{List: []Check{}, Parts: []Part{}}
	if page.Status != http.StatusOK {
		return out, &StatusError{page.Status}
	}
	if devPage.Match(page.Body) {
		out.Dev = true
		return out, nil
	}
	scripts, names := c.scripts(ctx, page.Body)
	out.Scripts = len(names)
	add := func(x Check) {
		if x.Names == nil {
			x.Names = []string{}
		}
		if x.Places == nil {
			x.Places = []Place{}
		}
		x.Nginx = strings.HasPrefix(strings.ToLower(page.Header.Get("Server")), "nginx")
		out.List = append(out.List, x)
	}
	if len(names) > 0 {
		c.maps = map[string]*sourceMap{}
		sizes := map[string]int{}
		for _, n := range names {
			if m := c.mapOf(ctx, n); m != nil {
				for part, size := range m.parts(scripts[n].Body) {
					sizes[part] += size
				}
			}
		}
		out.Parts = largest(sizes)
		if x, ok := c.env(scripts); ok {
			add(x)
		}
		add(c.addresses(ctx, scripts, names))
		if x, ok := c.deep(ctx, scripts); ok {
			add(x)
		}
		if x, ok := c.compressed(ctx, scripts, names); ok {
			add(x)
		}
		if x, ok := cached(scripts, names); ok {
			add(x)
		}
	}
	add(Check{Kind: "stale", OK: !keeps(page.Header, 60), Names: []string{c.Page}})
	return out, ctx.Err()
}

// StatusError is the service's answer to its own page.
type StatusError struct{ Status int }

func (e *StatusError) Error() string { return "the page answers " + strconv.Itoa(e.Status) }

// scripts are the page's own, and those they load later, by their paths.
func (c Checked) scripts(ctx context.Context, page []byte) (map[string]Answer, []string) {
	got, names, size := map[string]Answer{}, []string{}, 0
	var todo []string
	seen := map[string]bool{}
	want := func(p string) {
		if !seen[p] {
			seen[p] = true
			todo = append(todo, p)
		}
	}
	for _, m := range scriptTag.FindAllSubmatch(page, -1) {
		p := string(m[1])
		if strings.Contains(p, "//") {
			continue // another server's
		}
		if !strings.HasPrefix(p, "/") {
			p = path.Join(path.Dir(c.Page+"x"), p)
		}
		want(p)
	}
	for tries := 0; len(todo) > 0 && len(names) < maxCheckedScripts && tries < 2*maxCheckedScripts && size < maxCheckedBytes; tries++ {
		p := todo[0]
		todo = todo[1:]
		a, err := c.Get(ctx, p, nil)
		// A server with a page for every address gives it for a script that is not there.
		if err != nil || a.Status != http.StatusOK || strings.Contains(a.Header.Get("Content-Type"), "html") {
			continue
		}
		got[p] = a
		names = append(names, p)
		size += len(a.Body)
		for _, m := range chunkName.FindAllSubmatch(a.Body, -1) {
			if hashed.Match(m[1]) {
				want(path.Join(path.Dir(p), string(m[1])))
			}
		}
	}
	return got, names
}

// env tells the variables of the container whose value is not in the scripts. Values too short to be
// told from other text are left out.
func (c Checked) env(scripts map[string]Answer) (Check, bool) {
	x, some := Check{Kind: "env", OK: true}, false
	for name, value := range c.Env {
		value = strings.TrimSuffix(value, "/")
		if !builtEnv.MatchString(name) || len(value) < 6 {
			continue
		}
		some = true
		found := false
		for _, a := range scripts {
			found = found || bytes.Contains(a.Body, []byte(value))
		}
		if !found {
			x.OK = false
			x.Names = append(x.Names, name)
		}
	}
	slices.Sort(x.Names)
	return x, some
}

func (c Checked) addresses(ctx context.Context, scripts map[string]Answer, names []string) Check {
	x := Check{Kind: "address", OK: true}
	for _, name := range names {
		body := scripts[name].Body
		var m *sourceMap
		read := false
		for _, at := range ownAddress.FindAllIndex(body, 100) {
			found := string(body[at[0]:at[1]])
			if _, rest, _ := strings.Cut(found, "://"); c.Own != "" && (rest == c.Own || strings.HasPrefix(rest, c.Own+"/")) {
				continue // the gateway: it works here, and the same page goes nowhere else
			}
			if !read {
				read = true
				m = c.mapOf(ctx, name)
			}
			if m != nil {
				before := body[:at[0]]
				line := bytes.Count(before, []byte("\n"))
				if place, ok := m.find(line, columns(before[bytes.LastIndexByte(before, '\n')+1:])); ok {
					if !place.Own {
						continue
					}
					if len(x.Places) < 5 && !slices.Contains(x.Places, place) {
						x.Places = append(x.Places, place)
					}
				}
			}
			x.OK = false
			if len(x.Names) < 5 && !slices.Contains(x.Names, found) {
				x.Names = append(x.Names, found)
			}
		}
	}
	return x
}

func (c Checked) mapOf(ctx context.Context, script string) *sourceMap {
	m, known := c.maps[script]
	if !known {
		m, _ = mapOf(script, func(p string) ([]byte, error) {
			a, err := c.Get(ctx, p, nil)
			if err == nil && a.Status != http.StatusOK {
				err = &StatusError{a.Status}
			}
			return a.Body, err
		})
		c.maps[script] = m
	}
	return m
}

// columns counts as JavaScript does, in UTF-16.
func columns(b []byte) (n int) {
	for _, r := range string(b) {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}

// deep asks for an address only the page's own router knows.
func (c Checked) deep(ctx context.Context, scripts map[string]Answer) (Check, bool) {
	router := false
	for _, a := range scripts {
		router = router || bytes.Contains(a.Body, []byte(".pushState("))
	}
	if !router || slices.Contains(routed404, c.Framework) {
		return Check{}, false
	}
	at := strings.TrimSuffix(c.Page, "/") + "/rihtim-check/1"
	a, err := c.Get(ctx, at, http.Header{"Accept": {"text/html"}})
	if err != nil {
		return Check{}, false
	}
	return Check{Kind: "deep", OK: a.Status == http.StatusOK, Names: []string{at}}, true
}

func (c Checked) compressed(ctx context.Context, scripts map[string]Answer, names []string) (Check, bool) {
	x, biggest := Check{Kind: "compress", OK: true}, names[0]
	for _, n := range names {
		x.Size += len(scripts[n].Body)
		if len(scripts[n].Body) > len(scripts[biggest].Body) {
			biggest = n
		}
	}
	if x.Size < worthCompressing {
		return x, false
	}
	accept := http.Header{"Accept-Encoding": {"gzip, br"}}
	for _, ask := range []func(context.Context, string, http.Header) (Answer, error){c.Get, c.Outside} {
		if ask == nil {
			continue
		}
		if a, err := ask(ctx, biggest, accept); err == nil && a.Status == http.StatusOK && a.Header.Get("Content-Encoding") != "" {
			return x, true
		}
	}
	x.OK, x.Names = false, []string{biggest}
	var small counter
	z := gzip.NewWriter(&small)
	for _, n := range names {
		_, _ = z.Write(scripts[n].Body)
	}
	_ = z.Close()
	x.Small = int(small)
	return x, true
}

type counter int

func (c *counter) Write(p []byte) (int, error) { *c += counter(len(p)); return len(p), nil }

func cached(scripts map[string]Answer, names []string) (Check, bool) {
	x, some := Check{Kind: "cache", OK: true}, false
	for _, n := range names {
		if !hashed.MatchString(n) {
			continue
		}
		some = true
		if !keeps(scripts[n].Header, 24*60*60) {
			x.OK = false
			if len(x.Names) < 3 {
				x.Names = append(x.Names, n)
			}
		}
	}
	return x, some
}

// keeps tells whether a browser uses its copy for that many seconds without asking.
func keeps(h http.Header, seconds int) bool {
	v := strings.ToLower(strings.Join(h.Values("Cache-Control"), ","))
	if strings.Contains(v, "no-cache") || strings.Contains(v, "no-store") {
		return false
	}
	m := maxAge.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	n, err := strconv.Atoi(m[1])
	return err != nil || n >= seconds
}
