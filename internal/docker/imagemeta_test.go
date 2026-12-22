package docker

import (
	"context"
	"errors"
	"testing"
)

func TestParseImageMeta(t *testing.T) {
	api := `{"Id":"sha256:abc","Created":"2026-01-02T03:04:05Z","RepoDigests":["nginx@sha256:111"]}`
	cli := "[" + api + "]"
	for _, text := range []string{api, cli} {
		m, err := parseImageMeta("nginx:1.27", text)
		if err != nil || m.ID != "sha256:abc" || m.Created != "2026-01-02T03:04:05Z" || len(m.RepoDigests) != 1 {
			t.Fatalf("parseImageMeta(%s) = %+v, %v", text, m, err)
		}
	}
	if _, err := parseImageMeta("x", "[]"); err == nil {
		t.Fatal("an empty array is no image")
	}
}

func TestParseImagetoolsDigest(t *testing.T) {
	out := "Name:      docker.io/library/nginx:1.27\nMediaType: application/vnd.oci.image.index.v1+json\nDigest:    sha256:deadbeef\n\nManifests:\n  Name: x@sha256:0000\n"
	if d, err := parseImagetoolsDigest(out); err != nil || d != "sha256:deadbeef" {
		t.Fatalf("got %q, %v", d, err)
	}
	if _, err := parseImagetoolsDigest("nothing"); err == nil {
		t.Fatal("want an error")
	}
}

func TestRepoOf(t *testing.T) {
	for in, want := range map[string]string{
		"nginx:1.27":               "nginx",
		"nginx":                    "nginx",
		"host:5000/a/b:t":          "host:5000/a/b",
		"host:5000/a/b":            "host:5000/a/b",
		"redis@sha256:abc":         "redis",
		"ghcr.io/o/r:v1@sha256:ab": "ghcr.io/o/r",
	} {
		if got := repoOf(in); got != want {
			t.Errorf("repoOf(%q) = %q, want %q", in, got, want)
		}
	}
	if !sameRepo("docker.io/library/nginx", "nginx") || sameRepo("nginx", "redis") {
		t.Fatal("sameRepo")
	}
}

func TestCheckImageUpdate(t *testing.T) {
	old := remoteDigest
	defer func() { remoteDigest = old }()
	remoteDigest = func(context.Context, string) (string, error) { return "sha256:new", nil }
	ctx := context.Background()

	u := CheckImageUpdate(ctx, "nginx:1.27", ImageMeta{RepoDigests: []string{"nginx@sha256:old"}})
	if !u.Newer || u.Local != "sha256:old" || u.Remote != "sha256:new" {
		t.Fatalf("an older pull: %+v", u)
	}
	u = CheckImageUpdate(ctx, "nginx:1.27", ImageMeta{RepoDigests: []string{"nginx@sha256:new"}})
	if u.Newer {
		t.Fatalf("up to date: %+v", u)
	}
	u = CheckImageUpdate(ctx, "myapp:dev", ImageMeta{})
	if !u.Built || u.Newer {
		t.Fatalf("built here: %+v", u)
	}
}

// Where the app sets an asker (internal/pull), the update check asks the registry a pull would go
// to, and says which: an image pulled through Nexus is up to date by its Nexus digest.
func TestCheckImageUpdateThroughTheAsker(t *testing.T) {
	SetDigestAsker(func(_ context.Context, ref string) (string, string, error) {
		if ref == "postgres:16" {
			return "nexus.corp:8082", "sha256:n", nil
		}
		return "docker.io", "", errors.New("unauthorized")
	})
	t.Cleanup(func() { SetDigestAsker(nil) })
	ctx := context.Background()
	u := CheckImageUpdate(ctx, "postgres:16", ImageMeta{RepoDigests: []string{"nexus.corp:8082/postgres@sha256:n"}})
	if u.Newer || u.Registry != "nexus.corp:8082" || u.Remote != "sha256:n" || u.Error != "" {
		t.Fatalf("%+v", u)
	}
	u = CheckImageUpdate(ctx, "redis:7", ImageMeta{RepoDigests: []string{"redis@sha256:r"}})
	if u.Error != "unauthorized" || u.Registry != "docker.io" {
		t.Fatalf("%+v", u)
	}
}
