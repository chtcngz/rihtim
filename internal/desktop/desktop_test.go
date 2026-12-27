package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fake is an engine that writes down what is asked of it. As Docker Desktop does, it writes its
// settings file once more as it quits.
type fake struct {
	store   string
	running bool
	did     []string
	stopErr error
	startOK bool
}

func (f *fake) Running() bool { return f.running }
func (f *fake) Stop(context.Context) error {
	f.did = append(f.did, "stop")
	if f.stopErr != nil {
		return f.stopErr
	}
	f.running = false
	data, _ := os.ReadFile(f.store)
	return os.WriteFile(f.store, bytes.Replace(data, []byte(`"LastLoginDate": 0`), []byte(`"LastLoginDate": 7`), 1), 0o644)
}
func (f *fake) Start() error { f.did = append(f.did, "start"); f.running = true; return nil }
func (f *fake) Ready(context.Context) error {
	if !f.startOK {
		return errors.New("no answer")
	}
	return nil
}
func (f *fake) StopWSL(context.Context) error { f.did = append(f.did, "wsl"); return nil }
func (f *fake) Containers(context.Context) ([]string, error) {
	return []string{"b", "a"}, nil
}
func (f *fake) StartContainers(_ context.Context, ids []string, _ io.Writer) error {
	f.did = append(f.did, "containers "+strings.Join(ids, ","))
	return nil
}

const storeText = `{
  "AnalyticsEnabled": true,
  "AutoStart": false,
  "IntegratedWslDistros": ["Debian"],
  "LastLoginDate": 0,
  "MemoryMiB": 2048,
  "OpenUIOnStartupDisabled": false,
  "SomethingNew": {"a": [1, 2], "b": "<&>"},
  "WslEngineEnabled": true
}`

