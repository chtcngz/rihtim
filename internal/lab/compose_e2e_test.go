package lab

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestComposeRestoredWorkspace(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	d := engine{run.DockerEnv()}
	if _, e := d.query(ctx, "compose", "version"); e != nil {
		t.Skip("Compose unavailable")
	}
	if _, e := d.query(ctx, "image", "inspect", "alpine:3.20"); e != nil {
		t.Skip("no cached Alpine 3.20")
	}
	root := t.TempDir()
	project := fmt.Sprintf("rihtim-lab-%d", time.Now().UnixNano())
	for name, b := range map[string]string{
		"rihtim.yaml": "project: " + project + "\ncompose:\n  files: [compose.yaml]\n",
		"compose.yaml": `services:
  client:
    image: alpine:3.20
    network_mode: none
    command: ["sleep", "180"]
    environment:
      LAB_SECRET: confidential
    volumes:
      - data:/data
volumes:
  data: {}
`,
	} {
		if e := os.WriteFile(filepath.Join(root, name), []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
	}
	load := func(dir string) *config.Config {
		c, e := config.Load(dir)
		if e != nil {
			t.Fatal(e)
		}
		if !strings.HasPrefix(c.Project, "rihtim-lab-") && !strings.HasPrefix(c.Project, "recovery-") {
			t.Fatal("unexpected project")
		}
		return c
	}
	compose := func(c *config.Config, args ...string) string {
		t.Helper()
		cmd := run.Command(ctx, "docker", append(c.ComposeArgs(), args...)...)
		cmd.Env = d.env
		cmd.Dir = c.Root
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatal(args, e, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	start := func(c *config.Config) {
		t.Cleanup(func() {
			clean, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			if _, e := d.query(clean, append(c.ComposeArgs(), "down", "-v", "--timeout", "1")...); e != nil {
				t.Error(e)
			}
		})
		compose(c, "up", "-d", "--pull", "never")
	}
	c := load(root)
	start(c)
	rows, e := Compare(ctx, c, state.State{}, "client", "", true)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), "confidential") {
		t.Fatal("runtime secret leaked")
	}
	found := false
	for _, v := range rows {
		if v.Key == "LAB_SECRET" && v.Comparison == "equal" {
			found = true
		}
	}
	if !found {
		t.Fatal("runtime environment mismatch", rows)
	}
	store := ArchiveStore{t.TempDir()}
	valid := func() error { return nil }
	if _, e = store.Capture(ctx, c, true, valid); e == nil {
		t.Fatal("accepted live volume")
	}
	compose(c, "exec", "-T", "client", "sh", "-ec", "echo sample > /data/proof")
	compose(c, "stop", "--timeout", "1")
	m, e := store.Capture(ctx, c, true, valid)
	if e != nil {
		t.Fatal(e)
	}
	cloned, e := store.Fork(ctx, c.Root, c.Project, m.ID, valid)
	if e != nil {
		t.Fatal(e)
	}
	other := load(cloned)
	if other.Project == project {
		t.Fatal("reused original project")
	}
	start(other)
	if got := compose(other, "exec", "-T", "client", "cat", "/data/proof"); got != "sample" {
		t.Fatal("restored Compose did not attach recovered volume", got)
	}
}
