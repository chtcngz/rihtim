package stack

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/state"
)

// What the Traefik tab shows beyond the running Traefik's routers: the project's middlewares and
// what each does to a request, its certificates, the routers of Rıhtım's routes; and a request
// traced through them to the path a service gets.

// Middleware is one of the project's Traefik middlewares.
type Middleware struct {
	// With its provider: simple-chain@file.
	Name string `json:"name"`
	// stripPrefix, replacePathRegex, chain...
	Type   string         `json:"type"`
	Does   string         `json:"does"`
	Config map[string]any `json:"config"`
	// The dynamic configuration file it is in (a path of the workspace); the provider otherwise.
	Source string `json:"source"`
	// From the running Traefik: enabled, disabled or warning; the routers using it; its errors.
	Status string   `json:"status"`
	UsedBy []string `json:"usedBy"`
	Error  []string `json:"error"`
}

// Certificate is a certificate of the project's dynamic configuration.
type Certificate struct {
	// As the configuration names it (a path of the gateway's container), and the file of the
	// workspace it is mounted from.
	File       string   `json:"file"`
	Rel        string   `json:"rel"`
	Default    bool     `json:"default"` // a TLS store's default certificate
	Names      []string `json:"names"`
	Issuer     string   `json:"issuer"`
	SelfSigned bool     `json:"selfSigned"`
	NotAfter   string   `json:"notAfter"`
	DaysLeft   int      `json:"daysLeft"`
	Error      string   `json:"error"`
}

// RouteInfo is a route of Rıhtım with its router.
type RouteInfo struct {
	Service     string   `json:"service"`
	Route       string   `json:"route"`
	Strip       bool     `json:"strip"`
	EntryPoints []string `json:"entryPoints"`
	TLS         bool     `json:"tls"`
	Middlewares []string `json:"middlewares"`
	URL         string   `json:"url"`
}

// traefikFiles reads what the Traefik tab shows from the workspace, Traefik running or not.
func traefikFiles(c *config.Config, st state.State, info *TraefikInfo) {
	plan, err := generate.PlanTraefik(c)
	if err != nil {
		info.Warnings = append(info.Warnings, err.Error())
		return
	}
	info.Warnings = append(info.Warnings, generate.SharedRouteWarnings(c, st)...)
	owners := generate.RouteOwners(c, st)
	for _, s := range c.Services {
		if s.Route == "" || owners[s.Route] != s.Name {
			continue
		}
		r := RouteInfo{Service: s.Name, Route: s.Route, Strip: s.Strips() && s.Route != "/", EntryPoints: []string{plan.EntryPoint}, URL: generate.RouteURL(c, plan, s)}
		if rt := s.Router; rt != nil {
			if len(rt.EntryPoints) > 0 {
				r.EntryPoints = rt.EntryPoints
			}
			r.TLS, _, _ = rt.TLSSettings()
			r.Middlewares = rt.Middlewares
		}
		info.Routes = append(info.Routes, r)
	}
	carried, _ := generate.CarriedRouters(c, st)
	for _, s := range c.Services {
		if !carried[s.Name] {
			continue
		}
		r := RouteInfo{Service: s.Name, Route: s.Routers.Route, EntryPoints: s.Routers.EntryPoints, TLS: s.Routers.TLS, URL: generate.RoutersURL(c, plan, s.Routers)}
		info.Routes = append(info.Routes, r)
	}
	if plan.UserDynamic == "" {
		return
	}
	var files []string
	if fi, err := os.Stat(plan.UserDynamic); err == nil && fi.IsDir() {
		_ = filepath.Walk(plan.UserDynamic, func(p string, f os.FileInfo, err error) error {
			if err == nil && !f.IsDir() && (strings.HasSuffix(p, ".yml") || strings.HasSuffix(p, ".yaml")) {
				files = append(files, p)
			}
			return nil
		})
	} else {
		files = append(files, plan.UserDynamic)
	}
	sort.Strings(files)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var doc map[string]any
		if err := yaml.Unmarshal(data, &doc); err != nil {
			info.Warnings = append(info.Warnings, fmt.Sprintf("%s: %v", relOf(c.Root, f), err))
			continue
		}
		rel := relOf(c.Root, f)
		mws, _ := ci(ci(doc, "http"), "middlewares").(map[string]any)
		names := make([]string, 0, len(mws))
		for n := range mws {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			def, _ := mws[n].(map[string]any)
			for typ, conf := range def {
				m := Middleware{Name: n + "@file", Type: typ, Source: rel}
				m.Config, _ = conf.(map[string]any)
				m.Does = describeMiddleware(typ, m.Config)
				info.Middlewares = append(info.Middlewares, m)
				break
			}
		}
		tls, _ := ci(doc, "tls").(map[string]any)
		if certs, ok := ci(tls, "certificates").([]any); ok {
			for _, x := range certs {
				if m, ok := x.(map[string]any); ok {
					if file, _ := ci(m, "certFile").(string); file != "" {
						info.Certificates = append(info.Certificates, certificate(c, file, false))
					}
				}
			}
		}
		if stores, ok := ci(tls, "stores").(map[string]any); ok {
			for _, st := range stores {
				def, _ := ci(st, "defaultCertificate").(map[string]any)
				if file, _ := ci(def, "certFile").(string); file != "" {
					info.Certificates = append(info.Certificates, certificate(c, file, true))
				}
			}
		}
	}
}

