package docker

// Local domains: every running container that serves HTTP gets a name under .localhost
// (<service>.<project>.localhost for a compose service, <container>.localhost for each container),
// and a small proxy in the desktop app passes a request for that name on to the container. Browsers
// send every *.localhost name to this computer by themselves: nothing goes into /etc/hosts.

import (
	"cmp"
	"context"
	"crypto/tls"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// Domain is one name a container answers on, through the proxy.
type Domain struct {
	Host    string `json:"host"` // api.shop.localhost
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project,omitempty"`
	Service string `json:"service,omitempty"`
	Port    int    `json:"port"`   // the container's
	Target  string `json:"target"` // what the proxy dials: localhost:8080, or 172.18.0.3:80
	HTTPS   bool   `json:"https,omitempty"`
	// Reached at its address on Docker's network: the port is not published.
	Direct bool `json:"direct,omitempty"`
}

const (
	// LabelDomain names a container more: rihtim.domain=shop gives shop.localhost (a comma
	// separates more than one).
	LabelDomain = "rihtim.domain"
	// LabelDomainPort is the container's port its names lead to, when it has more than one.
	LabelDomainPort = "rihtim.domain.port"
)

// Ports that are not HTTP: a container with only these gets no name.
var notHTTP = map[int]bool{
	21: true, 22: true, 23: true, 25: true, 53: true, 110: true, 143: true, 389: true, 465: true,
	587: true, 636: true, 993: true, 995: true, 1433: true, 1521: true, 1883: true, 2181: true,
	2375: true, 2376: true, 3306: true, 4222: true, 4369: true, 5432: true, 5672: true, 6379: true,
	6380: true, 7687: true, 9042: true, 9092: true, 9093: true, 9300: true, 11211: true,
	25672: true, 26257: true, 27017: true, 28015: true,
}

// The ports a web app is usually on, the likeliest first; any other comes after them, the lowest first.
var httpPorts = []int{80, 8080, 3000, 8000, 5000, 4000, 5173, 4200, 8888, 9000, 8081, 3001, 8443, 443}

// DomainTable gives the running containers' names. hostAddr is where the engine's published ports
// are reached (localhost, or a remote engine's host), local whether that engine is this computer's, its
// WSL included; direct says that the containers' own addresses
// are reached from here too, as on Linux with the engine on this machine's kernel: then a port that is
// not published gets a name as well. The list is sorted as Containers sorts it; a name two containers
// would get goes to the first (a name a label asks for comes before the ones given by themselves).
func DomainTable(cs []Container, hostAddr string, local, direct bool) []Domain {
	type route struct {
		c      *Container
		port   int
		target string
		direct bool
	}
	var routes []route
	for i := range cs {
		c := &cs[i]
		if !strings.EqualFold(c.State, "running") {
			continue
		}
		port, target, viaIP := domainTarget(*c, hostAddr, local, direct)
		if target == "" {
			continue
		}
		routes = append(routes, route{c, port, target, viaIP})
	}

	var out []Domain
	taken := map[string]bool{}
	add := func(r route, host string) {
		if host == "" || taken[host] {
			return
		}
		taken[host] = true
		out = append(out, Domain{
			Host: host, ID: r.c.ID, Name: r.c.Name, Project: r.c.Project, Service: r.c.Service,
			Port: r.port, Target: r.target, HTTPS: r.port == 443 || r.port == 8443, Direct: r.direct,
		})
	}
	// Asked for by a label first, then a compose service's (its first replica's), then each container's own.
	for _, r := range routes {
		for _, n := range strings.Split(r.c.Labels[LabelDomain], ",") {
			add(r, domainName(strings.TrimSuffix(strings.TrimSpace(n), ".localhost")))
		}
	}
	for _, r := range routes {
		if r.c.Service != "" && r.c.Project != "" {
			add(r, domainName(r.c.Service+"."+r.c.Project))
		}
	}
	for _, r := range routes {
		add(r, domainName(r.c.Name))
	}
	// A container's names together, the label's and the service's before its own.
	order := map[string]int{}
	for i, r := range routes {
		order[r.c.ID] = i
	}
	slices.SortStableFunc(out, func(a, b Domain) int { return cmp.Compare(order[a.ID], order[b.ID]) })
	return out
}

// domainTarget picks the container's port its names lead to and how the proxy reaches it: its
// published port, or (direct) its own address. No target: nothing of it can be reached.
func domainTarget(c Container, hostAddr string, local, direct bool) (port int, target string, viaIP bool) {
	reach := map[int]string{} // container port → what to dial
	var ports []int
	consider := func(p int) {
		if p > 0 && !slices.Contains(ports, p) {
			ports = append(ports, p)
		}
	}
	for _, p := range c.Ports {
		if p.Protocol != "" && p.Protocol != "tcp" {
			continue
		}
		consider(p.Private)
		if p.Public <= 0 || reach[p.Private] != "" {
			continue
		}
		if t := publishedTarget(p, hostAddr, local); t != "" {
			reach[p.Private] = t
		}
	}
	asked, _ := strconv.Atoi(strings.TrimSpace(c.Labels[LabelDomainPort]))
	consider(asked)
	ip := ""
	if direct && len(c.IPs) > 0 {
		ip = c.IPs[0]
	}
	dial := func(p int) (string, bool) {
		if t := reach[p]; t != "" {
			return t, false
		}
		if ip != "" {
			return net.JoinHostPort(ip, strconv.Itoa(p)), true
		}
		return "", false
	}
	if asked > 0 && asked < 65536 {
		t, viaIP := dial(asked)
		return asked, t, viaIP
	}
	slices.SortFunc(ports, func(a, b int) int { return cmp.Or(cmp.Compare(httpRank(a), httpRank(b)), cmp.Compare(a, b)) })
	for _, p := range ports {
		if notHTTP[p] {
			continue
		}
		if t, viaIP := dial(p); t != "" {
			return p, t, viaIP
		}
	}
	return 0, "", false
}

func httpRank(p int) int {
	if i := slices.Index(httpPorts, p); i >= 0 {
		return i
	}
	return len(httpPorts)
}

// publishedTarget is where a published port is dialled from here: the engine's host for a port
// published on every address, the address itself for one published on a single address of this
// machine. A port published only on a remote engine's loopback cannot be reached; one on the loopback of
// this computer's engine can, whatever address the engine itself is at (tcp://127.0.0.1, WSL's own).
func publishedTarget(p Port, hostAddr string, local bool) string {
	public := strconv.Itoa(p.Public)
	switch h := p.Host; {
	case h == "" || h == "0.0.0.0" || h == "::":
		return net.JoinHostPort(hostAddr, public)
	case !local && net.ParseIP(h) != nil && net.ParseIP(h).IsLoopback():
		return ""
	default:
		return net.JoinHostPort(h, public)
	}
}

// domainName makes a name under .localhost of a container's, a service's or a label's: lower case,
// what a host name cannot hold made a hyphen, each part at most 63 characters. "" when nothing is left.
func domainName(s string) string {
	var parts []string
	for _, part := range strings.Split(strings.ToLower(s), ".") {
		var b strings.Builder
		for _, r := range part {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
		p := strings.Trim(b.String(), "-")
		if len(p) > 63 {
			p = strings.TrimRight(p[:63], "-")
		}
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ".") + ".localhost"
}

// --- the proxy -------------------------------------------------------------------------------------

// DomainProxy serves the names: a request for one goes on to its container, the Host header as the
// browser sent it (as Traefik does). Any other name is refused, so a web page that points a name of
// its own at 127.0.0.1 reaches nothing through it.
type DomainProxy struct {
	Table func() []Domain
	// Fresh, when there is one, reads the containers again for a name not in Table: a container
	// started a moment ago is not in it yet.
	Fresh func(ctx context.Context) []Domain
	// The port it listens on, for the links on its own pages.
	Port int

	transport http.RoundTripper

	// The last Fresh read, shared: names nobody serves (a typo, a browser's guesses) would each read
	// every container otherwise. One read at a time, and none within freshReuse of the last.
	freshMu    sync.Mutex
	freshAt    time.Time
	freshTable []Domain
}

// freshReuse: how long one Fresh read answers for every name not in Table.
const freshReuse = time.Second

func NewDomainProxy(table func() []Domain, port int) *DomainProxy {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	// A container's https port has a certificate of its own making, for development.
	t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec
	t.ResponseHeaderTimeout = 0
	// Every request of an app goes to one or two targets: keep enough idle connections to them that
	// a page's many requests reuse them, instead of a new connection each (2 by default).
	t.MaxIdleConns = 256
	t.MaxIdleConnsPerHost = 64
	return &DomainProxy{Table: table, Port: port, transport: t}
}

func (p *DomainProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := strings.TrimSuffix(strings.ToLower(r.Host), ".")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(host, ".")
	table := p.Table()
	switch {
	case host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "[::1]":
		p.page(w, http.StatusOK, i18n.T("Local domains"), "", table)
		return
	case !strings.HasSuffix(host, ".localhost"):
		http.Error(w, i18n.T("Rıhtım's local domains answer only names under .localhost"), http.StatusMisdirectedRequest)
		return
	}
	find := func() int { return slices.IndexFunc(table, func(d Domain) bool { return d.Host == host }) }
	i := find()
	if i < 0 && p.Fresh != nil {
		table = p.fresh(r.Context())
		i = find()
	}
	if i < 0 {
		p.page(w, http.StatusNotFound, i18n.F("%s is not a running container", host),
			i18n.T("No running container has this name: it starts in a few seconds, or it serves no HTTP port that can be reached from here."), table)
		return
	}
	d := table[i]
	scheme := "http"
	if d.HTTPS {
		scheme = "https"
	}
	to := &url.URL{Scheme: scheme, Host: d.Target}
	rp := &httputil.ReverseProxy{
		Transport: p.transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(to)
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			how := i18n.F("its port %d, published as %s", d.Port, d.Target)
			if d.Direct {
				how = i18n.F("its port %d at its address %s", d.Port, d.Target)
			}
			p.page(w, http.StatusBadGateway, i18n.F("%s: %s did not answer", d.Host, d.Name),
				i18n.F("Rıhtım passed the request on to %s, and it did not answer (%v). The app in it may still be starting, or listen on another port: the label %s=<port> picks one.", how, err, LabelDomainPort), nil)
		},
	}
	rp.ServeHTTP(w, r)
}

// fresh is Fresh, read at most once per freshReuse whatever the number of requests asking.
func (p *DomainProxy) fresh(ctx context.Context) []Domain {
	p.freshMu.Lock()
	defer p.freshMu.Unlock()
	if !p.freshAt.IsZero() && time.Since(p.freshAt) < freshReuse {
		return p.freshTable
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	p.freshTable, p.freshAt = p.Fresh(ctx), time.Now()
	return p.freshTable
}

// page is the proxy's own answer: what went wrong, and the names there are.
func (p *DomainProxy) page(w http.ResponseWriter, code int, title, text string, table []Domain) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	var b strings.Builder
	fmt.Fprintf(&b, `<!doctype html><meta charset="utf-8"><title>%s</title>
<style>body{font:14px/1.5 system-ui,sans-serif;margin:40px auto;max-width:760px;padding:0 20px;color:#1f2328}
h1{font-size:20px}p{color:#57606a}table{border-collapse:collapse;width:100%%}td{padding:6px 10px;border-top:1px solid #d8dee4}
a{color:#0969da;text-decoration:none}a:hover{text-decoration:underline}.dim{color:#8c959f;font-family:monospace}</style>
<h1>%s</h1>`, html.EscapeString(title), html.EscapeString(title))
	if text != "" {
		fmt.Fprintf(&b, "<p>%s</p>", html.EscapeString(text))
	}
	if table != nil {
		if len(table) == 0 {
			b.WriteString("<p>" + html.EscapeString(i18n.T("No running container has a name yet: one that publishes a port serving HTTP gets one.")) + "</p>")
		} else {
			b.WriteString("<p>" + html.EscapeString(i18n.T("Running containers, by name:")) + "</p><table>")
			for _, d := range table {
				u := DomainURL(d.Host, p.Port)
				fmt.Fprintf(&b, `<tr><td><a href="%s">%s</a></td><td>%s</td><td class="dim">%d → %s</td></tr>`,
					html.EscapeString(u), html.EscapeString(d.Host), html.EscapeString(d.Name), d.Port, html.EscapeString(d.Target))
			}
			b.WriteString("</table>")
		}
	}
	b.WriteString(`<p class="dim">Rıhtım · local domains</p>`)
	_, _ = w.Write([]byte(b.String()))
}

// DomainURL is the link to a name, the proxy listening on port.
func DomainURL(host string, port int) string {
	if port == 80 || port == 0 {
		return "http://" + host + "/"
	}
	return "http://" + host + ":" + strconv.Itoa(port) + "/"
}
