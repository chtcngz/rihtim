package main

import (
	"net/http/httptest"
	"regexp"
	"testing"
)

func TestPosition(t *testing.T) {
	for _, tc := range []struct {
		raw              string
		start, end, want int64
	}{
		{"first", 42, 100, 42}, {"last", 42, 100, 50}, {"last", 88, 100, 88}, {"last", 10, 10, 10}, {"9007199254740993", 0, 9007199254740994, 9007199254740993},
	} {
		got, err := position(tc.raw, tc.start, tc.end)
		if err != nil || got != tc.want {
			t.Errorf("%+v: %d %v", tc, got, err)
		}
	}
	for _, v := range []string{"", "x", "-1", "9", "101", "9223372036854775808"} {
		if _, err := position(v, 10, 100); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
}

func TestAgentAccess(t *testing.T) {
	for _, tc := range []struct {
		method, path, token string
		status              int
	}{
		{"GET", "/cluster", "", 403}, {"GET", "/records", "other", 403}, {"POST", "/records", "secret", 405},
		{"GET", "/", "secret", 200}, {"GET", "/ui.css", "secret", 200}, {"GET", "/ui.js", "secret", 200}, {"GET", "/produce", "secret", 404},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Header.Set("X-Rihtim-Agent", tc.token)
		w := httptest.NewRecorder()
		handler("secret", nil, nil).ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%+v got %d", tc, w.Code)
		}
	}
}
func TestMechanisms(t *testing.T) {
	t.Setenv("KAFKA_BROKERS", "kafka:9092")
	t.Setenv("KAFKA_SASL_ENABLED", "true")
	for _, m := range []string{"PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512", "UNKNOWN"} {
		t.Setenv("KAFKA_SASL_MECHANISM", m)
		if _, err := options(); (err != nil) != (m == "UNKNOWN") {
			t.Fatalf("%s: %v", m, err)
		}
	}
}

// Every script and style the page names is served: the handler lists them.
func TestPageAssetsAreServed(t *testing.T) {
	h := handler("secret", nil, nil)
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("X-Rihtim-Agent", "secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	named := regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllStringSubmatch(get("/").Body.String(), -1)
	if len(named) < 5 {
		t.Fatal(named)
	}
	for _, m := range named {
		if w := get("/" + m[1]); w.Code != 200 {
			t.Errorf("%s: %d", m[1], w.Code)
		}
	}
}
