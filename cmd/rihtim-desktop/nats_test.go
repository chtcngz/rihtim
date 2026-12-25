package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/audit"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

func TestNATSCandidates(t *testing.T) {
	got := natsCandidates([]docker.Container{
		{Name: "old", State: "exited"},
		{ID: "c1", Project: "dev", Name: "broker", Image: "nats:2", State: "running"},
		{ID: "c2", Name: "inner", Image: "nats:2", State: "running"},
		{ID: "c3", Name: "web", Image: "nginx", State: "running"},
	}, "dev")
	if len(got) != 2 || got[1] != (NATSCandidate{Name: "inner", ID: "c2"}) || got[0].Name != "dev / broker" || got[0].ID != "c1" || !got[0].Workspace {
		t.Fatal(got)
	}
}

// The panels run beside the service on an engine of this computer, so one of a remote engine is not offered.
func TestNATSCandidatesOnlyOfThisComputer(t *testing.T) {
	a, asked := engineApp(t, map[string]reply{"GET /containers/json": {200, `[{"Id":"c1","Names":["/bus"],"Image":"nats:2","State":"running"}]`}})
	if got := a.NATSCandidates(); len(got) != 1 || got[0].ID != "c1" {
		t.Fatal("this computer's engine over TCP", got, asked())
	}
	c, err := a.contexts.Upsert(docker.DockerContext{Name: "far", Host: "tcp://192.0.2.1:2375", Type: docker.ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.contexts.Switch(c.ID); err != nil {
		t.Fatal(err)
	}
	if got := a.NATSCandidates(); got != nil {
		t.Fatal("offered a server of a remote engine", got)
	}
}

// What a page says of a change is written down only where it is a word.
func TestNATSDone(t *testing.T) {
	a, _ := engineApp(t, nil)
	a.NATSDone("stream-delete", "ok")
	a.NATSDone("x\ny <b>", strings.Repeat("a", 99))
	list := a.audit.List(10, audit.Filter{})
	if len(list) != 2 {
		t.Fatal(list)
	}
	got := map[string]string{list[0].Action: list[0].Status, list[1].Action: list[1].Status}
	if got["nats.stream-delete"] != "ok" || got["nats.unknown"] != "unknown" {
		t.Fatal(got)
	}
}

// A panel's file is saved where the developer says: whole or not at all, and nowhere without a place.
func TestSaveFromPanel(t *testing.T) {
	a, _ := engineApp(t, nil)
	dir := t.TempDir()
	to, offered := "", ""
	old := saveFileDialog
	defer func() { saveFileDialog = old }()
	saveFileDialog = func(_ context.Context, o runtime.SaveDialogOptions) (string, error) {
		offered = o.DefaultFilename
		return to, nil
	}
	if err := a.saveFromPanel("a.rnats", strings.NewReader("x")); !errors.Is(err, explorer.ErrNotSaved) {
		t.Fatal(err)
	}
	to = filepath.Join(dir, "a.rnats")
	if err := os.WriteFile(to, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.saveFromPanel("a.rnats", io.MultiReader(strings.NewReader("half"), iotest.ErrReader(io.ErrUnexpectedEOF))); err == nil {
		t.Fatal("a file cut short was saved")
	}
	if b, _ := os.ReadFile(to); string(b) != "before" {
		t.Fatalf("%q took its place", b)
	}
	bytes := "\x00\xff\r\n"
	if err := a.saveFromPanel(`../..\c:x.rnats`, strings.NewReader(bytes)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(to); string(b) != bytes || strings.ContainsAny(offered, `/\:`) {
		t.Fatalf("%q, offered %q", b, offered)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatal("left behind", left)
	}
	if panelFileName(" .. ") != "file" {
		t.Fatal(panelFileName(" .. "))
	}
}

func TestNATSCredsWithoutASession(t *testing.T) {
	if _, err := new(App).NATSCredsText("s", ":/etc/passwd"); err == nil {
		t.Fatal("a file was read for no panel")
	}
}
