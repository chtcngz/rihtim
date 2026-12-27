package guardrails

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestCheckLogRotation(t *testing.T) {
	dir := t.TempDir()
	daemonPath, daemonKnown := filepath.Join(dir, "daemon.json"), true

	ctxMgr := docker.NewContextManager(filepath.Join(dir, "contexts.json"))
	mgr := NewManager(filepath.Join(dir, "guardrails.json"), ctxMgr, nil)
	mgr.SetHooks(Hooks{Daemon: func(*docker.Info) ([]byte, bool) {
		data, _ := os.ReadFile(daemonPath)
		return data, daemonKnown
	}})

	// Missing daemon.json and unbounded running container -> warning.
	ins := []docker.ContainerInspectSummary{
		{ID: "c1", Name: "api", Running: true, LogDriver: "json-file", LogOpts: map[string]string{}},
	}
	st := mgr.CheckLogRotation(context.Background(), nil, ins, &docker.Info{LoggingDriver: "json-file"})
	if st.Configured || st.UnboundedContainers != 1 {
		t.Fatalf("expected unconfigured with 1 unbounded, got %+v", st)
	}

	// Configured daemon.json and container with max-size -> ok.
	if err := os.WriteFile(daemonPath, []byte(`{"log-driver":"json-file","log-opts":{"max-size":"10m","max-file":"3"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ins[0].LogOpts = map[string]string{"max-size": "10m", "max-file": "3"}
	st2 := mgr.CheckLogRotation(context.Background(), nil, ins, &docker.Info{LoggingDriver: "json-file"})
	if !st2.Configured || st2.MaxSize != "10m" || st2.MaxFile != "3" {
		t.Fatalf("expected configured log rotation, got %+v", st2)
	}

	// What is in it is not known (an engine in WSL, not read yet): nothing is claimed of it.
	daemonKnown = false
	if st := mgr.CheckLogRotation(context.Background(), nil, nil, &docker.Info{LoggingDriver: "json-file"}); !st.Configured || st.Warning != "" {
		t.Fatalf("a file that was not read is said to lack it: %+v", st)
	}
}

func TestAutoPruneThresholdAndExecute(t *testing.T) {
	pruned := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/system/df":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Images": []map[string]any{
					{"Id": "img1", "RepoTags": []string{"<none>:<none>"}, "Size": int64(6_000_000_000), "SharedSize": int64(0), "Containers": 0},
				},
				"BuildCache": []map[string]any{
					{"Size": int64(5_500_000_000), "InUse": false, "Shared": false},
				},
			})
		case "/images/prune":
			pruned = append(pruned, "images")
			_ = json.NewEncoder(w).Encode(map[string]any{"SpaceReclaimed": int64(6_000_000_000)})
		case "/build/prune":
			pruned = append(pruned, "build-cache")
			_ = json.NewEncoder(w).Encode(map[string]any{"SpaceReclaimed": int64(5_500_000_000)})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	ctxMgr := docker.NewContextManager(filepath.Join(dir, "contexts.json"))
	c, err := ctxMgr.Upsert(docker.DockerContext{Name: "Mock", Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://"), Type: docker.ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = ctxMgr.Switch(c.ID)

	mgr := NewManager(filepath.Join(dir, "guardrails.json"), ctxMgr, nil)
	var audited string
	var asked []bool
	mgr.SetHooks(Hooks{
		OnAudit:  func(action, target, status, detail string) { audited = action + ":" + status },
		OnNotify: func(_, _, _ string, byPerson bool) { asked = append(asked, byPerson) },
	})

	res, err := mgr.RunAutoPrune(context.Background(), false)
	if err != nil {
		t.Fatalf("RunAutoPrune: %v", err)
	}
	if !res.Triggered || res.FreedBytes != 11_500_000_000 || len(pruned) != 2 {
		t.Fatalf("unexpected auto-prune result: %+v pruned=%v", res, pruned)
	}
	if audited != "auto_prune:ok" {
		t.Fatalf("expected audit hook call, got %q", audited)
	}
	// The one a person ran is marked, as the window shows its end itself; the scheduled one is not.
	cfg := mgr.Config()
	cfg.AutoPrune.Enabled, cfg.AutoPrune.LastRun = true, time.Time{}
	mgr.cfg = cfg
	mgr.autoPruneIfDue(context.Background())
	if len(asked) != 2 || !asked[0] || asked[1] {
		t.Fatalf("notices, asked for: %v, want [true false]", asked)
	}
}

func TestCrashEventWebhookAndSuppression(t *testing.T) {
	var payloads []string
	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		payloads = append(payloads, string(b))
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	dir := t.TempDir()
	ctxMgr := docker.NewContextManager(filepath.Join(dir, "contexts.json"))
	mgr := NewManager(filepath.Join(dir, "guardrails.json"), ctxMgr, nil)
	_, err := mgr.SaveConfig(Config{
		LogRotationCheck: true,
		AutoPrune:        DefaultConfig().AutoPrune,
		CrashAlert: CrashAlertConfig{
			Enabled:         true,
			WebhookURL:      wh.URL,
			Format:          "slack",
			Groups:          []string{"core"},
			CooldownSeconds: 60,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetHooks(Hooks{ResolveGroup: func(svc string) string {
		if svc == "postgres" {
			return "core"
		}
		return "apps"
	}})

	// Non-core group should be ignored.
	mgr.handleDockerEvent(context.Background(), ctxMgr.Active(), "die", "c-app", map[string]string{
		"name": "web", "com.docker.compose.service": "web", "exitCode": "1",
	})
	mgr.alerts.Wait()
	if len(payloads) != 0 {
		t.Fatalf("expected non-core container not to trigger webhook, got %v", payloads)
	}

	// User-stopped core container should be suppressed.
	mgr.MarkUserAction("c-db-stopped")
	mgr.handleDockerEvent(context.Background(), ctxMgr.Active(), "die", "c-db-stopped", map[string]string{
		"name": "postgres", "com.docker.compose.service": "postgres", "exitCode": "137",
	})
	mgr.alerts.Wait()
	if len(payloads) != 0 {
		t.Fatalf("expected user-stopped container to be suppressed, got %v", payloads)
	}

	// Unexpected crash of core service -> webhook delivered.
	mgr.handleDockerEvent(context.Background(), ctxMgr.Active(), "oom", "c-db-crash", map[string]string{
		"name": "postgres", "com.docker.compose.service": "postgres",
	})
	mgr.alerts.Wait()
	if len(payloads) != 1 || !strings.Contains(payloads[0], "postgres") || !strings.Contains(payloads[0], `"text"`) {
		t.Fatalf("expected Slack webhook payload, got %v", payloads)
	}
}

// Refused by the gate, the scheduled auto-prune reaches no engine and stays due.
func TestScheduledAutoPruneAsksTheGate(t *testing.T) {
	held, calls := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; held != 1 {
			t.Errorf("gate held %d times during the run", held)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{})
	}))
	defer srv.Close()
	dir := t.TempDir()
	ctxMgr := docker.NewContextManager(filepath.Join(dir, "contexts.json"))
	c, err := ctxMgr.Upsert(docker.DockerContext{Name: "Mock", Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://"), Type: docker.ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = ctxMgr.Switch(c.ID)
	mgr := NewManager(filepath.Join(dir, "guardrails.json"), ctxMgr, nil)
	cfg := mgr.Config()
	cfg.AutoPrune.Enabled = true
	if _, err = mgr.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	mgr.SetGate(func() (func(), error) { return nil, errors.New("restore in progress") })
	mgr.autoPruneIfDue(t.Context())
	if calls != 0 || !mgr.Config().AutoPrune.LastRun.IsZero() {
		t.Fatalf("ran against the gate: %d calls", calls)
	}
	mgr.SetGate(func() (func(), error) { held++; return func() { held-- }, nil })
	mgr.autoPruneIfDue(t.Context())
	if calls == 0 || held != 0 || mgr.Config().AutoPrune.LastRun.IsZero() {
		t.Fatalf("not run once let through: %d calls, held %d", calls, held)
	}
}
