package spring

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The requests a service answers, as an OpenAPI document: its own (springdoc, springfox), else one made of
// its Actuator's list of mappings. datacc makes a collection of it.

// What opens the document the project turned off.
const (
	DocsKey     = "SPRINGDOC_APIDOCS_ENABLED"
	docsPageKey = "SPRINGDOC_SWAGGERUI_ENABLED" // it also names the document's groups
	foxKey      = "SPRINGFOX_DOCUMENTATION_ENABLED"
)

// Failed: the service has a document, and could not make it.
const Failed = "failed"

// DocsLogin is what the service asks for before it shows its document: a user's, or a token.
type DocsLogin struct {
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	Token    string `json:"token,omitempty"`
}

// Docs is what a service tells of its requests.
type Docs struct {
	State    string `json:"state"`
	Document string `json:"document"`
	Port     int    `json:"port"`   // the one that answers the requests
	Listed   bool   `json:"listed"` // made of the Actuator's list: paths and methods alone
	// Without a document: whether the Actuator lists the requests now.
	CanList bool   `json:"canList"`
	Reason  string `json:"reason"` // of Failed
	// It asks for a login, and refused the one given.
	Refused bool      `json:"refused"`
	Login   DocsLogin `json:"login"`
}

// DocsTarget is a service whose document is looked for.
type DocsTarget struct {
	Target
	// What its program has, where it can be read (a container's).
	Program *Program
	// What its files set, where there is no Program (in the IDE).
	Settings map[string]string
	Added    bool // springdoc was added to it, or its project names one
	List     bool // the Actuator's list will do
}

var (
	docsJar = regexp.MustCompile(`^springdoc-openapi-(starter-)?(webmvc|webflux)-(api|core|ui)-\d`)
	foxJar  = regexp.MustCompile(`^springfox-(swagger2|oas|boot-starter)-\d`)
)

// has: the service tells its requests by itself, if that is not turned off.
func (t DocsTarget) has() bool {
	return t.Added || t.Program != nil && slices.ContainsFunc(t.Program.Libs, func(f string) bool { return docsJar.MatchString(f) || foxJar.MatchString(f) })
}