func testManager(t *testing.T) (*Manager, *fake) {
	t.Helper()
	dir := t.TempDir()
	m := &Manager{Kind: "desktop", os: "windows", Threads: 16, MemoryMB: 32 << 10, Paths: Paths{
		Store: filepath.Join(dir, "settings-store.json"), Daemon: filepath.Join(dir, ".docker", "daemon.json"),
		WSL: filepath.Join(dir, ".wslconfig"), Backups: filepath.Join(dir, "backups"),
	}}
	f := &fake{store: m.Paths.Store, running: true, startOK: true}
	m.control = f
	if err := os.WriteFile(m.Paths.Store, []byte(storeText), 0o644); err != nil {
		t.Fatal(err)
	}
	return m, f
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

var distros = []Distro{{Name: "Ubuntu", Default: true, Running: true}, {Name: "Debian"}, {Name: "Arch"}}

func TestApply(t *testing.T) {
	m, f := testManager(t)
	daemon := `{"log-opts": {"max-size": "10m"}}`
	c := Change{
		Settings:   map[string]any{"AutoStart": true, "AutoPauseTimeoutSeconds": float64(600)},
		Distros:    map[string]bool{"Ubuntu": false, "Arch": true},
		WSL:        &WSL{Processors: "8", Memory: "12"},
		Daemon:     &daemon,
		StartAgain: true,
	}
	var out bytes.Buffer
	if err := m.Apply(context.Background(), c, distros, &out); err != nil {
		t.Fatal(err)
	}
	if want := []string{"stop", "wsl", "start", "containers b,a"}; !reflect.DeepEqual(f.did, want) {
		t.Errorf("did %v, want %v", f.did, want)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(read(t, m.Paths.Store)), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"AnalyticsEnabled": true, "AutoStart": true, "AutoPauseTimeoutSeconds": 600.0, "MemoryMiB": 2048.0,
		"EnableIntegrationWithDefaultWslDistro": false, "IntegratedWslDistros": []any{"Debian", "Arch"},
		// What Docker wrote as it quit is kept, and what the app does not know.
		"LastLoginDate": 7.0, "SomethingNew": map[string]any{"a": []any{1.0, 2.0}, "b": "<&>"},
		"OpenUIOnStartupDisabled": false, "WslEngineEnabled": true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("store:\n%v\nwant\n%v", got, want)
	}
	if got := read(t, m.Paths.WSL); got != "[wsl2]\nprocessors=8\nmemory=12GB\n" {
		t.Errorf(".wslconfig %q", got)
	}
	if got := read(t, m.Paths.Daemon); got != daemon+"\n" {
		t.Errorf("daemon.json %q", got)
	}
	backups, _ := filepath.Glob(filepath.Join(m.Paths.Backups, "*", "settings-store.json"))
	if len(backups) != 1 || !strings.Contains(read(t, backups[0]), `"AutoStart": false`) {
		t.Errorf("backups %v", backups)
	}
}

func TestApplyWhileStopped(t *testing.T) {
	m, f := testManager(t)
	f.running = false
	if err := m.Apply(context.Background(), Change{Settings: map[string]any{"AutoStart": true}, StartAgain: true}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(f.did) != 0 {
		t.Errorf("did %v", f.did)
	}
	if !strings.Contains(read(t, m.Paths.Store), `"AutoStart": true`) {
		t.Error("not written")
	}
}

func TestNothingStopsForAMistake(t *testing.T) {
	bad, list := `{"a": 1,}`, `[1]`
	for name, c := range map[string]Change{
		"nothing":          {},
		"unknown setting":  {Settings: map[string]any{"LicenseTermsVersion": 1.0}},
		"not for WSL":      {Settings: map[string]any{"MemoryMiB": 4096.0}},
		"type":             {Settings: map[string]any{"AutoStart": "yes"}},
		"range":            {Settings: map[string]any{"AutoPauseTimeoutSeconds": 5.0}},
		"fraction":         {Settings: map[string]any{"AutoPauseTimeoutSeconds": 40.5}},
		"choice":           {Settings: map[string]any{"ProxyHTTPMode": "other"}},
		"subnet":           {Settings: map[string]any{"VpnkitCIDR": "192.168.65.7/24"}},
		"proxy":            {Settings: map[string]any{"OverrideProxyHTTP": "proxy:3128"}},
		"daemon":           {Daemon: &bad},
		"daemon not a map": {Daemon: &list},
		"memory":           {WSL: &WSL{Memory: "64GB"}},
		"memory size":      {WSL: &WSL{Memory: "lots"}},
		"processors":       {WSL: &WSL{Processors: "17"}},
	} {
		m, f := testManager(t)
		if err := m.Apply(context.Background(), c, distros, io.Discard); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if len(f.did) != 0 || read(t, m.Paths.Store) != storeText {
			t.Errorf("%s: did %v", name, f.did)
		}
	}
}

func TestDockerComesBack(t *testing.T) {
	c := Change{Settings: map[string]any{"AutoStart": true}, StartAgain: true}

	// It does not stop: nothing is written.
	m, f := testManager(t)
	f.stopErr = errors.New("still runs")
	if err := m.Apply(context.Background(), c, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("got %v", err)
	}
	if read(t, m.Paths.Store) != storeText {
		t.Error("written though Docker runs")
	}

	// The files cannot be backed up: it is started again, nothing written.
	m, f = testManager(t)
	os.WriteFile(m.Paths.Backups, nil, 0o644)
	if err := m.Apply(context.Background(), c, nil, io.Discard); err == nil {
		t.Error("no error")
	}
	if want := []string{"stop", "start", "containers b,a"}; !reflect.DeepEqual(f.did, want) || strings.Contains(read(t, m.Paths.Store), `"AutoStart": true`) {
		t.Errorf("did %v", f.did)
	}

	// Cancelled while it stops: started again, nothing written.
	m, f = testManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.Apply(ctx, c, nil, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if !f.running || strings.Contains(read(t, m.Paths.Store), `"AutoStart": true`) {
		t.Errorf("did %v", f.did)
	}

	// It does not answer with the new settings: the error says where the old ones are.
	m, f = testManager(t)
	f.startOK = false
	if err := m.Apply(context.Background(), c, nil, io.Discard); err == nil || !strings.Contains(err.Error(), m.Paths.Backups) {
		t.Errorf("got %v", err)
	}
}

func TestRead(t *testing.T) {
	m, _ := testManager(t)
	os.WriteFile(m.Paths.WSL, []byte("[wsl2]\r\nMemory = 8GB\r\n"), 0o644)
	s, err := m.Read(context.Background(), distros)
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]Field{}
	for _, g := range s.Groups {
		for _, f := range g.Fields {
			fields[f.Key] = f
		}
	}
	if f := fields["AnalyticsEnabled"]; f.Value != true || !f.Set {
		t.Errorf("%+v", f)
	}
	if f := fields["AutoPauseTimeoutSeconds"]; f.Value != int64(300) || f.Set {
		t.Errorf("%+v", f)
	}
	if _, ok := fields["MemoryMiB"]; ok {
		t.Error("the VM's memory is shown with WSL")
	}
	if !s.WSLEngine || s.WSL.Memory != "8GB" || s.WSL.Processors != "" {
		t.Errorf("wsl %+v", s.WSL)
	}
	on := []bool{s.Distros[0].On, s.Distros[1].On, s.Distros[2].On}
	if !reflect.DeepEqual(on, []bool{true, true, false}) {
		t.Errorf("distros %+v", s.Distros)
	}
	if !s.DaemonWritable && s.Daemon != "" {
		t.Error("daemon.json")
	}
}

func TestOlderFile(t *testing.T) {
	st, err := parseStore([]byte("\ufeff"+`{"autoStart": false, "vpnkitCIDR": "10.0.0.0/24"}`), true)
	if err != nil {
		t.Fatal(err)
	}
	st.set("AutoStart", true)
	st.set("VpnkitCIDR", "10.1.0.0/24")
	st.set("UseResourceSaver", false)
	data, _ := st.bytes()
	if want := "{\n  \"autoStart\": true,\n  \"useResourceSaver\": false,\n  \"vpnkitCIDR\": \"10.1.0.0/24\"\n}\n"; string(data) != want {
		t.Errorf("%s", data)
	}
}

func TestDiskLimitIsOnlyRaised(t *testing.T) {
	m, _ := testManager(t)
	m.os = "darwin"
	os.WriteFile(m.Paths.Store, []byte(`{"DiskSizeMiB": 65536}`), 0o644)
	if err := m.Check(Change{Settings: map[string]any{"DiskSizeMiB": 32768.0}}, nil); err == nil {
		t.Error("made smaller")
	}
	if err := m.Check(Change{Settings: map[string]any{"DiskSizeMiB": 131072.0}}, nil); err != nil {
		t.Error(err)
	}
}

func TestEditWSL(t *testing.T) {
	for _, c := range []struct {
		name, in string
		w        WSL
		want     string
	}{
		{"new file", "", WSL{Memory: "8GB"}, "[wsl2]\nmemory=8GB\n"},
		{"the rest stays", "# mine\r\n[wsl2]\r\nMemory=4GB\r\nnetworkingMode=mirrored\r\nswap=0\r\n\r\n[experimental]\r\nsparseVhd=true\r\n",
			WSL{Processors: "4", Memory: "8GB"}, "# mine\r\n[wsl2]\r\nprocessors=4\r\nmemory=8GB\r\nnetworkingMode=mirrored\r\n\r\n[experimental]\r\nsparseVhd=true\r\n"},
		{"no section", "[experimental]\nmemory=1\n", WSL{Swap: "0"}, "[experimental]\nmemory=1\n\n[wsl2]\nswap=0\n"},
		{"back to the defaults", "[wsl2]\nmemory=8GB\n", WSL{}, "[wsl2]\n"},
	} {
		if got := editWSL(c.in, c.w); got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", c.name, got, c.want)
		}
		if got := parseWSL(editWSL(c.in, c.w)); got != c.w {
			t.Errorf("%s: read back %+v", c.name, got)
		}
	}
}

func TestParseDistros(t *testing.T) {
	list := "  NAME              STATE           VERSION\r\n* docker-desktop    Running         2\r\n  Ubuntu-24.04      Running         2\r\n  Old               Stopped         1\r\n  Arch              Stopped         2\r\n  rihtim-engine     Running         2\r\n"
	got := parseDistros(list, "docker-desktop\r\nUbuntu-24.04\r\n")
	want := []Distro{{Name: "Ubuntu-24.04", Running: true}, {Name: "Arch"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestQuit(t *testing.T) {
	defer func(d time.Duration) { quitGrace = d }(quitGrace)
	quitGrace = 50 * time.Millisecond
	never := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	up := func() bool { return true }

	// The command stays there though the app is gone, as DockerCli -Shutdown does: not waited for.
	var gone atomic.Bool
	ended := make(chan struct{})
	start := time.Now()
	err := quit(context.Background(), time.Minute, func(ctx context.Context) error {
		gone.Store(true)
		defer close(ended)
		return never(ctx)
	}, func() bool { return !gone.Load() })
	if err != nil || time.Since(start) > 10*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the command is left running")
	}

	// It fails because the app went away under it.
	gone.Store(false)
	if err := quit(context.Background(), time.Minute, func(context.Context) error { gone.Store(true); return errors.New("pipe closed") }, func() bool { return !gone.Load() }); err != nil {
		t.Error(err)
	}
	// It fails and the app stays.
	if err := quit(context.Background(), time.Minute, func(context.Context) error { return errors.New("refused") }, up); err == nil || err.Error() != "refused" {
		t.Errorf("got %v", err)
	}
	// The app does not quit in time.
	if err := quit(context.Background(), 100*time.Millisecond, never, up); err == nil || !strings.Contains(err.Error(), "still runs") {
		t.Errorf("got %v", err)
	}
}
