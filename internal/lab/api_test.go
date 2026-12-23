package lab

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func portOf(s *httptest.Server) int { return s.Listener.Addr().(*net.TCPAddr).Port }

func TestCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/things", http.StatusFound)
		case "/big":
			fmt.Fprint(w, strings.Repeat("x", responseLimit+1))
		case "/binary":
			_, _ = w.Write([]byte{0xff, 0xfe, 0})
		case "/echo":
			fmt.Fprint(w, r.Method, " ", r.URL.RawQuery, " ", r.Header.Get("Authorization"), " ", r.Header.Get("api-key"), " ", r.Header.Get("Content-Type"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	port := portOf(srv)
	for _, p := range []string{"//other", "http://other", "/{id}", "/\r\n", "/a#b", "", "/big", "/binary"} {
		if _, err := Call(t.Context(), port, Request{Method: "GET", Path: p}); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	if r, err := Call(t.Context(), port, Request{Method: "GET", Path: "/redirect"}); err != nil || r.Status != 302 {
		t.Fatal("followed a redirect", r, err)
	}
	r, err := Call(t.Context(), port, Request{Method: "POST", Path: "/echo?a=b", Token: "x", Body: "{}", Headers: map[string]string{"api-key": "k"}})
	if err != nil || r.Body != "POST a=b Bearer x k application/json" {
		t.Fatal(r, err)
	}
	for _, h := range []map[string]string{{"Host": "other"}, {"content-length": "1"}, {"X-A": "1", "x-a": "2"}, {"X-A": "a\r\nHost: b"}} {
		if _, err := Call(t.Context(), port, Request{Method: "GET", Path: "/echo", Headers: h}); err == nil {
			t.Error("accepted", h)
		}
	}
	if _, err := Call(t.Context(), port, Request{Method: "TRACE", Path: "/echo"}); err == nil {
		t.Error("accepted TRACE")
	}
}

// The error tells what happened, without the query.
func TestCallErrors(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	closed := httptest.NewServer(nil)
	gone := portOf(closed)
	closed.Close()
	_, err := Call(t.Context(), gone, Request{Method: "GET", Path: "/?token=secret"})
	if err == nil || !strings.Contains(err.Error(), "Nothing answers") || strings.Contains(err.Error(), "secret") {
		t.Error(err)
	}
	if _, err := Discover(t.Context(), gone, false); err == nil || !strings.Contains(err.Error(), "Nothing answers") {
		t.Error("a service that is off is told as one without a document:", err)
	}
	client := http.Client{Timeout: 50 * time.Millisecond}
	if _, err := client.Get(slow.URL + "/?token=secret"); err == nil || !strings.Contains(explain(err, 1).Error(), "No answer in time") {
		t.Error(err)
	}
}

func TestCallTLS(t *testing.T) {
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer secure.Close()
	req := Request{Method: "GET", Path: "/", HTTPS: true}
	if _, err := Call(t.Context(), portOf(secure), req); err == nil || !strings.Contains(err.Error(), "does not trust") {
		t.Fatal("an unknown certificate:", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(secure.Certificate())
	if r, err := call(t.Context(), portOf(secure), req, &tls.Config{RootCAs: pool}, responseLimit); err != nil || r.Body != "ok" {
		t.Fatal(r, err)
	}
}

func TestDiscover(t *testing.T) {
	for _, path := range documentPaths {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, `{"openapi":"3.1.0","paths":{"/v/{id}":{"parameters":[{"in":"path","name":"id","required":true}],
				"get":{"summary":"one","parameters":[{"in":"query","name":"filter"}]},"post":5}}}`)
		}))
		doc, err := Discover(t.Context(), portOf(srv), false)
		srv.Close()
		if err != nil || doc.Path != path || len(doc.Operations) != 1 || doc.Skipped != 1 || len(doc.Operations[0].Parameters) != 2 {
			t.Fatal(path, doc, err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>") }))
	defer srv.Close()
	if _, err := Discover(t.Context(), portOf(srv), false); err == nil {
		t.Fatal("found a document in a page")
	}
}

func TestReadSpec(t *testing.T) {
	doc, ok := readSpec(`{"openapi":"3.0.1","paths":{"/demo":{"post":{"requestBody":{"$ref":"#/components/requestBodies/data"}}}},
		"components":{"requestBodies":{"data":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/a~1b"}}}}},
		"schemas":{"a/b":{"allOf":[{"type":"object","properties":{"child":{"$ref":"#/components/schemas/a~1b"}}}],"example":{"$ref":"literal"}}}}}`)
	if !ok || len(doc.Operations) != 1 {
		t.Fatal(doc)
	}
	if body := doc.Operations[0].BodySchema; !strings.Contains(body, "x-rihtim-recursive") || !strings.Contains(body, "literal") {
		t.Fatal(body)
	}
	doc, ok = readSpec(`{"swagger":"2.0","basePath":"/api/","paths":{"/a":{"put":{"parameters":[{"in":"body","name":"b","schema":{"type":"object"}}],"responses":{"200":{"schema":{"type":"string"}}}}}}}`)
	if !ok || doc.Operations[0].Path != "/api/a" || doc.Operations[0].BodySchema != `{"type":"object"}` || doc.Operations[0].Responses["200"] != `{"type":"string"}` {
		t.Fatal(doc)
	}
	for _, text := range []string{"", "[]", `{"paths":{}}`, `{"openapi":"3.0.0"}`} {
		if _, ok := readSpec(text); ok {
			t.Error("accepted", text)
		}
	}
}

// One reference that cannot be resolved, or that grows out of hand, costs that operation its
// resolved schemas, not the whole list.
func TestReadSpecKeepsTheRest(t *testing.T) {
	schemas := map[string]any{"s0": map[string]any{"type": "string"}}
	for i := 1; i < 30; i++ { // 2^30 strings once resolved
		ref := map[string]any{"$ref": fmt.Sprintf("#/components/schemas/s%d", i-1)}
		schemas[fmt.Sprintf("s%d", i)] = map[string]any{"properties": map[string]any{"a": ref, "b": ref}}
	}
	body := func(ref string) map[string]any {
		return map[string]any{"requestBody": map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": ref}}}},
			"parameters": []any{map[string]any{"$ref": "#/components/parameters/id"}}}
	}
	paths := map[string]any{"/remote": map[string]any{"get": body("https://remote/schema")}}
	for i := range 200 {
		paths[fmt.Sprintf("/bomb%d", i)] = map[string]any{"get": body("#/components/schemas/s29")}
	}
	raw, _ := json.Marshal(map[string]any{"openapi": "3.0.0", "paths": paths, "components": map[string]any{
		"schemas": schemas, "parameters": map[string]any{"id": map[string]any{"in": "query", "name": "id"}}}})
	start := time.Now()
	doc, ok := readSpec(string(raw))
	if !ok || len(doc.Operations) != 201 || time.Since(start) > 10*time.Second {
		t.Fatal(ok, len(doc.Operations), time.Since(start))
	}
	for _, op := range doc.Operations {
		if len(op.Parameters) != 1 || op.Parameters[0].Name != "id" || !strings.Contains(op.BodySchema, "$ref") || len(op.BodySchema) > operationBudget {
			t.Fatal(op)
		}
	}
}

func BenchmarkReadSpec(b *testing.B) {
	paths := map[string]any{}
	for i := range 400 {
		ref := map[string]any{"$ref": "#/components/schemas/order"}
		paths[fmt.Sprintf("/orders/%d", i)] = map[string]any{"post": map[string]any{"requestBody": map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": ref}}}}}
	}
	props := map[string]any{}
	for i := range 40 {
		props[fmt.Sprintf("field%d", i)] = map[string]any{"type": "string", "description": "a field of the order"}
	}
	raw, _ := json.Marshal(map[string]any{"openapi": "3.0.0", "paths": paths, "components": map[string]any{"schemas": map[string]any{"order": map[string]any{"properties": props}}}})
	b.ReportAllocs()
	for b.Loop() {
		readSpec(string(raw))
	}
}
