package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/chtcngz/rihtim/internal/askai"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

func aiApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		"docker-compose.yml": "services:\n  api:\n    image: busybox\n    environment:\n      DB_PASSWORD: Only-Rihtim-Knows-7\n",
		"rihtim.yaml":        "project: rihtim-ai-test\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &App{ctx: t.Context(), logs: map[string]context.CancelFunc{}, stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
}

var aiQuestion = askai.Question{Service: "api", Kind: "error", Title: "login failed password=Hidden-In-Log-3",
	Before: []string{"INFO başlıyor"}, Lines: []string{"ERROR login failed password=Hidden-In-Log-3", "\tat a.PasswordEncoder.x(PasswordEncoder.java:87)"}, After: []string{"INFO kapanıyor"}}

// fakeCLI puts a claude into PATH that keeps what it is asked.
func fakeCLI(t *testing.T, does string) (asked string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell script plays the CLI")
	}
	dir := t.TempDir()
	asked = filepath.Join(dir, "asked")
	script := "#!/bin/sh\ncat > '" + asked + ".part'; mv '" + asked + ".part' '" + asked + "'\n" + does + "\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return asked
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

// What the window shows as sent is what the CLI is given, to the letter, and no secret is in it.
func TestAskAISendsWhatItShows(t *testing.T) {
	a := aiApp(t)
	asked := fakeCLI(t, `echo '{"type":"result","subtype":"success","is_error":false,"result":"ok"}'`)
	if !a.AIReady() {
		t.Fatal("the CLI is not found")
	}
	sent, err := a.AskAI("ai-1", "", aiQuestion)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the CLI was not asked", func() bool { _, err := os.Stat(asked); return err == nil })
	if got, _ := os.ReadFile(asked); string(got) != sent.Text {
		t.Errorf("shown:\n%s\nsent:\n%s", sent.Text, got)
	}
	if strings.Contains(sent.Text, "Hidden-In-Log-3") || sent.Hidden != 1 {
		t.Errorf("%d hidden in\n%s", sent.Hidden, sent.Text)
	}
	for _, want := range []string{"Service: api\n", "INFO başlıyor", "PasswordEncoder.java:87", "INFO kapanıyor"} {
		if !strings.Contains(sent.Text, want) {
			t.Errorf("%q is not in\n%s", want, sent.Text)
		}
	}
	waitFor(t, "the question is not over", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.logs) == 0 })
}

// Looked at first, that text goes out and no other, though the service's state has changed since.
func TestAIPreviewIsWhatGoesOut(t *testing.T) {
	a := aiApp(t)
	asked := fakeCLI(t, `echo '{"type":"result","subtype":"success","is_error":false,"result":"ok"}'`)
	seen, err := a.AIPreview("ai-p", aiQuestion)
	if err != nil || strings.Contains(seen.Text, "Hidden-In-Log-3") || seen.Hidden != 1 {
		t.Fatalf("%+v, %v", seen, err)
	}
	if _, err := os.Stat(asked); err == nil {
		t.Fatal("it was sent before it was agreed to")
	}
	other := aiQuestion
	other.Lines = []string{"something else"}
	sent, err := a.AskAI("ai-p", "", other)
	if err != nil || sent != seen {
		t.Fatalf("%+v, %v", sent, err)
	}
	waitFor(t, "the CLI was not asked", func() bool { _, err := os.Stat(asked); return err == nil })
	if got, _ := os.ReadFile(asked); string(got) != seen.Text {
		t.Errorf("shown:\n%s\nsent:\n%s", seen.Text, got)
	}
	if again, err := a.AskAI("ai-q", "", other); err != nil || !strings.Contains(again.Text, "something else") {
		t.Errorf("the next question: %+v, %v", again, err)
	}
	waitFor(t, "the questions are not over", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.logs) == 0 })
}

