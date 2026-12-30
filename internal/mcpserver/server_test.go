package mcpserver

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/chtcngz/rihtim/internal/bundle"
	"github.com/chtcngz/rihtim/internal/stack"
)

func connect(t *testing.T, open func(string) (*stack.Stack, error)) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	there, here := mcp.NewInMemoryTransports()
	ss, err := New(Options{Version: "test", Open: open}).Connect(ctx, there, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, here, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close(); ss.Wait() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(name, err)
	}
	return r.Content[0].(*mcp.TextContent).Text, r.IsError
}

// A tool that changes something needs a decision of its own: none slips in here.
func TestEveryToolOnlyReads(t *testing.T) {
	cs := connect(t, nil)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(list.Tools) != 5 {
		t.Fatal(err, len(list.Tools))
	}
	for _, tool := range list.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not told to be read-only", tool.Name)
		}
	}
}

func TestNoWorkspaceIsAnAnswer(t *testing.T) {
	cs := connect(t, func(string) (*stack.Stack, error) { return nil, errors.New("give one of these: shop") })
	if text, bad := call(t, cs, "workspace_status", nil); !bad || !strings.Contains(text, "shop") {
		t.Error(bad, text)
	}
}

func workspaceIn(t *testing.T) *stack.Stack {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		"docker-compose.yml": `services:
  api:
    image: alpine
    environment: {DB_PASSWORD: Wrong-Word-91, KEY: "${API_KEY}", MAIL_PASSWORD: cokgizli}
    command: ["sh","-c","echo password authentication failed for x with Wrong-Word-91 and $$KEY cokgizli; exit 1"]
`,
		".env":        "API_KEY=Right-Word-77\n",
		"rihtim.yaml": "project: rihtim-mcp-test\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A password given on the Switch tab is in Rıhtım's own state, not in a file of the workspace.
func TestSwitchTabsPasswordsAreKnown(t *testing.T) {
	s := workspaceIn(t)
	if err := s.SaveLocalRun("api", stack.LocalRunInput{LocalPort: 18123, Env: []stack.LocalEnvPair{{Key: "DB_PASSWORD", Value: "Local-Word-55"}}}); err != nil {
		t.Fatal(err)
	}
	clean := (&server{secrets: map[string]*bundle.Redactor{}}).cleaner(s)
	if text := clean.text("login failed with Local-Word-55"); strings.Contains(text, "Local-Word") {
		t.Error(text)
	}
}

func TestSettingsHaveNoPasswords(t *testing.T) {
	s := workspaceIn(t)
	cs := connect(t, func(string) (*stack.Stack, error) { return s, nil })
	text, bad := call(t, cs, "service_settings", map[string]any{"service": "api"})
	if bad || !strings.Contains(text, "image: alpine") || strings.Contains(text, "Wrong-Word") || strings.Contains(text, "cokgizli") {
		t.Error(text)
	}
	if text, bad = call(t, cs, "service_settings", map[string]any{"service": "nope"}); !bad {
		t.Error(text)
	}
}

func TestE2EAnswersFromARealContainer(t *testing.T) {
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("no Docker engine")
	}
	if exec.Command("docker", "image", "inspect", "alpine").Run() != nil {
		if out, err := exec.Command("docker", "pull", "alpine").CombinedOutput(); err != nil {
			t.Skip("the alpine image cannot be had: " + string(out))
		}
	}
	s := workspaceIn(t)
	t.Cleanup(func() {
		_ = exec.Command("docker", "compose", "-p", "rihtim-mcp-test", "down", "-t", "1").Run()
	})
	var out strings.Builder
	if err := s.Up(context.Background(), &out); err != nil {
		t.Fatal(err, out.String())
	}
	cs := connect(t, func(string) (*stack.Stack, error) { return s, nil })
	var why string
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if why, _ = call(t, cs, "why_not_working", nil); strings.Contains(why, "Cause") {
			break
		}
	}
	log, _ := call(t, cs, "service_log", map[string]any{"service": "api", "contains": "AUTHENTICATION"})
	if text, bad := call(t, cs, "why_not_working", map[string]any{"service": "ap"}); bad || !strings.Contains(text, "there are: api") || !strings.Contains(text, "Service: api") {
		t.Error(text)
	}
	status, _ := call(t, cs, "workspace_status", nil)
	if !strings.Contains(why, "refused its user name or password") || !strings.Contains(log, "[secret]") || !strings.Contains(status, "api: down") {
		t.Errorf("why:\n%s\nlog:\n%s\nstatus:\n%s", why, log, status)
	}
	for _, secret := range []string{"Wrong-Word-91", "Right-Word-77", "cokgizli"} {
		if strings.Contains(why+log+status, secret) {
			t.Errorf("%s went out:\n%s\n%s", secret, why, log)
		}
	}
}

// What a long error carries of secrets, at the start of a trace, deep in it and in a line of JSON.
func TestCleanAnError(t *testing.T) {
	s := workspaceIn(t)
	secrets := []string{"Wrong-Word-91", "Right-Word-77", "cokgizli", "Tr0ub4dor", "s3cr3t-pw", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.c2lnbmF0dXJlLXBhcnQtaGVyZQ", "AKIAIOSFODNN7EXAMPLE", "Zm9vOmJhckJhel9sb25n"}
	var trace []string
	trace = append(trace, "2026-12-30T20:41:00.100Z ERROR cannot open jdbc:postgresql://db:5432/shop?user=shop&password=Tr0ub4dor",
		"java.lang.IllegalStateException: login with Wrong-Word-91 was refused")
	for range 300 {
		trace = append(trace, "\tat com.example.Password.check(Password.java:12)")
	}
	trace = append(trace, "Caused by: a.b.X: postgres://shop:s3cr3t-pw@db:5432/shop, tried Right-Word-77 and cokgizli",
		`{"level":"error","authorization":"Bearer `+secrets[5]+`","msg":"şifre yanlış"}`,
		"aws "+secrets[6]+" Authorization: Basic "+secrets[7])
	text, n := Clean(s, strings.Join(trace, "\n"))
	for _, v := range secrets {
		if strings.Contains(text, v) {
			t.Errorf("%s is still there", v)
		}
	}
	for _, keep := range []string{"jdbc:postgresql://db:5432/shop", "java.lang.IllegalStateException", "Caused by: a.b.X", "@db:5432/shop", "şifre yanlış"} {
		if !strings.Contains(text, keep) {
			t.Errorf("%s is gone", keep)
		}
	}
	if strings.Count(text, "\tat com.example.Password.check(Password.java:12)\n") != 300 || strings.Count(text, "\n") != len(trace)-1 {
		t.Errorf("lines of the trace are not as they were: %s", strings.Join(strings.SplitN(text, "\n", 5)[:4], "\n"))
	}
	if n < len(secrets) {
		t.Errorf("%d were counted", n)
	}
	if again, n := Clean(s, text); again != text || n != 0 {
		t.Errorf("cleaned twice: %d more", n)
	}
}
