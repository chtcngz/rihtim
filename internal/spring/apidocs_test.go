package spring

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const shopDoc = `{"openapi":"3.1.0","info":{"title":"Shop"},"servers":[{"url":"http://localhost:8080"}],"paths":{"/orders":{"get":{"tags":["order-controller"]}}}}`

// docsApp answers as a service does, its addresses by path.
func docsApp(t *testing.T, gives map[string]string, pass string) *httptest.Server {
	return serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, got, _ := r.BasicAuth(); pass != "" && got != pass && r.Header.Get("Authorization") != "Bearer "+pass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, ok := gives[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if text, failed := strings.CutPrefix(body, "500 "); failed {
			w.WriteHeader(http.StatusInternalServerError)
			body = text
		}
		fmt.Fprint(w, body)
	}))
}

func TestDocs(t *testing.T) {
	withDocs := &Program{Libs: []string{"spring-webmvc-6.2.1.jar", "springdoc-openapi-starter-webmvc-ui-2.8.14.jar"}}
	without := &Program{Libs: []string{"spring-webmvc-6.2.1.jar", "springdoc-notes-1.jar"}}
	off := &Program{Libs: withDocs.Libs, Settings: map[string]string{"springdoc.apiDocs.enabled": "false"}}
	mappings := `{"contexts":{"shop":{"mappings":{"dispatcherServlets":{"dispatcherServlet":[{"details":{"handlerMethod":{"className":"a.OrderController","name":"all"},"requestMappingConditions":{"methods":["GET"],"patterns":["/orders"]}}}]}}}}}`
	cases := []struct {
		name    string
		gives   map[string]string
		pass    string
		login   DocsLogin
		program *Program
		env     map[string]string
		added   bool
		list    bool
		state   string
		has     string // in the document, or the reason
		canList bool
		listed  bool
		refused bool
	}{
		{name: "open", gives: map[string]string{"/v3/api-docs": shopDoc}, program: withDocs, state: Ready, has: "order-controller"},
		{name: "under a context path", gives: map[string]string{"/shop/v3/api-docs": shopDoc}, program: withDocs, env: map[string]string{"SERVER_SERVLET_CONTEXT_PATH": "/shop"}, state: Ready, has: "order-controller"},
		{name: "a path of its own", gives: map[string]string{"/api-docs": shopDoc}, program: &Program{Libs: withDocs.Libs, Settings: map[string]string{"springdoc.api-docs.path": "/api-docs"}}, state: Ready},
		{name: "springfox", gives: map[string]string{"/v2/api-docs": `{"swagger":"2.0","paths":{}}`}, program: &Program{Libs: []string{"springfox-swagger2-2.9.2.jar"}}, state: Ready},
		{name: "written as base64", gives: map[string]string{"/v3/api-docs": `"` + base64.StdEncoding.EncodeToString([]byte(shopDoc)) + `"`}, program: withDocs, state: Ready, has: "order-controller"},
		{name: "groups alone", gives: map[string]string{
			"/v3/api-docs/swagger-config": `{"urls":[{"url":"/v3/api-docs/a"},{"url":"/v3/api-docs/b"},{"url":"http://elsewhere/x"}]}`,
			"/v3/api-docs/a":              `{"openapi":"3.0.1","paths":{"/a":{"get":{}}},"components":{"schemas":{"A":{"type":"object"}}}}`,
			"/v3/api-docs/b":              `{"openapi":"3.0.1","paths":{"/b":{"get":{}}},"components":{"schemas":{"B":{"type":"object"}}}}`,
		}, program: withDocs, state: Ready, has: `"B":{"type":"object"}`},
		{name: "a page for every address", gives: map[string]string{"/v3/api-docs": "<html>"}, program: withDocs, state: Closed},
		{name: "closed", program: withDocs, state: Closed},
		{name: "closed behind a login", pass: "p", program: off, state: Closed},
		{name: "asks for a login", pass: "p", gives: map[string]string{"/v3/api-docs": shopDoc}, program: withDocs, state: Login},
		{name: "refuses it", pass: "p", login: DocsLogin{User: "u", Password: "x"}, program: withDocs, state: Login, refused: true},
		{name: "let in", pass: "p", login: DocsLogin{User: "u", Password: "p"}, gives: map[string]string{"/v3/api-docs": shopDoc}, program: withDocs, state: Ready},
		{name: "let in by a token", pass: "p", login: DocsLogin{Token: "p"}, gives: map[string]string{"/v3/api-docs": shopDoc}, program: withDocs, state: Ready},
		{name: "fails", gives: map[string]string{"/v3/api-docs": `500 {"error":"Internal Server Error","message":"no such type"}`}, program: withDocs, state: Failed, has: "500: no such type"},
		{name: "none", program: without, state: Missing},
		{name: "none, all behind a login", pass: "p", program: without, state: Missing},
		{name: "none, with an Actuator", gives: map[string]string{"/actuator/mappings": mappings}, program: without, state: Missing, canList: true},
		{name: "the Actuator's list will do", gives: map[string]string{"/actuator/mappings": mappings}, program: without, list: true, state: Ready, has: `"/orders"`, listed: true},
		{name: "added and not there", program: without, added: true, state: Closed},
		{name: "in the IDE, nothing known", state: Missing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var m Manager
			defer m.Close()
			m.SetDocsLogin("k", c.login)
			way := &fakeWay{ports: map[int]*httptest.Server{8080: docsApp(t, c.gives, c.pass)}}
			if c.env == nil {
				c.env = map[string]string{}
			}
			d, err := m.Docs(t.Context(), DocsTarget{Target: Target{Key: "k", ID: "1", Env: c.env}, Program: c.program, Added: c.added, List: c.list}, way)
			if err != nil || d.State != c.state || d.CanList != c.canList || d.Listed != c.listed || d.Refused != c.refused || d.Login != c.login {
				t.Fatalf("%+v %v", d, err)
			}
			if !strings.Contains(d.Document+d.Reason, c.has) || d.State == Ready && d.Port != 8080 || way.closed != 1 {
				t.Errorf("%+v closed %d", d, way.closed)
			}
		})
	}
}