// missingMiddlewares warns of a middleware a route or a chain uses that is defined nowhere: Traefik
// then turns the router off.
func missingMiddlewares(info *TraefikInfo) {
	known := map[string]bool{}
	for _, m := range info.Middlewares {
		known[m.Name] = true
	}
	seen := map[string]bool{}
	check := func(name, user string) {
		if strings.HasSuffix(name, "@docker") && !info.API {
			return // another container's: only the running Traefik knows
		}
		if !known[name] && !seen[name+user] {
			seen[name+user] = true
			info.Warnings = append(info.Warnings, i18n.F("%s uses the middleware %s, which is defined nowhere: Traefik turns off the routers using it", user, name))
		}
	}
	for _, r := range info.Routes {
		for _, m := range r.Middlewares {
			check(m, i18n.F("The route %s (%s)", r.Route, r.Service))
		}
	}
	for _, m := range info.Middlewares {
		if m.Type != "chain" && !strings.EqualFold(m.Type, "chain") {
			continue
		}
		for _, member := range chainMembers(m) {
			check(member, i18n.F("The chain %s", m.Name))
		}
	}
}

// chainMembers are a chain's middlewares by their full names: a name alone is the chain's provider's.
func chainMembers(m Middleware) []string {
	provider := ""
	if i := strings.LastIndex(m.Name, "@"); i >= 0 {
		provider = m.Name[i:]
	}
	var out []string
	list, _ := ci(m.Config, "middlewares").([]any)
	for _, x := range list {
		n := fmt.Sprint(x)
		if !strings.Contains(n, "@") {
			n += provider
		}
		out = append(out, n)
	}
	return out
}

func certificate(c *config.Config, file string, isDefault bool) Certificate {
	cert := Certificate{File: file, Default: isDefault}
	path := generate.HostPathOf(c, file)
	if path == "" {
		cert.Error = i18n.T("not mounted from the workspace (gateway.compose.volumes)")
		return cert
	}
	cert.Rel = relOf(c.Root, path)
	data, err := os.ReadFile(path)
	if err != nil {
		cert.Error = err.Error()
		return cert
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			cert.Error = i18n.T("no certificate in it (PEM)")
			return cert
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		x, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			cert.Error = err.Error()
			return cert
		}
		cert.Names = append(cert.Names, x.DNSNames...)
		for _, ip := range x.IPAddresses {
			cert.Names = append(cert.Names, ip.String())
		}
		if len(cert.Names) == 0 && x.Subject.CommonName != "" {
			cert.Names = []string{x.Subject.CommonName}
		}
		cert.Issuer = x.Issuer.CommonName
		if cert.Issuer == "" && len(x.Issuer.Organization) > 0 {
			cert.Issuer = x.Issuer.Organization[0]
		}
		cert.SelfSigned = x.Issuer.String() == x.Subject.String()
		cert.NotAfter = x.NotAfter.Format(time.RFC3339)
		cert.DaysLeft = int(time.Until(x.NotAfter).Hours() / 24)
		return cert
	}
}

