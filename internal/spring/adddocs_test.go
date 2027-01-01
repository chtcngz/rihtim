package spring

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocsParts(t *testing.T) {
	cases := []struct {
		boot string
		have string
		want []string // "": none at all
	}{
		{"2.7.18", "spring-webmvc-5.3.31.jar jackson-databind-2.13.4.2.jar", []string{"springdoc-openapi-webmvc-core-1.8.0", "swagger-core-2.2.20", "com.fasterxml.jackson.dataformat:jackson-dataformat-yaml-2.13.4"}},
		{"3.0.13", "spring-webmvc-6.0.14.jar jackson-databind-2.14.3.jar", []string{"springdoc-openapi-starter-webmvc-api-2.1.0", "swagger-core-jakarta-2.2.9", "jackson-dataformat-yaml-2.14.3"}},
		{"3.4.1", "spring-webflux-6.2.1.jar jackson-databind-2.18.2.jar", []string{"springdoc-openapi-starter-webflux-api-2.8.6"}},
		{"3.9.0", "spring-webmvc-6.9.jar spring-webflux-6.9.jar jackson-databind-2.19.4.jar", []string{"springdoc-openapi-starter-webmvc-api-2.8.14"}},
		{"4.0.1", "spring-webmvc-7.0.2.jar jackson-databind-3.0.3.jar", []string{"com.fasterxml.jackson.core:jackson-databind-2.20.1", "jackson-dataformat-yaml-2.20.1", "swagger-core-jakarta-2.2.41"}},
		{"4.1.0", "spring-webflux-7.0.8.jar jackson-databind-3.1.4.jar", []string{"springdoc-openapi-starter-webflux-api-3.2.1", "swagger-core-3.0.0", "tools.jackson.dataformat:jackson-dataformat-yaml-3.1.4", "snakeyaml-engine-3.0.1"}},
		{"4.7.0", "spring-webmvc-7.9.jar jackson-databind-3.1.8.jar", []string{"springdoc-openapi-starter-webmvc-api-3.3.0"}},
		{"3.5.8", "spring-core-6.2.1.jar jackson-databind-2.19.4.jar", nil}, // it answers no requests
		{"3.5.8", "spring-webmvc-6.2.1.jar", nil},                           // no Jackson
		{"1.5.22", "spring-webmvc-4.3.25.jar jackson-databind-2.8.11.jar", nil},
		{"5.0.0", "spring-webmvc-8.0.jar jackson-databind-3.1.8.jar", nil},
	}
	for _, c := range cases {
		got := ""
		for _, a := range docsParts(c.boot, strings.Fields(c.have)) {
			if !a.plain() {
				t.Errorf("%s: %v", c.boot, a)
			}
			got += " " + a.group + ":" + a.name + "-" + a.version + " "
		}
		if c.want == nil && got != "" {
			t.Errorf("%s with %s: %s", c.boot, c.have, got)
		}
		for _, w := range c.want {
			if !strings.Contains(got, w+" ") {
				t.Errorf("%s: no %s in %s", c.boot, w, got)
			}
		}
	}
}

// A list that is whole: nothing is looked up for it, and a library of another major version is another one.
func TestCollectPinned(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, filepath.Base(r.URL.Path))
		fmt.Fprint(w, "jar")
	}))
	defer srv.Close()
	oldCentral, oldLocal := central, localRepository
	t.Cleanup(func() { central, localRepository = oldCentral, oldLocal })
	central, localRepository = srv.URL, func() string { return "" }
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shared-1.1.jar"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	parts := []artifact{{"g", "new", "1.0"}, {"g", "own", "2.0"}, {"g", "core", "2.20"}, {"g", "shared", "1.0"}}
	files, err := collect(t.Context(), parts, true, []string{"own-2.9.jar", "core-3.0.jar", "new-er-1.0.jar"}, dir, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(files, " "); got != "new-1.0.jar core-2.20.jar shared-1.1.jar" {
		t.Error("needed:", got)
	}
	if got := strings.Join(asked, " "); got != "new-1.0.jar core-2.20.jar" {
		t.Error("fetched:", got)
	}
}