// Another port's answer is not the service's, and one that has just started is waited for.
func TestDocsPorts(t *testing.T) {
	var m Manager
	defer m.Close()
	app, actuator := docsApp(t, map[string]string{"/v3/api-docs": shopDoc}, ""), docsApp(t, map[string]string{"/actuator/openapi": shopDoc}, "")
	look := func(env map[string]string, ports map[int]*httptest.Server, started time.Time) Docs {
		t.Helper()
		d, err := m.Docs(t.Context(), DocsTarget{Target: Target{Key: "k", Env: env, Ports: []int{8080}, Started: started}, Program: &Program{}}, &fakeWay{ports: ports})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := look(map[string]string{"MANAGEMENT_SERVER_PORT": "18900"}, map[int]*httptest.Server{18900: actuator, 9000: app}, time.Time{}); d.State != Ready || d.Port != 9000 {
		t.Errorf("%+v", d)
	}
	managed := map[string]string{"MANAGEMENT_SERVER_PORT": "18900", "SPRINGDOC_USEMANAGEMENTPORT": "true"}
	if d := look(managed, map[int]*httptest.Server{18900: actuator, 8080: docsApp(t, nil, "")}, time.Time{}); d.State != Ready || d.Port != 8080 {
		t.Errorf("on the Actuator's port: %+v", d)
	}
	if d := look(nil, nil, time.Time{}); d.State != Starting {
		t.Errorf("nothing listens: %+v", d)
	}
	gone := docsApp(t, nil, "")
	gone.Close()
	if d := look(nil, map[int]*httptest.Server{8080: gone}, time.Now()); d.State != Starting {
		t.Errorf("it does not answer yet: %+v", d)
	}
}

func TestListed(t *testing.T) {
	one := func(class, method, conditions string) string {
		return fmt.Sprintf(`{"details":{"handlerMethod":{"className":%q,"name":%q},"requestMappingConditions":%s}}`, class, method, conditions)
	}
	web := strings.Join([]string{
		one("com.shop.OrderController", "byID", `{"methods":["GET"],"patterns":["/orders/{id:\\d{1,3}}","/o/{id}"]}`),
		one("com.shop.OrderController$Nested", "add", `{"methods":["POST"],"patterns":["/orders"],"consumes":[{"mediaType":"application/xml","negated":false}]}`),
		one("com.shop.OrderController", "find", `{"methods":[],"patterns":["/find"],"params":[{"name":"q","value":"x","negated":false},{"name":"no","negated":true}]}`),
		one("com.shop.Files", "any", `{"methods":["GET"],"patterns":["/files/**"]}`),
		one("org.springframework.boot.autoconfigure.web.servlet.error.BasicErrorController", "error", `{"patterns":["/error"]}`),
		one("org.springdoc.webmvc.api.OpenApiWebMvcResource", "openapiJson", `{"methods":["GET"],"patterns":["/v3/api-docs"]}`),
		`{"handler":"ResourceHttpRequestHandler","predicate":"/**","details":null}`,
	}, ",")
	flux := `{"predicate":"((GET && /items) && Accept: application/json)","details":{"handlerFunction":{"className":"com.shop.Routes$$Lambda/0x1"}}},{"predicate":"(POST && /items/{key})","details":{"handlerFunction":{"className":"com.shop.Routes"}}}`
	text, err := listed([]byte(`{"contexts":{"shop":{"mappings":{"dispatcherServlets":{"dispatcherServlet":[`+web+`]},"dispatcherHandlers":{"webHandler":[`+flux+`]}}}}}`), "/api")
	if err != nil {
		t.Fatal(err)
	}
	type operation struct {
		Tags       []string
		Parameters []struct{ Name, In string }
		Body       struct{ Content map[string]any } `json:"requestBody"`
	}
	var doc struct {
		Servers []struct{ URL string }
		Paths   map[string]map[string]operation
	}
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	var got []string
	for p, methods := range doc.Paths {
		for m, o := range methods {
			line := m + " " + p + " " + strings.Join(o.Tags, ",")
			for _, x := range o.Parameters {
				line += " " + x.In + ":" + x.Name
			}
			for k := range o.Body.Content {
				line += " " + k
			}
			got = append(got, line)
		}
	}
	slices.Sort(got)
	want := []string{
		"get /find OrderController query:q", "get /items Routes", "get /o/{id} OrderController path:id", "get /orders/{id} OrderController path:id",
		"post /items/{key} Routes path:key application/json", "post /orders OrderController application/xml",
	}
	if !slices.Equal(got, want) || doc.Servers[0].URL != "/api" {
		t.Errorf("%q %v", got, doc.Servers)
	}
	if _, err := listed([]byte(`{"status":"UP"}`), ""); err == nil {
		t.Error("an answer that is no list")
	}
}

func TestSourceDocs(t *testing.T) {
	dir := t.TempDir()
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("pom.xml", "<groupId>org.springframework.boot</groupId>")
	if SourceDocs(dir) || !Source(dir) {
		t.Error("it has none")
	}
	put("pom.xml", "<groupId>org.springframework.boot</groupId><artifactId>springdoc-openapi-starter-webmvc-ui</artifactId>")
	put("src/main/resources/application.yml", "server: {servlet: {context-path: /shop}}\nspringdoc: {api-docs: {enabled: true}}")
	put("src/main/resources/application-dev.yml", "springdoc: {api-docs: {enabled: false}}")
	if s := SourceSettings(dir, map[string]string{"SPRING_PROFILES_ACTIVE": "dev"}); !SourceDocs(dir) || s["server.servlet.context-path"] != "/shop" || s["springdoc.api-docs.enabled"] != "false" {
		t.Error(s)
	}
}