// mergeAPIMiddlewares puts the running Traefik's word on the middlewares, and adds the ones of
// other providers (labels).
func mergeAPIMiddlewares(info *TraefikInfo, list []map[string]any) {
	index := map[string]int{}
	for i, m := range info.Middlewares {
		index[m.Name] = i
	}
	for _, x := range list {
		name, _ := x["name"].(string)
		typ, _ := x["type"].(string)
		// Traefik's own (the dashboard's) and Rıhtım's (a route's prefix strip): not the project's.
		if strings.HasSuffix(name, "@internal") || strings.HasPrefix(name, "rihtim-") {
			continue
		}
		i, ok := index[name]
		if !ok {
			m := Middleware{Name: name, Type: typ}
			m.Source, _ = x["provider"].(string)
			for k, v := range x {
				if strings.EqualFold(k, typ) {
					m.Type = k
					m.Config, _ = v.(map[string]any)
				}
			}
			m.Does = describeMiddleware(m.Type, m.Config)
			info.Middlewares = append(info.Middlewares, m)
			i = len(info.Middlewares) - 1
			index[name] = i
		}
		m := &info.Middlewares[i]
		m.Status, _ = x["status"].(string)
		m.UsedBy = stringList(x["usedBy"])
		m.Error = stringList(x["error"])
	}
}

func stringList(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

// ci reads a key of a mapping read from YAML, as Traefik does: case-insensitive.
func ci(v any, key string) any {
	m, _ := v.(map[string]any)
	for k, x := range m {
		if strings.EqualFold(k, key) {
			return x
		}
	}
	return nil
}

func strs(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []any:
		return stringList(t)
	}
	return nil
}