// setting reads one of the service's, from its variables or its own files.
func (t DocsTarget) setting(key string) string {
	// Spring takes a name's "-" left out, and as "_" too.
	for _, name := range []string{variableOf(key), variableOf(strings.ReplaceAll(key, "-", "_"))} {
		if v, ok := t.Env[name]; ok {
			return strings.TrimSpace(v)
		}
	}
	settings := t.Settings
	if t.Program != nil {
		settings = t.Program.Settings
	}
	for k, v := range settings {
		if canonical(k) == canonical(key) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// context is the path all of the service's addresses start with.
func (t DocsTarget) context() string {
	for _, k := range []string{"server.servlet.context-path", "spring.webflux.base-path"} {
		if p := clean(t.setting(k), ""); p != "" {
			return p
		}
	}
	return ""
}

// ports are those its requests may be answered at, the likely ones first. The Actuator's own is none.
func (t DocsTarget) ports(listening []int) []int {
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	management := num(t.setting("management.server.port"))
	own := num(t.setting("server.port"))
	debug := debugPorts(t.Env)
	var out []int
	list := append([]int{own}, t.Ports...)
	if !t.Known {
		list = append(list, listening...)
	}
	for _, p := range list {
		if p > 0 && p < 65536 && !slices.Contains(out, p) && !slices.Contains(debug, p) && (p != management || p == own) && (len(listening) == 0 || slices.Contains(listening, p)) {
			out = append(out, p)
		}
	}
	return out
}

// DocsOpening is the environment that opens the document, or takes that back.
func DocsOpening(open bool) map[string]*string {
	out := map[string]*string{DocsKey: nil, docsPageKey: nil, foxKey: nil}
	if open {
		for k := range out {
			on := "true"
			out[k] = &on
		}
	}
	return out
}

// DocsValues are the variables that open everything Docs reads, for a service Rıhtım does not start.
func DocsValues() map[string]string { return map[string]string{DocsKey: "true"} }

// SetDocsLogin is the login the service's document is asked with from now on, until Rıhtım closes.
func (m *Manager) SetDocsLogin(key string, login DocsLogin) {
	s, _, done := m.service(context.Background(), key)
	defer done()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.docs = login
}

// Docs looks for the service's document, or tells what keeps it from being read. way is closed after it.
func (m *Manager) Docs(ctx context.Context, t DocsTarget, way Way) (Docs, error) {
	defer way.Close()
	s, ctx, done := m.service(ctx, t.Key)
	defer done()
	s.mu.Lock()
	login, user, pass := s.docs, s.user, s.pass
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	listening, err := way.Listening(ctx)
	if err != nil {
		return Docs{}, err
	}
	ports := t.ports(listening)
	_, here := way.(Machine)
	if len(ports) == 0 || !here && len(listening) == 0 {
		return Docs{State: Starting, Login: login}, nil
	}
	c := newClient(way, login.User, login.Password)
	c.token = login.Token
	defer c.http.CloseIdleConnections()
	d := c.docs(ctx, t, ports)
	if d.State == Login && (t.Program != nil || t.Added) {
		// A login asked for at any address tells nothing.
		if !t.has() {
			d.State = Missing
		} else if t.setting("springdoc.api-docs.enabled") == "false" {
			d.State = Closed
		}
	}
	if d.State == Missing {
		if login == (DocsLogin{}) {
			c.user, c.pass = user, pass
		}
		if text, ok := c.mappings(ctx, t, listening); ok {
			d.CanList = true
			if t.List {
				d = Docs{State: Ready, Document: text, Listed: true, Port: ports[0]}
			}
		}
	}
	d.Login = login
	d.Refused = d.State == Login && login != DocsLogin{}
	return d, ctx.Err()
}

// docs asks for the document at the service's ports.
func (c *client) docs(ctx context.Context, t DocsTarget, ports []int) Docs {
	out := Docs{State: Missing, Port: ports[0]}
	if t.has() {
		out.State = Closed
	}
	var bases []string
	for _, b := range []string{t.context(), ""} {
		if !slices.Contains(bases, b) {
			bases = append(bases, b)
		}
	}
	places := []string{clean(t.setting("springdoc.api-docs.path"), "/v3/api-docs"), "/v2/api-docs"}
	answered := false
	for _, port := range ports {
		for _, base := range bases {
			for _, p := range places {
				if ctx.Err() != nil {
					return out
				}
				d, heard := c.document(ctx, endpoint{port, base}, p)
				if !heard {
					break // not HTTP, or not there: its other addresses are no better
				}
				answered = true
				if d.State == Ready {
					return d
				}
				if d.State == Login || d.State == Failed && out.State != Login {
					out = d
				}
			}
		}
	}
	if t.setting("springdoc.use-management-port") == "true" && out.State != Ready {
		for _, e := range candidates(t.Target, nil) {
			if d, _ := c.document(ctx, e, "/openapi"); d.State == Ready || d.State == Login {
				d.Port = ports[0]
				return d
			}
		}
	}
	// Its web server comes up at the end of its start.
	if !answered && !t.Started.IsZero() && time.Since(t.Started) < bootTime {
		out.State = Starting
	}
	return out
}

// document reads one; heard: a web server answered.
func (c *client) document(ctx context.Context, e endpoint, at string) (d Docs, heard bool) {
	code, body, err := c.call(ctx, e, http.MethodGet, at, nil)
	if err != nil {
		return Docs{}, false
	}
	d.Port = e.port
	switch {
	case code == http.StatusOK:
		if text, ok := readDocument(body); ok {
			d.State, d.Document = Ready, text
		}
	case code == http.StatusUnauthorized, code == http.StatusForbidden, code == http.StatusFound, code == http.StatusSeeOther:
		d.State = Login
	case code >= 500:
		d.State, d.Reason = Failed, reasonIn(code, body)
	case code == http.StatusNotFound && at != "/v2/api-docs":
		// An older springdoc gives each of its groups alone.
		if text, ok := c.groups(ctx, e, at); ok {
			d.State, d.Document = Ready, text
		}
	}
	return d, true
}

// readDocument takes an OpenAPI document. A service with converters of its own writes it as base64 text.
func readDocument(body []byte) (string, bool) {
	var text string
	if json.Unmarshal(body, &text) == nil {
		raw, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			raw = []byte(text)
		}
		body = raw
	}
	var doc struct {
		OpenAPI, Swagger string
		Paths            map[string]json.RawMessage
	}
	if json.Unmarshal(body, &doc) != nil || doc.OpenAPI == "" && doc.Swagger == "" || doc.Paths == nil {
		return "", false
	}
	return string(bytes.TrimSpace(body)), true
}

func reasonIn(code int, body []byte) string {
	var e struct{ Message, Error string }
	_ = json.Unmarshal(body, &e)
	reason := strconv.Itoa(code)
	if e.Message == "" {
		e.Message = e.Error
	}
	if e.Message != "" {
		reason += ": " + e.Message
	}
	return reason[:min(len(reason), 500)]
}

const mostGroups = 20

// groups reads the documents of each group and puts them together.
func (c *client) groups(ctx context.Context, e endpoint, at string) (string, bool) {
	code, body, err := c.call(ctx, e, http.MethodGet, at+"/swagger-config", nil)
	var list struct{ URLs []struct{ URL string } }
	if err != nil || code != http.StatusOK || json.Unmarshal(body, &list) != nil {
		return "", false
	}
	var whole map[string]any
	for _, g := range list.URLs[:min(len(list.URLs), mostGroups)] {
		// Of this service alone, whatever it says.
		if !strings.HasPrefix(g.URL, "/") || strings.HasPrefix(g.URL, "//") {
			continue
		}
		code, body, err := c.call(ctx, endpoint{port: e.port}, http.MethodGet, g.URL, nil)
		if err != nil || code != http.StatusOK {
			continue
		}
		text, ok := readDocument(body)
		var doc map[string]any
		if !ok || json.Unmarshal([]byte(text), &doc) != nil {
			continue
		}
		if whole == nil {
			whole = doc
		} else {
			joinInto(whole, doc, 3)
		}
	}
	if whole == nil {
		return "", false
	}
	out, err := json.Marshal(whole)
	return string(out), err == nil
}

// joinInto adds what is not there yet, so deep: components, schemas, a schema's name.
func joinInto(to, from map[string]any, deep int) {
	for k, v := range from {
		was, ok := to[k]
		if !ok {
			to[k] = v
			continue
		}
		a, isMap := was.(map[string]any)
		if b, both := v.(map[string]any); isMap && both && deep > 1 {
			joinInto(a, b, deep-1)
		}
	}
}

// mappings reads the Actuator's list of the requests, as a document.
func (c *client) mappings(ctx context.Context, t DocsTarget, listening []int) (string, bool) {
	for _, e := range candidates(t.Target, listening) {
		code, body, err := c.call(ctx, e, http.MethodGet, "/mappings", nil)
		if err != nil || code != http.StatusOK {
			continue
		}
		if text, err := listed(body, t.context()); err == nil {
			return text, true
		}
	}
	return "", false
}

var (
	// {id:\d+}, {*rest}: a name alone is a parameter's there.
	pathPart = regexp.MustCompile(`\{\*?([\w-]+)(?::(?:[^{}]|\{[^{}]*\})*)?\}`)
	// ((GET && /orders) && Accept: …): a route written as a function.
	routed = regexp.MustCompile(`\b(GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS) && (/[^\s)]*)`)
	// What is not the developer's own.
	notOwn = regexp.MustCompile(`^(org\.springframework|org\.springdoc|springfox)\.`)
)

type mapping struct {
	Handler   string
	Predicate string
	Details   *struct {
		HandlerMethod   struct{ ClassName, Name string }
		HandlerFunction struct{ ClassName string }
		Conditions      struct {
			Methods  []string
			Patterns []string
			Consumes []struct {
				MediaType string
				Negated   bool
			}
			Params []struct {
				Name    string
				Value   any
				Negated bool
			}
		} `json:"requestMappingConditions"`
	}
}

// listed makes a document of the Actuator's answer: a folder for each controller, and no bodies.
func listed(body []byte, context string) (string, error) {
	var all struct {
		Contexts map[string]struct {
			Mappings struct {
				DispatcherServlets map[string][]mapping
				DispatcherHandlers map[string][]mapping
			}
		}
	}
	if err := json.Unmarshal(body, &all); err != nil {
		return "", err
	}
	if all.Contexts == nil {
		return "", errors.New("the service's Actuator has no list of addresses")
	}
	paths := map[string]map[string]any{}
	add := func(method, pattern, class, name string, consumes string, query []map[string]any) {
		if strings.Contains(pathPart.ReplaceAllString(pattern, "$1"), "*") || !strings.HasPrefix(pattern, "/") {
			return
		}
		params := slices.Clone(query)
		for _, m := range pathPart.FindAllStringSubmatch(pattern, -1) {
			params = append(params, map[string]any{"name": m[1], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
		}
		p := pathPart.ReplaceAllString(pattern, "{$1}")
		op := map[string]any{"tags": []string{simpleName(class)}, "responses": map[string]any{}}
		if name != "" {
			op["operationId"] = name
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if slices.Contains([]string{"POST", "PUT", "PATCH"}, method) {
			op["requestBody"] = map[string]any{"content": map[string]any{consumes: map[string]any{}}}
		}
		if paths[p] == nil {
			paths[p] = map[string]any{}
		}
		if _, ok := paths[p][strings.ToLower(method)]; !ok {
			paths[p][strings.ToLower(method)] = op
		}
	}
	for _, in := range all.Contexts {
		for _, servlets := range []map[string][]mapping{in.Mappings.DispatcherServlets, in.Mappings.DispatcherHandlers} {
			for _, list := range servlets {
				for _, m := range list {
					if m.Details == nil {
						continue
					}
					method := m.Details.HandlerMethod
					if f := m.Details.HandlerFunction.ClassName; f != "" && !notOwn.MatchString(f) {
						for _, r := range routed.FindAllStringSubmatch(m.Predicate, -1) {
							add(r[1], r[2], f, "", "application/json", nil)
						}
					}
					if method.ClassName == "" || notOwn.MatchString(method.ClassName) {
						continue
					}
					cond := m.Details.Conditions
					consumes := "application/json"
					for _, x := range cond.Consumes {
						if !x.Negated && x.MediaType != "" && !strings.Contains(x.MediaType, "*") {
							consumes = x.MediaType
							break
						}
					}
					var query []map[string]any
					for _, x := range cond.Params {
						if !x.Negated && x.Name != "" {
							q := map[string]any{"name": x.Name, "in": "query", "required": true, "schema": map[string]any{"type": "string"}}
							if x.Value != nil {
								q["example"] = x.Value
							}
							query = append(query, q)
						}
					}
					methods := cond.Methods
					if len(methods) == 0 {
						methods = []string{"GET"} // it answers them all
					}
					for _, pattern := range cond.Patterns {
						if pattern == "" {
							pattern = "/"
						}
						for _, v := range methods {
							add(v, pattern, method.ClassName, method.Name, consumes, query)
						}
					}
				}
			}
		}
	}
	doc := map[string]any{"openapi": "3.0.1", "info": map[string]any{"title": "", "version": ""}, "paths": paths}
	if context != "" {
		doc["servers"] = []map[string]any{{"url": context}}
	}
	out, err := json.Marshal(doc)
	return string(out), err
}

// simpleName is a class's without its package, and without what a proxy or a lambda adds.
func simpleName(class string) string {
	class, _, _ = strings.Cut(class, "$")
	return class[strings.LastIndex(class, ".")+1:]
}
