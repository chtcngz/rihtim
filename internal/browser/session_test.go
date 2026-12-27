package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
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

// The switch may need longer for a round than the relay lingers: a page opened meanwhile waited for
// a relay that was gone, and got the gateway's 504.
func TestStopKeepsTheRelayWhileRoutesLeadToIt(t *testing.T) {
	old := routes
	defer func() { routes = old }()
	led, asked := make(chan string), make(chan struct{}, 9)
	routes = func(ctx context.Context, project string) (string, error) {
		asked <- struct{}{}
		if out := <-led; out != "error" {
			return out, nil
		}
		return "", errors.New("no answer")
	}
	closed := make(chan struct{})
	s := &session{service: Service{Name: "shop", Project: "p", SwitchDir: t.TempDir()}, relay: "rihtim-page-a", done: make(chan struct{}), close: func() { close(closed) }}
	m := &Manager{open: map[string]*session{"k": s}}
	m.Stop("k")
	for _, out := range []string{`url: "http://rihtim-page-a:8080"`, "error"} {
		<-asked
		led <- out
	}
	<-asked
	select {
	case <-closed:
		t.Fatal("the relay ended while the gateway led to it")
	default:
	}
	led <- `url: "http://shop:80"`
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the relay goes on")
	}
}
