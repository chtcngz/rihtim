package desktop

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// troubled is an engine that fails where it is told to.
type troubled struct {
	*fake
	list, ready, start error
	asked              int
}

func (f *troubled) Containers(ctx context.Context) ([]string, error) {
	if f.list != nil {
		return nil, f.list
	}
	return f.fake.Containers(ctx)
}

// Ready fails the first time only, unless it goes on failing.
func (f *troubled) Ready(context.Context) error {
	f.asked++
	if f.asked == 1 || f.ready != nil {
		return errors.New("still starting")
	}
	return nil
}

func (f *troubled) StartContainers(ctx context.Context, ids []string, out io.Writer) error {
	if f.start != nil {
		return f.start
	}
	return f.fake.StartContainers(ctx, ids, out)
}

func wants(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %v, want %q", what, err, want)
	}
}

// answersWith is a backend that says the same to everything.
func answersWith(t *testing.T, m *Manager, status int, body string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	m.dialBackend = func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
}

func TestBackendAnswers(t *testing.T) {
	m, _ := testManager(t)
	ctx := context.Background()
	for _, c := range []struct {
		status     int
		body, want string
	}{
		{400, `{"error":"no such key"}`, "refused it: no such key"},
		{502, `oops`, "refused it: 502"},
		{200, `<html>`, "does not know"},
		{200, `{"other":1}`, "does not know"},
	} {
		answersWith(t, m, c.status, c.body)
		_, err := m.Storage(ctx)
		wants(t, c.body, err, c.want)
		_, err = m.CheckDisk(ctx, t.TempDir())
		wants(t, "check: "+c.body, err, c.want)
		wants(t, "move: "+c.body, m.MoveDisk(ctx, t.TempDir(), false, io.Discard), c.want)
		wants(t, "shares: "+c.body, m.SetShares(ctx, nil, false, io.Discard), c.want)
	}
	m.dialBackend = func(context.Context) (net.Conn, error) { return nil, errors.New("no pipe") }
	_, err := m.Storage(ctx)
	wants(t, "Docker Desktop is not running", err, "does not answer")
	wants(t, "what cannot be sent", m.backend().do(ctx, "POST", make(chan int), nil), "unsupported")
	wants(t, "no method", m.backend().do(ctx, "NO METHOD", nil, nil), "method")
	m.Kind = "engine"
	_, err = m.CheckDisk(ctx, t.TempDir())
	wants(t, "check without Docker Desktop", err, "not on this computer")
	wants(t, "shares without Docker Desktop", m.SetShares(ctx, nil, false, io.Discard), "not on this computer")
}

// Its socket is looked for where each system has it. (The homes are empty: this computer's own
// Docker Desktop is not spoken to.)
func TestBackendSocket(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, system := range []string{"darwin", "linux"} {
		m := &Manager{Kind: "desktop", os: system}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if c, err := m.dialDesktop(ctx); err == nil {
			c.Close()
			t.Errorf("%s: a socket in an empty home", system)
		}
		if _, err := m.Storage(ctx); err == nil {
			t.Errorf("%s: settings without a Docker Desktop", system)
		}
		cancel()
	}
}

func TestStorageLists(t *testing.T) {
	m, _ := testManager(t)
	m.os = "darwin"
	b := withBackend(t, m, map[string]any{keyShares: []any{map[string]any{"path": "/Users"}, map[string]any{"path": "/tmp"}}})
	st, err := m.Storage(context.Background())
	if err != nil || strings.Join(st.Shares, ",") != "/Users,/tmp" || st.SharesAll || st.Folder != "" {
		t.Errorf("%+v %v", st, err)
	}
	_, err = m.CheckDisk(context.Background(), t.TempDir())
	wants(t, "a disk that stays", err, "does not let its disk image be moved")
	if len(b.posted) != 0 {
		t.Error("looking changed something")
	}
}

func TestDiskTargetEdges(t *testing.T) {
	old := freeOn
	defer func() { freeOn = old }()
	if n, err := freeOn(t.TempDir()); err != nil || n == 0 {
		t.Errorf("room on this drive: %d %v", n, err)
	}
	if _, err := freeOn(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("room in a folder that is not there")
	}
	freeOn = func(string) (uint64, error) { return 0, errors.New("the drive is away") }
	_, err := diskTarget(t.TempDir(), "DockerDesktop", "", 1)
	wants(t, "a drive that does not tell", err, "the drive is away")
}

func TestCheckSharesFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	os.WriteFile(f, nil, 0o644)
	m, _ := testManager(t)
	wants(t, "a file", m.CheckShares([]string{f}), "not a folder")
	m.os = "darwin"
	wants(t, "a file to share", m.SetShares(context.Background(), []string{f}, false, io.Discard), "not a folder")
}

// A change that is to bring the containers back is not begun when they cannot be listed; and what
// goes wrong after it is said for what it is.
func TestTellInTrouble(t *testing.T) {
	m, f := testManager(t)
	c := &troubled{fake: f, list: errors.New("engine away")}
	m.control = c
	now := t.TempDir()
	os.WriteFile(filepath.Join(now, "a.vhdx"), []byte("1"), 0o644)
	b := withBackend(t, m, map[string]any{keyHypervisor: "wsl2", keyWSLFolder: now})
	ctx := context.Background()
	wants(t, "no list", m.MoveDisk(ctx, t.TempDir(), true, io.Discard), "nothing was changed")
	stop, cancel := context.WithCancel(ctx)
	if err := m.tell(cancelled(stop, cancel), keyWSLFolder, "x", false, io.Discard, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled before it began: %v", err)
	}
	if len(b.posted) != 0 {
		t.Fatalf("Docker was told %v", b.posted)
	}

	c.list, c.start = nil, errors.New("one does not start")
	wants(t, "not every container", m.MoveDisk(ctx, t.TempDir(), true, io.Discard), "Docker is back, but not every container")
	if c.asked < 2 {
		t.Error("an engine that is still starting was not waited for")
	}
	c.start, c.asked = nil, 0
	var out bytes.Buffer
	if err := m.MoveDisk(ctx, t.TempDir(), true, &out); err != nil || !strings.Contains(out.String(), "Starting the 2 containers") {
		t.Errorf("%v %q", err, &out)
	}
	c.ready = errors.New("never")
	wants(t, "an engine that does not come back", m.MoveDisk(ctx, t.TempDir(), false, io.Discard), "still starting")
}

func cancelled(ctx context.Context, cancel context.CancelFunc) context.Context { cancel(); return ctx }
