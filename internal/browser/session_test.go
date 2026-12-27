package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The switch reads a line for each service of its workspace, and no file when there is none.
func TestWriteRoutes(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	m := Manager{open: map[string]*session{
		"b": {service: Service{Name: "shop", SwitchDir: dir}, relay: "rihtim-page-b"},
		"a": {service: Service{Name: "admin", SwitchDir: dir}, relay: "rihtim-page-a"},
		"c": {service: Service{Name: "else", SwitchDir: other}, relay: "rihtim-page-c"},
	}}
	read := func() string {
		data, err := os.ReadFile(filepath.Join(dir, relayFile))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(data)
	}
	if err := m.writeRoutes(dir); err != nil || read() != "admin rihtim-page-a 8080\nshop rihtim-page-b 8080\n" {
		t.Errorf("%q %v", read(), err)
	}
	Clean(dir)
	if read() != "" {
		t.Error("left after a crash")
	}
	m.open = nil
	if err := m.writeRoutes(dir); err != nil || read() != "" {
		t.Errorf("%q %v", read(), err)
	}
}

func TestStartNeedsAWay(t *testing.T) {
	var m Manager
	if err := m.Start(t.Context(), Service{Key: "k", Name: "shop"}); err == nil {
		t.Error("no network")
	}
	none := errors.New("no image")
	if err := m.Start(t.Context(), Service{Key: "k", Name: "shop", Port: 80, Networks: []string{"n"}, Image: func(context.Context) (string, error) { return "", none }}); !errors.Is(err, none) {
		t.Error(err)
	}
	if s, on := m.Seen("k"); on || s.Problems == nil {
		t.Error(s, on)
	}
	m.Clear("k")
	m.Forget("k")
	m.Stop("k")
	m.Close()
}

func TestPathIn(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"/shop", "/shop/assets/a.js"}: "/assets/a.js",
		{"/shop", "/shopping/a.js"}:    "/shopping/a.js",
		{"", "/shop/a.js"}:             "/shop/a.js",
		{"/shop/", "/shop/a b.js"}:     "/a%20b.js",
	} {
		if got := PathIn(in[0], in[1]); got != want {
			t.Errorf("%v: %s", in, got)
		}
	}
}
