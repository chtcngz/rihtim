package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVariant(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base")
	os.MkdirAll(base, 0o755)
	os.WriteFile(filepath.Join(base, FileName), []byte(`project: shop
services:
  postgres:
    image: postgis/postgis:16-3.4
    profiles: [core]
  api:
    image: traefik/whoami:v1.10
    route: /api
    port: 80
`), 0o644)
	v := filepath.Join(dir, "shop-pg17")
	os.MkdirAll(v, 0o755)
	if err := WriteVariant(v, Variant{Base: "../base", Project: "shop-pg17", Images: map[string]string{"postgres": "postgis/postgis:17-3.5"}}); err != nil {
		t.Fatal(err)
	}
	c, err := Load(v)
	if err != nil {
		t.Fatal(err)
	}
	if c.Project != "shop-pg17" || c.BaseProject != "shop" || !c.IsVariant() {
		t.Fatalf("project %q base %q", c.Project, c.BaseProject)
	}
	if c.Root != base || c.Home != v || c.HomeDir() != v {
		t.Fatalf("root %q home %q", c.Root, c.Home)
	}
	pg := c.Service("postgres")
	if pg.Image != "postgis/postgis:17-3.5" || pg.BaseImage != "postgis/postgis:16-3.4" {
		t.Fatalf("image %q base %q", pg.Image, pg.BaseImage)
	}
	if c.Service("api").Image != "traefik/whoami:v1.10" {
		t.Fatal("api keeps the base's image")
	}

	// mistakes are told
	for _, bad := range []struct{ body, want string }{
		{"base: ../base\nproject: shop\n", "the base's"},
		{"base: ../base\nproject: x\nimages:\n  nope: a:1\n", "no such service"},
		{"base: ../base\nproject: x\nports: 1\n", "variant"},
		{"base: .\nproject: x\n", "own base"},
	} {
		os.WriteFile(filepath.Join(v, FileName), []byte(bad.body), 0o644)
		if _, err := Load(v); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%q: got %v, want %q", bad.body, err, bad.want)
		}
	}
}