func TestAISettings(t *testing.T) {
	a := aiApp(t)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	const key = "sk-only-here-0123456789-ab12"
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:1","ANTHROPIC_AUTH_TOKEN":"`+key+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := a.AISettings(false)
	if err != nil || strings.Contains(s.Text+s.Key, "only-here") || s.URL != "http://127.0.0.1:1" {
		t.Fatalf("%+v, %v", s, err)
	}
	if s, _ := a.AISettings(true); s.Key != key {
		t.Errorf("shown: %+v", s)
	}
	if m := a.AITryServer(s.Text, s.Stamp); m.Error == "" || m.Names == nil {
		t.Errorf("a server that is not there: %+v", m)
	}
	d, err := a.AIEditSettings(s.Text, s.Stamp, map[string]string{"model": "m1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := a.AISaveSettings(d.Text, d.Stamp)
	if err != nil || backup == "" {
		t.Fatalf("%q, %v", backup, err)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), key) || !strings.Contains(string(b), `"model": "m1"`) {
		t.Errorf("wrote %s", b)
	}
	if _, err := a.AISaveSettings(`{"x":`, d.Stamp); err == nil {
		t.Error("a draft of the old file was saved")
	}
}

func TestAIGoes(t *testing.T) {
	a := aiApp(t)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	fakeCLI(t, `echo '{"loggedIn":true,"apiProvider":"firstParty"}'`)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://llm.example"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if g := a.AIGoes(); g.To != "server" || g.Name != "llm.example" {
		t.Errorf("%+v", g)
	}
}

func TestAIVersion(t *testing.T) {
	a := aiApp(t)
	fakeCLI(t, "echo '2.1.358 (Claude Code)'")
	if v := a.AIVersion(); v.Version != "2.1.358" || v.Path == "" {
		t.Errorf("%+v", v)
	}
}

func TestAskAIIsStopped(t *testing.T) {
	a := aiApp(t)
	asked := fakeCLI(t, "sleep 60")
	if _, err := a.AskAI("ai-2", "", aiQuestion); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the CLI was not asked", func() bool { _, err := os.Stat(asked); return err == nil })
	a.StopLogs("ai-2")
	waitFor(t, "it goes on", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.logs) == 0 })
}

func TestAskAIWithoutTheCLI(t *testing.T) {
	a := aiApp(t)
	home := t.TempDir()
	for _, k := range []string{"PATH", "HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(k, home)
	}
	if a.AIReady() {
		t.Skip("a Claude CLI is installed for the whole computer")
	}
	if _, err := a.AskAI("ai-3", "", aiQuestion); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("got %v", err)
	}
}

// The CLI starts this program again as the server of the tools; here the test's program is it.
func TestAITools(t *testing.T) {
	if root := os.Getenv("RIHTIM_TEST_AI_TOOLS"); root != "" {
		_ = serveAITools(root)
		os.Exit(0)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestAITools$")
	cmd.Env = append(os.Environ(), "RIHTIM_TEST_AI_TOOLS="+aiApp(t).stack.Root)
	c, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	list, err := c.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	// The ones the instructions (askai.System) send the AI to.
	for _, want := range []string{"why_not_working", "service_log", "service_settings", "workspace_status"} {
		if !slices.Contains(names, want) || !strings.Contains(askai.System("en"), want) {
			t.Errorf("%s is not there: %q", want, names)
		}
	}
}

// The language chosen for the answers reaches the CLI, whatever the window's own is.
func TestAskAIAnswersInTheLanguageChosen(t *testing.T) {
	a := aiApp(t)
	told := filepath.Join(t.TempDir(), "system")
	asked := fakeCLI(t, `cp "$5" '`+told+`'; echo '{"type":"result","subtype":"success","is_error":false,"result":"ok"}'`)
	for lang, want := range map[string]string{"tr": "Answer in Turkish", "en": "Answer in English"} {
		_ = os.Remove(asked)
		q := aiQuestion
		q.Lang = lang
		if _, err := a.AskAI("ai-lang-"+lang, "", q); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the question is not over", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.logs) == 0 })
		if b, _ := os.ReadFile(told); !strings.Contains(string(b), want) {
			t.Errorf("%s: %s", lang, b)
		}
	}
}
