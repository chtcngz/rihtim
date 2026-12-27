package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The program as an AI tool starts it: nothing but the protocol may go to its output.
func TestMCPOverStdio(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "rihtim.exe")
	if out, err := exec.Command("go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for name, text := range map[string]string{
		"docker-compose.yml": "services:\n  api:\n    image: alpine\n    environment: {DB_PASSWORD: Wrong-Word-91}\n",
		"rihtim.yaml":        "project: rihtim-stdio-test\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.Command(exe, "mcp")
	cmd.Dir = dir
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "service_settings", Arguments: map[string]any{"service": "api"}})
	if err != nil {
		t.Fatal(err)
	}
	text := r.Content[0].(*mcp.TextContent).Text
	if r.IsError || !strings.Contains(text, "image: alpine") || strings.Contains(text, "Wrong-Word") {
		t.Error(text)
	}
}
