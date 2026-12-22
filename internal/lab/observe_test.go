package lab

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSchemaResolution(t *testing.T) {
	b, e := expandPaths(`{"paths":{"/demo":{"post":{"requestBody":{"$ref":"#/components/requestBodies/data"}}}},"components":{"requestBodies":{"data":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/a~1b"}}}}},"schemas":{"a/b":{"allOf":[{"type":"object","properties":{"child":{"$ref":"#/components/schemas/a~1b"}}}],"example":{"$ref":"literal"}}}}}`)
	if e != nil || !strings.Contains(string(b), "x-rihtim-recursive") || !strings.Contains(string(b), "literal") {
		t.Fatal(e, string(b))
	}
	for _, ref := range []string{"https://remote/schema", "#/missing"} {
		if _, e = expandPaths(fmt.Sprintf(`{"paths":{"test":{"$ref":%q}}}`, ref)); e == nil {
			t.Fatal("accepted", ref)
		}
	}
}
func TestDockerObservations(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	d := engine{run.DockerEnv()}
	if _, e := d.query(ctx, "image", "inspect", "alpine:3.20"); e != nil {
		t.Skip("no cached Alpine")
	}
	if _, e := d.query(ctx, "compose", "version"); e != nil {
		t.Skip("no compose")
	}
	root := t.TempDir()
	proj := fmt.Sprintf("rihtim-lab-%d", time.Now().UnixNano())
	c := &config.Config{Root: root, Project: proj, Compose: &config.ComposeProject{}, Services: config.Services{
		{Name: "server", Port: 8888}, {Name: "client", Env: config.Pairs{{Key: "MODE", Value: "before"}}},
	}}
	file := `services:
  server:
    image: alpine:3.20
    command: ["nc","-lk","-p","8888","-e","/bin/cat"]
  client:
    image: alpine:3.20
    environment:
      MODE: before
    command: ["sleep","120"]
networks:
  default:
    internal: true
`
	if e := os.WriteFile(filepath.Join(root, "compose.yaml"), []byte(file), 0600); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		clean, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		if _, e := d.query(clean, append(c.ComposeArgs(), "down", "--timeout", "1")...); e != nil {
			t.Error(e)
		}
	})
	if _, e := d.query(ctx, append(c.ComposeArgs(), "up", "-d", "--pull", "never")...); e != nil {
		t.Fatal(e)
	}
	ms, e := d.members(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	client, e := unique(ms, "client")
	if e != nil {
		t.Fatal(e)
	}
	report := fmt.Sprintf(`{"Service":"client","At":%q,"Values":{"MODE":"after","PRIVATE":"secret-value"}}`, time.Now().UTC().Format(time.RFC3339Nano))
	if _, e = d.query(ctx, "exec", client.ID, "sh", "-ec", `mkdir -p /run/rihtim; printf %s "$1" >/run/rihtim/environment.json`, "sh", report); e != nil {
		t.Fatal(e)
	}
	rows, e := Report(ctx, c, state.State{}, "client")
	data, _ := json.Marshal(rows)
	if e != nil || len(rows) != 2 || rows[0].Comparison != "different" || strings.Contains(string(data), "secret-value") {
		t.Fatal(rows, e)
	}
	if _, e = d.query(ctx, "exec", "-d", client.ID, "sh", "-c", "sleep 25 | nc server 8888"); e != nil {
		t.Fatal(e)
	}
	time.Sleep(350 * time.Millisecond)
	links, e := Observe(ctx, c, "client")
	if e != nil || len(links) != 1 || links[0].Target != "server" || links[0].Port != 8888 {
		raw, _ := d.query(ctx, "exec", client.ID, "cat", "/proc/net/tcp", "/proc/net/tcp6")
		t.Log(ms, raw)
		t.Fatal(links, e)
	}
	t.Run("relay", func(t *testing.T) {
		arch, _ := d.query(ctx, "image", "inspect", "--format", "{{.Architecture}}", "alpine:3.20")
		if _, e := relayFiles.ReadFile("relaybin/linux-" + arch); e != nil {
			t.Skip("build native relay before Docker test")
		}
		var p Proxy
		defer p.Stop()
		s, e := p.StartDocker(ctx, c, "server", 8888, Fault{Source: "client", Docker: true, Seconds: 20, DelayMS: 250, KiB: 64})
		if e != nil {
			t.Fatal(e)
		}
		start := time.Now()
		got, e := d.query(ctx, "exec", client.ID, "sh", "-ec", "echo hello | nc -w 2 127.0.0.1 "+strings.TrimPrefix(s.Address, "127.0.0.1:"))
		if e != nil || got != "hello" || time.Since(start) < 250*time.Millisecond {
			t.Fatal(got, e)
		}
		p.Stop()
		if _, e = d.query(ctx, "exec", client.ID, "nc", "-z", "-w", "2", "127.0.0.1", strings.TrimPrefix(s.Address, "127.0.0.1:")); e == nil {
			t.Fatal("relay still active")
		}
	})
}
