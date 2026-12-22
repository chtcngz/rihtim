package pull

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		image  string
		loaded []string
		want   string
	}{
		{"postgres:16", []string{"redis:7", "postgres:16"}, "postgres:16"},
		{"postgres:16", []string{"nexus.corp:8082/postgres:16"}, "nexus.corp:8082/postgres:16"},
		{"getccapps/datacc:latest", []string{"getccapps/datacc:0.6.0"}, "getccapps/datacc:0.6.0"},
		{"postgres:16", []string{"redis:7"}, ""},
		{"postgres:16", []string{"mypostgres:16"}, ""},
	}
	for _, c := range cases {
		if got := Match(c.image, c.loaded); got != c.want {
			t.Errorf("Match(%s, %v) = %q, want %q", c.image, c.loaded, got, c.want)
		}
	}
}

type loadEngine struct {
	gave   []string
	body   string
	tagged map[string]string
}

func (l *loadEngine) ImageLoad(_ context.Context, r io.Reader) ([]string, error) {
	b, err := io.ReadAll(r)
	l.body = string(b)
	return l.gave, err
}

func (l *loadEngine) ImageTag(_ context.Context, src, ref string) error {
	if l.tagged == nil {
		l.tagged = map[string]string{}
	}
	l.tagged[src] = ref
	return nil
}

// A .tar.gz is unpacked on the way; what it held is named as the image.
func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	gz := filepath.Join(dir, "alpine.tar.gz")
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	fmt.Fprint(w, "TAR")
	w.Close()
	if err := os.WriteFile(gz, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := &loadEngine{gave: []string{"nexus.corp:8082/alpine:3.22"}}
	ref, err := LoadFile(context.Background(), eng, "alpine:3.22", gz)
	if err != nil || ref != "nexus.corp:8082/alpine:3.22" || eng.body != "TAR" || eng.tagged[ref] != "alpine:3.22" {
		t.Fatalf("%q %v body %q tags %v", ref, err, eng.body, eng.tagged)
	}
	tar := filepath.Join(dir, "x.tar")
	if err := os.WriteFile(tar, []byte("RAW"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng = &loadEngine{gave: []string{"redis:7"}}
	if _, err := LoadFile(context.Background(), eng, "alpine:3.22", tar); err == nil || !strings.Contains(err.Error(), "holds redis:7, not alpine:3.22") || eng.body != "RAW" {
		t.Fatalf("another image: %v", err)
	}
	if _, err := LoadFile(context.Background(), eng, "alpine:3.22", filepath.Join(dir, "none.tar")); err == nil {
		t.Fatal("no file, no error")
	}
}

type ensureEngine struct {
	*fakeEngine
	has bool
}

func (e ensureEngine) ImageExists(context.Context, string) bool { return e.has }

func TestEnsureAndPullError(t *testing.T) {
	svc := newService(t, "nexus.corp:8082")
	eng := ensureEngine{fakeEngine: &fakeEngine{}, has: true}
	if err := svc.Ensure(context.Background(), eng, "alpine:3.22", "backups", nil); err != nil || len(eng.pulls) != 0 {
		t.Fatalf("an image the engine has: %v %v", err, eng.pulls)
	}
	eng.has = false
	err := svc.Ensure(context.Background(), eng, "alpine:3.22", "backups", nil)
	if strings.Join(eng.pulls, ",") != "nexus.corp:8082/alpine:3.22,alpine:3.22" {
		t.Fatalf("pulled %v", eng.pulls)
	}
	image, ok := IsPullError(fmt.Errorf("backups: %w", err))
	if !ok || image != "alpine:3.22" {
		t.Fatalf("IsPullError: %q %v (%v)", image, ok, err)
	}
	if _, ok := IsPullError(errors.New("other")); ok {
		t.Fatal("any error is a pull's")
	}
}