// describeMiddleware says in words what a middleware does to a request.
func describeMiddleware(typ string, conf map[string]any) string {
	str := func(k string) string {
		if v := ci(conf, k); v != nil {
			return fmt.Sprint(v)
		}
		return ""
	}
	permanent := ""
	if str("permanent") == "true" {
		permanent = i18n.T(" (permanent)")
	}
	switch strings.ToLower(typ) {
	case "stripprefix":
		return i18n.F("strips %s from the path", strings.Join(strs(ci(conf, "prefixes")), i18n.T(" or ")))
	case "stripprefixregex":
		return i18n.F("strips what matches %s from the path", strings.Join(strs(ci(conf, "regex")), i18n.T(" or ")))
	case "addprefix":
		return i18n.F("puts %s before the path", str("prefix"))
	case "replacepath":
		return i18n.F("the path becomes %s", str("path"))
	case "replacepathregex":
		return i18n.F("a path matching %s becomes %s", str("regex"), str("replacement"))
	case "redirectregex":
		return i18n.F("redirects a URL matching %s to %s", str("regex"), str("replacement")) + permanent
	case "redirectscheme":
		to := str("scheme")
		if p := str("port"); p != "" {
			to += i18n.F(", port %s", p)
		}
		return i18n.F("redirects to %s", to) + permanent
	case "chain":
		return strings.Join(strs(ci(conf, "middlewares")), " → ")
	case "headers":
		var parts []string
		if h, ok := ci(conf, "customRequestHeaders").(map[string]any); ok {
			for _, k := range sortedKeys(h) {
				parts = append(parts, fmt.Sprintf("%s: %v", k, h[k]))
			}
			return i18n.F("sets the request's %s", strings.Join(parts, ", "))
		}
		if h, ok := ci(conf, "customResponseHeaders").(map[string]any); ok {
			for _, k := range sortedKeys(h) {
				parts = append(parts, fmt.Sprintf("%s: %v", k, h[k]))
			}
			return i18n.F("sets the response's %s", strings.Join(parts, ", "))
		}
		return i18n.T("sets headers")
	case "ipwhitelist", "ipallowlist":
		return i18n.F("lets in only %s", strings.Join(strs(ci(conf, "sourceRange")), ", "))
	case "basicauth", "digestauth":
		return i18n.T("asks for a user name and password")
	case "forwardauth":
		return i18n.F("asks %s whether to let the request in", str("address"))
	case "ratelimit":
		return i18n.F("limits the rate (average %s)", str("average"))
	case "compress":
		return i18n.T("compresses responses")
	case "retry":
		return i18n.F("retries a failed request (%s times)", str("attempts"))
	case "buffering":
		return i18n.T("buffers requests")
	case "circuitbreaker":
		return i18n.F("stops sending when %s", str("expression"))
	}
	return typ
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// --- a request traced ----------------------------------------------------------------------------

type TraceStep struct {
	// The route, or a middleware.
	What string `json:"what"`
	Does string `json:"does"`
	// The path after it.
	Path string `json:"path"`
	// What it did: changed the path, nothing, ended the request (a redirect, a refusal), or a word
	// on it (a header set, an address checked).
	Effect string `json:"effect"` // changed, same, stop, note
	Note   string `json:"note"`
}

// Trace is what a request to the gateway goes through, and the path the service gets.
type Trace struct {
	URL     string      `json:"url"`
	Service string      `json:"service"`
	Route   string      `json:"route"`
	Steps   []TraceStep `json:"steps"`
	// What the service gets, unless a step ended the request; in its container and on the
	// developer's machine.
	Path      string `json:"path"`
	Ended     bool   `json:"ended"`
	Container string `json:"container"`
	Local     string `json:"local"`
	Error     string `json:"error"`
}

// Trace follows a request through a route of Rıhtım and its middlewares, as Traefik would: the
// path the service gets, or the redirect it ends in. Middlewares are read from the project's
// dynamic configuration (and the running Traefik, for the labels' own).
func (s *Stack) Trace(info TraefikInfo, raw string) (Trace, error) {
	c, st, err := s.Load()
	if err != nil {
		return Trace{}, err
	}
	owners := generate.RouteOwners(c, st)
	t := Trace{URL: raw}
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		if !strings.HasPrefix(raw, "/") {
			raw = "/" + raw
		}
		raw = "http://localhost" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Error = err.Error()
		return t, nil
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	var svc *config.Service
	for _, x := range c.Services {
		if x.Route == "" || owners[x.Route] != x.Name {
			continue
		}
		if (x.Route == "/" || path == x.Route || strings.HasPrefix(path, x.Route+"/")) && (svc == nil || len(x.Route) > len(svc.Route)) {
			svc = x
		}
	}
	if svc == nil {
		t.Error = i18n.F("No route of Rıhtım takes %s: a router of the labels or the files may (Routers in Traefik below).", path)
		return t, nil
	}
	t.Service, t.Route = svc.Name, svc.Route
	tls := false
	var mws []string
	if svc.Router != nil {
		tls, _, _ = svc.Router.TLSSettings()
		mws = svc.Router.Middlewares
	}
	if !strings.Contains(t.URL, "://") {
		u.Scheme = map[bool]string{true: "https", false: "http"}[tls]
	}
	t.Steps = append(t.Steps, TraceStep{What: i18n.F("route %s", svc.Route), Does: "PathPrefix(`" + svc.Route + "`) → " + svc.Name, Path: path, Effect: "same"})
	if svc.Strips() && svc.Route != "/" {
		next := ensureSlash(strings.TrimPrefix(path, svc.Route))
		t.Steps = append(t.Steps, TraceStep{What: i18n.F("strip %s", svc.Route), Does: i18n.T("the route's prefix strip"), Path: next, Effect: effectOf(path, next)})
		path = next
	}
	defs := map[string]Middleware{}
	for _, m := range info.Middlewares {
		defs[m.Name] = m
	}
	ended := false
	var run func(name string, depth int)
	run = func(name string, depth int) {
		if ended || depth > 8 {
			return
		}
		m, ok := defs[name]
		if !ok {
			t.Steps = append(t.Steps, TraceStep{What: name, Path: path, Effect: "stop", Note: i18n.T("defined nowhere: Traefik turns the router off (404)")})
			ended = true
			return
		}
		if strings.EqualFold(m.Type, "chain") {
			t.Steps = append(t.Steps, TraceStep{What: name, Does: m.Does, Path: path, Effect: "note", Note: i18n.T("a chain")})
			for _, member := range chainMembers(m) {
				run(member, depth+1)
			}
			return
		}
		step := TraceStep{What: name, Does: m.Does}
		u.Path = path
		path, step.Effect, step.Note = applyMiddleware(m, path, u)
		step.Path = path
		if step.Effect == "stop" {
			ended = true
		}
		t.Steps = append(t.Steps, step)
	}
	for _, m := range mws {
		run(m, 0)
	}
	t.Ended = ended
	if !ended {
		t.Path = path
		if u.RawQuery != "" {
			t.Path += "?" + u.RawQuery
		}
		t.Container = fmt.Sprintf("http://%s:%d%s", svc.Name, svc.Port, t.Path)
		if svc.LocalPort > 0 {
			t.Local = fmt.Sprintf("http://localhost:%d%s", svc.LocalPort, t.Path)
		}
	}
	return t, nil
}

func ensureSlash(p string) string {
	if !strings.HasPrefix(p, "/") {
		return "/" + p
	}
	return p
}

func effectOf(before, after string) string {
	if before == after {
		return "same"
	}
	return "changed"
}

// applyMiddleware does what Traefik's middleware does to the request's path (Go's regexp, as
// Traefik's): the new path, its effect, a word on it.
func applyMiddleware(m Middleware, path string, u *url.URL) (string, string, string) {
	conf := m.Config
	str := func(k string) string {
		if v := ci(conf, k); v != nil {
			return fmt.Sprint(v)
		}
		return ""
	}
	compile := func(expr string) (*regexp.Regexp, string) {
		re, err := regexp.Compile(expr)
		if err != nil {
			return nil, i18n.F("its regex does not compile: %v", err)
		}
		return re, ""
	}
	switch strings.ToLower(m.Type) {
	case "stripprefix":
		for _, p := range strs(ci(conf, "prefixes")) {
			if p != "" && strings.HasPrefix(path, p) {
				next := ensureSlash(strings.TrimPrefix(path, p))
				return next, "changed", ""
			}
		}
		return path, "same", i18n.T("no prefix of it matches")
	case "stripprefixregex":
		for _, expr := range strs(ci(conf, "regex")) {
			re, bad := compile(expr)
			if re == nil {
				return path, "note", bad
			}
			if loc := re.FindStringIndex(path); loc != nil && loc[0] == 0 {
				return ensureSlash(path[loc[1]:]), "changed", ""
			}
		}
		return path, "same", i18n.T("its regex does not match")
	case "addprefix":
		return str("prefix") + path, "changed", ""
	case "replacepath":
		return str("path"), effectOf(path, str("path")), ""
	case "replacepathregex":
		re, bad := compile(str("regex"))
		if re == nil {
			return path, "note", bad
		}
		if !re.MatchString(path) {
			return path, "same", i18n.T("its regex does not match")
		}
		next := re.ReplaceAllString(path, str("replacement"))
		return next, effectOf(path, next), ""
	case "redirectregex":
		re, bad := compile(str("regex"))
		if re == nil {
			return path, "note", bad
		}
		full := u.String()
		if !re.MatchString(full) {
			return path, "same", i18n.T("its regex does not match")
		}
		return path, "stop", i18n.F("redirects to %s", re.ReplaceAllString(full, str("replacement")))
	case "redirectscheme":
		// As Traefik: a redirect unless both the scheme and the port are already the target's (no
		// port given: the scheme's own, 443 for https).
		scheme := strings.ToLower(str("scheme"))
		if scheme == "" {
			scheme = "https"
		}
		defaults := map[string]string{"http": "80", "https": "443"}
		port := str("port")
		if port == "" || port == defaults[scheme] {
			port = ""
		}
		have := u.Port()
		if have == defaults[strings.ToLower(u.Scheme)] {
			have = ""
		}
		if strings.EqualFold(scheme, u.Scheme) && port == have {
			return path, "same", i18n.F("the request is %s already", scheme+"://"+u.Host)
		}
		to := scheme + "://" + u.Hostname()
		if port != "" {
			to += ":" + port
		}
		to += path
		if u.RawQuery != "" {
			to += "?" + u.RawQuery
		}
		note := i18n.F("redirects to %s", to)
		if strings.EqualFold(scheme, u.Scheme) {
			note += i18n.F(" (the port differs: give the middleware port: %s, or publish the entry point on %s)", have, map[bool]string{true: "443", false: "80"}[scheme == "https"])
		}
		return path, "stop", note
	case "ipwhitelist", "ipallowlist":
		return path, "note", i18n.F("lets in only %s: from your browser the request comes from Docker's own address, which may not be among them", strings.Join(strs(ci(conf, "sourceRange")), ", "))
	case "headers":
		return path, "note", m.Does
	case "basicauth", "digestauth", "forwardauth":
		return path, "note", m.Does
	}
	return path, "note", i18n.F("not followed here (%s)", m.Type)
}
