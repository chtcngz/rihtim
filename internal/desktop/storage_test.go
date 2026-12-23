package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeBackend is Docker Desktop's backend: its settings, and what was posted to it. It moves the disk
// as it is told a new folder, unless stuck.
type fakeBackend struct {
	settings map[string]any
	posted   []map[string]any
	refuse   string
	stuck    bool
}

func (b *fakeBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/app/settings/gui" {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost {
		if b.refuse != "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"message": b.refuse})
			return
		}
		var in struct{ Settings map[string]any }
		json.NewDecoder(r.Body).Decode(&in)
		b.posted = append(b.posted, in.Settings)
		if !b.stuck {
			for k, v := range in.Settings {
				b.settings[k] = v
				if dir, ok := v.(string); ok {
					os.MkdirAll(filepath.Join(dir, "disk"), 0o755)
					os.WriteFile(filepath.Join(dir, "disk", "docker_data.vhdx"), []byte("disk"), 0o644)
				}
			}
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"settings": b.settings, "sseSequenceID": 1})
}

func withBackend(t *testing.T, m *Manager, settings map[string]any) *fakeBackend {
	t.Helper()
	b := &fakeBackend{settings: settings}
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	m.dialBackend = func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	oldT, oldE, oldF := tellTimeout, tellEvery, freeOn
	tellTimeout, tellEvery = 300*time.Millisecond, 10*time.Millisecond
	freeOn = func(string) (uint64, error) { return 100 << 30, nil }
	t.Cleanup(func() { tellTimeout, tellEvery, freeOn = oldT, oldE, oldF })
	return b
}

func TestMoveDisk(t *testing.T) {
	m, f := testManager(t)
	now, to := filepath.Join(t.TempDir(), "wsl"), t.TempDir()
	os.MkdirAll(now, 0o755)
	os.WriteFile(filepath.Join(now, "a.vhdx"), []byte("12345"), 0o644)
	b := withBackend(t, m, map[string]any{keyHypervisor: "wsl2", keyWSLFolder: now, keyVMFolder: "other"})

	st, err := m.Storage(context.Background())
	if err != nil || st.Folder != now || st.Size != 5 || !st.SharesAll {
		t.Fatalf("storage %+v %v", st, err)
	}
	var out bytes.Buffer
	if err := m.MoveDisk(context.Background(), to, true, &out); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{{keyWSLFolder: filepath.Join(to, "DockerDesktopWSL")}}
	if !reflect.DeepEqual(b.posted, want) {
		t.Errorf("Docker was told %v, want %v", b.posted, want)
	}
	// Docker stops and starts itself; the containers are Rıhtım's to bring back.
	if !reflect.DeepEqual(f.did, []string{"containers b,a"}) {
		t.Errorf("did %v", f.did)
	}
	// The settings file is never edited for it: Docker would start with an empty disk.
	if read(t, m.Paths.Store) != storeText {
		t.Error("the settings file was changed")
	}
}

func TestMoveDiskRefusals(t *testing.T) {
	m, _ := testManager(t)
	now := t.TempDir()
	os.WriteFile(filepath.Join(now, "a.vhdx"), []byte("12345"), 0o644)
	b := withBackend(t, m, map[string]any{keyHypervisor: "wsl2", keyWSLFolder: now})
	ctx := context.Background()

	full := t.TempDir()
	os.MkdirAll(filepath.Join(full, "DockerDesktopWSL"), 0o755)
	os.WriteFile(filepath.Join(full, "DockerDesktopWSL", "old.vhdx"), nil, 0o644)
	file := filepath.Join(t.TempDir(), "f")
	os.WriteFile(file, nil, 0o644)
	for name, c := range map[string]struct{ folder, says string }{
		"relative":     {"docker", "full path"},
		"where it is":  {now, "already"},
		"not empty":    {full, "not empty"},
		"a file":       {file, "not a folder"},
		"not there":    {filepath.Join(now, "..", "nothing-such"), ""},
		"network path": {`\\server\share`, ""},
	} {
		if _, err := m.CheckDisk(ctx, c.folder); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	freeOn = func(string) (uint64, error) { return 1 << 30, nil }
	if _, err := m.CheckDisk(ctx, t.TempDir()); err == nil || !strings.Contains(err.Error(), "not enough room") {
		t.Errorf("a full drive: %v", err)
	}
	freeOn = func(string) (uint64, error) { return 100 << 30, nil }
	if len(b.posted) != 0 {
		t.Fatalf("a check changed something: %v", b.posted)
	}
	b.refuse = "no"
	if err := m.MoveDisk(ctx, t.TempDir(), false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "refused it: no") {
		t.Errorf("Docker's refusal: %v", err)
	}
	// Docker takes the call and does nothing: that is not passed for done.
	b.refuse, b.stuck = "", true
	if err := m.MoveDisk(ctx, t.TempDir(), false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "has not made the change") {
		t.Errorf("a move that does not happen: %v", err)
	}
	m.Kind = "engine"
	if _, err := m.Storage(ctx); err == nil {
		t.Error("an engine of its own has none of these")
	}
}

func TestDiskFolderKey(t *testing.T) {
	for _, c := range []struct{ os, hyp, key, sub string }{
		{"windows", "wsl2", keyWSLFolder, "DockerDesktopWSL"},
		{"windows", "docker-vmm", keyVMMFolder, "DockerDesktopVMM"},
		{"windows", "hyper-v", keyVMFolder, "DockerDesktop"},
		{"darwin", "", keyVMFolder, "DockerDesktop"},
	} {
		raw, _ := json.Marshal(c.hyp)
		key, sub := (&Manager{os: c.os}).folderKey(map[string]json.RawMessage{keyHypervisor: raw})
		if key != c.key || sub != c.sub {
			t.Errorf("%s %s: %s %s", c.os, c.hyp, key, sub)
		}
	}
}

func TestSetShares(t *testing.T) {
	m, _ := testManager(t)
	m.os = "darwin"
	a, c := t.TempDir(), t.TempDir()
	b := withBackend(t, m, map[string]any{keyShares: []any{map[string]any{"path": a, "cached": true}}, keyVMFolder: "x"})
	if err := m.SetShares(context.Background(), []string{a, " " + c + " ", c, ""}, false, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{"path": a, "cached": true}, map[string]any{"path": c, "cached": false}}
	if len(b.posted) != 1 || !reflect.DeepEqual(b.posted[0][keyShares], want) {
		t.Errorf("told %v", b.posted)
	}
	if err := m.CheckShares([]string{"src"}); err == nil {
		t.Error("a relative folder")
	}
	if err := m.CheckShares([]string{filepath.Join(a, "none")}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a folder that is not there: %v", err)
	}
	m.os = "windows"
	b.settings[keyHypervisor] = "wsl2"
	if err := m.SetShares(context.Background(), []string{a}, false, &bytes.Buffer{}); err == nil {
		t.Error("WSL 2 has no list")
	}
}
