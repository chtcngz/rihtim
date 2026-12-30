package docker

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestContextManagerCRUD(t *testing.T) {
	path := filepath.Join(t.TempDir(), "contexts.json")
	m := NewContextManager(path)

	list := m.List()
	if len(list) != 1 || list[0].ID != ContextLocal || !list[0].Builtin {
		t.Fatalf("unexpected initial contexts: %+v", list)
	}
	if err := m.Delete(ContextLocal); err == nil {
		t.Fatal("expected error deleting builtin local context")
	}

	var changedTo string
	m.OnChange(func(c DockerContext) { changedTo = c.ID })

	prod, err := m.Upsert(DockerContext{
		Name:        "Prod VM",
		Host:        "ssh://deploy@10.0.0.10",
		Environment: "production",
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if prod.Type != ContextSSH || prod.RemoteSocket != "/var/run/docker.sock" {
		t.Fatalf("normalized prod context: %+v", prod)
	}

	if _, err := m.Switch(prod.ID); err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if changedTo != prod.ID {
		t.Fatalf("OnChange got %q, want %q", changedTo, prod.ID)
	}

	// Reload from disk and verify persistence.
	m2 := NewContextManager(path)
	if m2.ActiveID() != prod.ID {
		t.Fatalf("reloaded ActiveID = %q, want %q", m2.ActiveID(), prod.ID)
	}

	if err := m2.Delete(prod.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if m2.ActiveID() != ContextLocal {
		t.Fatalf("expected fallback to local after deleting active context, got %q", m2.ActiveID())
	}
}

func TestClientHostAndCLIEnv(t *testing.T) {
	clSSH := NewClient(DockerContext{ID: "p", Name: "Prod", Host: "ssh://ubuntu@192.168.1.50:2222", Type: ContextSSH})
	if got := clSSH.HostAddress(); got != "192.168.1.50" {
		t.Fatalf("ssh HostAddress = %q", got)
	}
	defer clSSH.Close()
	// The command uses the client's own login, not one of its own for each request.
	if env := strings.Join(clSSH.CLIEnv(), ";"); !strings.Contains(env, "DOCKER_HOST=unix://") && !strings.Contains(env, "DOCKER_HOST=npipe://") {
		t.Fatalf("ssh CLIEnv = %q", env)
	}

	clTLS := NewClient(DockerContext{
		ID:          "tls",
		Name:        "TLS",
		Host:        "tcp+tls://docker.example.com:2376",
		Type:        ContextTCPTLS,
		TLSCertPath: "/etc/docker/certs/cert.pem",
		TLSVerify:   true,
	})
	if got := clTLS.HostAddress(); got != "docker.example.com" {
		t.Fatalf("tls HostAddress = %q", got)
	}
	env := strings.Join(clTLS.CLIEnv(), ";")
	if !strings.Contains(env, "DOCKER_HOST=tcp://docker.example.com:2376") || !strings.Contains(env, "DOCKER_TLS_VERIFY=1") {
		t.Fatalf("tls CLIEnv = %q", env)
	}
	// Without the check of its certificate the engine still speaks TLS: docker is told so, or it would
	// "send an HTTP request to an HTTPS server".
	unchecked := NewClient(DockerContext{Host: "tcp+tls://docker.example.com:2376", Type: ContextTCPTLS, TLSCertPath: "/etc/docker/certs/cert.pem"})
	if env := unchecked.CLIEnv(); !slices.Contains(env, "DOCKER_TLS=1") || slices.Contains(env, "DOCKER_TLS=") {
		t.Fatalf("unchecked tls CLIEnv = %q", env)
	}
}

func TestClientAPIAndCollector(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_ping":
			_, _ = w.Write([]byte("OK"))
		case "/info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Name": "prod-node", "ServerVersion": "27.1.1", "OperatingSystem": "Ubuntu 24.04",
				"NCPU": 4, "MemTotal": int64(8 << 30), "LoggingDriver": "json-file",
			})
		case "/containers/json":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"Id": "abc123456789", "Names": []string{"/api"}, "Image": "api:latest",
					"State": "running", "Status": "Up 2 minutes (unhealthy)",
					"Labels": map[string]string{"com.docker.compose.project": "dm-dev", "com.docker.compose.service": "api"},
					"SizeRw": 1024000, "SizeRootFs": 50000000,
				},
				{
					"Id": "old999999999", "Names": []string{"/kafka-lab"}, "Image": "apache/kafka",
					"State": "exited", "Status": "Exited (0) 2 months ago",
					"Labels": map[string]string{"com.docker.compose.project": "kafka-lab", "com.docker.compose.service": "kafka"},
				},
			})
		case "/containers/abc123456789/json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id": "abc123456789", "Name": "/api", "RestartCount": 4,
				"Config":     map[string]any{"User": "", "Labels": map[string]string{"com.docker.compose.project": "dm-dev"}},
				"HostConfig": map[string]any{"Privileged": false, "LogConfig": map[string]any{"Type": "json-file", "Config": map[string]string{}}},
				"State": map[string]any{
					"Running": true, "Restarting": false, "OOMKilled": true, "ExitCode": 137,
					"StartedAt": time.Now().Add(-1 * time.Minute).Format(time.RFC3339),
					"Health":    map[string]any{"Status": "unhealthy"},
				},
			})
		case "/containers/old999999999/json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id": "old999999999", "Name": "/kafka-lab", "RestartCount": 0,
				"Config":     map[string]any{"User": "", "Labels": map[string]string{"com.docker.compose.project": "kafka-lab"}},
				"HostConfig": map[string]any{"Privileged": false, "LogConfig": map[string]any{"Type": "json-file", "Config": map[string]string{}}, "PortBindings": map[string]any{"9092/tcp": []any{map[string]string{"HostPort": "9092"}}}},
				"State": map[string]any{
					"Running": false, "Restarting": false, "OOMKilled": false, "ExitCode": 0,
					"Health": map[string]any{"Status": "unhealthy"},
				},
			})
		case "/containers/abc123456789/stats":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "abc123456789", "name": "/api",
				"cpu_stats":    map[string]any{"cpu_usage": map[string]any{"total_usage": 200000000}, "system_cpu_usage": 2000000000, "online_cpus": 4},
				"precpu_stats": map[string]any{"cpu_usage": map[string]any{"total_usage": 100000000}, "system_cpu_usage": 1000000000},
				"memory_stats": map[string]any{"usage": 52428800, "limit": 1073741824, "stats": map[string]any{"inactive_file": 2428800}},
				"pids_stats":   map[string]any{"current": 12},
			})
		case "/system/df":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Images": []any{}, "Containers": []any{}, "Volumes": []any{}, "BuildCache": []any{},
			})
		case "/containers/abc123456789/logs":
			msg := "2026-12-11T00:00:00Z hello\n"
			hdr := make([]byte, 8)
			hdr[0] = 1
			binary.BigEndian.PutUint32(hdr[4:8], uint32(len(msg)))
			_, _ = w.Write(hdr)
			_, _ = w.Write([]byte(msg))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	ctxCfg, err := mgr.Upsert(DockerContext{
		Name:        "Mock",
		Host:        "tcp://" + strings.TrimPrefix(srv.URL, "http://"),
		Type:        ContextTCP,
		Environment: "staging",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Switch(ctxCfg.ID); err != nil {
		t.Fatal(err)
	}

	cl := mgr.ActiveClient()
	res := cl.Ping(context.Background())
	if !res.OK || res.Version != "27.1.1" {
		t.Fatalf("Ping failed: %+v", res)
	}
	logs, err := cl.ContainerLogsAPI(context.Background(), "abc123456789", 50)
	if err != nil || strings.TrimSpace(logs) != "2026-12-11T00:00:00Z hello" {
		t.Fatalf("logs = %q, err = %v", logs, err)
	}

	col := NewStatsCollector(mgr, time.Hour)
	col.collectOnce(context.Background())
	snap := col.Latest()
	if snap.Error != "" {
		t.Fatalf("snap error: %s", snap.Error)
	}
	if len(snap.Containers) != 2 || !snap.Containers[0].OOMKilled || !snap.Containers[0].CrashLoop {
		t.Fatalf("unexpected container alerts: %+v", snap.Containers)
	}
	// Ended with 0, a server was stopped; the other one publishes nothing.
	if snap.Containers[0].Serves || !snap.Containers[1].Serves {
		t.Errorf("serves: %v, %v", snap.Containers[0].Serves, snap.Containers[1].Serves)
	}
	if len(snap.Health.Unhealthy) != 1 || snap.Health.TotalAlerts != 3 {
		t.Fatalf("expected 1 running unhealthy and 3 total alerts (exited unhealthy ignored), got %+v", snap.Health)
	}
	if len(snap.Stats) != 1 || snap.Stats[0].Memory != 50000000 || snap.Stats[0].PIDs != 12 {
		t.Fatalf("unexpected stats: %+v", snap.Stats)
	}
	if len(snap.TopDisk) != 1 || snap.TopDisk[0].WritableSize != 1024000 {
		t.Fatalf("unexpected topDisk: %+v", snap.TopDisk)
	}

	// Verify SSE stream sends initial snapshot.
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/metrics", nil).WithContext(sseCtx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		StreamHandler(col, nil).ServeHTTP(rec, req)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	sseCancel()
	<-done
	sc := bufio.NewScanner(strings.NewReader(rec.Body.String()))
	foundEvent := false
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "event: snapshot") {
			foundEvent = true
			break
		}
	}
	if !foundEvent {
		t.Fatalf("expected SSE snapshot event, got:\n%s", rec.Body.String())
	}
}
