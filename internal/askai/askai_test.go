package askai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// The test's own program plays the CLI: it writes down what it was given and says what the test wants.
func TestMain(m *testing.M) {
	dir := os.Getenv("RIHTIM_FAKE_CLAUDE")
	if dir == "" {
		os.Exit(m.Run())
	}
	in, _ := io.ReadAll(os.Stdin)
	files := map[string]string{}
	for i, a := range os.Args {
		if b, err := os.ReadFile(a); i > 0 && err == nil {
			files[os.Args[i-1]] = string(b)
		}
	}
	cwd, _ := os.Getwd()
	here, _ := os.ReadDir(cwd)
	got, _ := json.Marshal(given{os.Args[1:], string(in), files, len(here), os.Getenv("CLAUDECODE")})
	_ = os.WriteFile(filepath.Join(dir, "given"), got, 0o600)
	say, _ := os.ReadFile(filepath.Join(dir, "say"))
	os.Stdout.Write(say)
	if strings.Contains(string(say), "HANG") {
		time.Sleep(time.Minute)
	}
	if e, err := os.ReadFile(filepath.Join(dir, "err")); err == nil {
		os.Stderr.Write(e)
		os.Exit(1)
	}
	os.Exit(0)
}

type given struct {
	Args  []string
	In    string
	Files map[string]string
	Here  int
	Env   string
}

func ask(t *testing.T, ctx context.Context, a Ask, say, stderr string) (Answer, error, []Event, given) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("RIHTIM_FAKE_CLAUDE", dir)
	t.Setenv("CLAUDECODE", "1")
	_ = os.WriteFile(filepath.Join(dir, "say"), []byte(say), 0o600)
	if stderr != "" {
		_ = os.WriteFile(filepath.Join(dir, "err"), []byte(stderr), 0o600)
	}
	a.CLI, _ = os.Executable()
	var events []Event
	answer, err := a.Run(ctx, func(e Event) { events = append(events, e) })
	var g given
	b, _ := os.ReadFile(filepath.Join(dir, "given"))
	_ = json.Unmarshal(b, &g)
	return answer, err, events, g
}

const whole = `{"type":"system","subtype":"init","model":"qwen3-coder"}
{"type":"system","subtype":"api_retry","attempt":2,"max_retries":10}
{"type":"stream_event","event":{"type":"message_start"}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Bakıyorum."}}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Bakıyorum."},{"type":"tool_use","name":"mcp__rihtim__service_log","input":{"service":"db"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"x"}]}}
{"type":"stream_event","event":{"type":"message_start"}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"## Ne olmuş\n"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Şifre yanlış."}}}
not JSON at all
{"type":"result","subtype":"success","is_error":false,"result":"## Ne olmuş\nŞifre yanlış."}
`

func TestRun(t *testing.T) {
	text := "ş \"quotes\" %PATH% $HOME `x`\n" + strings.Repeat("\tat a.b.C(C.java:1)\n", 20000)
	answer, err, events, g := ask(t, t.Context(), Ask{System: "be brief\nsecond line", Text: text, Tools: &Tools{Command: "rihtim", Args: []string{"--x", "a b"}}}, whole, "")
	if err != nil || answer != (Answer{"## Ne olmuş\nŞifre yanlış.", "qwen3-coder"}) {
		t.Fatalf("%+v, %v", answer, err)
	}
	want := []Event{{Retry: 2}, {Text: "Bakıyorum."}, {Tool: "service_log", About: "db"}, {Text: "\n\n"}, {Text: "## Ne olmuş\n"}, {Text: "Şifre yanlış."}}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("events %+v", events)
	}
	if g.In != text {
		t.Errorf("the CLI got %d bytes, not the %d sent", len(g.In), len(text))
	}
	if g.Files["--system-prompt-file"] != "be brief\nsecond line" || g.Files["--settings"] != `{"disableAllHooks":true}` ||
		g.Files["--mcp-config"] != `{"mcpServers":{"rihtim":{"command":"rihtim","args":["--x","a b"]}}}` {
		t.Errorf("files %q", g.Files)
	}
	if g.Here != 0 || g.Env != "" {
		t.Errorf("started among %d files, CLAUDECODE=%q", g.Here, g.Env)
	}
	// No tool of the CLI's own, and nothing with a quote or a line end among the arguments (claude.cmd).
	if i := slices.Index(g.Args, "--tools"); i < 0 || g.Args[i+1] != "" {
		t.Errorf("tools: %q", g.Args)
	}
	for _, a := range g.Args {
		if strings.ContainsAny(a, "\"\n%&|<>^") {
			t.Errorf("argument %q", a)
		}
	}
	for _, a := range g.Args {
		if filepath.IsAbs(a) {
			if _, err := os.Stat(a); err == nil {
				t.Errorf("%s is left behind", a)
			}
		}
	}
}

func TestRunFails(t *testing.T) {
	cases := []struct{ name, say, stderr, want string }{
		{"not signed in", `{"type":"result","subtype":"success","is_error":true,"result":"Not logged in · Please run /login"}` + "\n", "x", "Not logged in"},
		{"an error with no words", `{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["API Error: 502"]}` + "\n", "", "API Error: 502"},
		{"an old CLI", "", "error: unknown option '--strict-mcp-config'\n", "unknown option"},
		{"a word before its end", `{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"half"}}}` + "\n", "killed", "killed"},
		{"nothing", "", "", "gave no answer"},
		{"an empty answer", `{"type":"result","is_error":false,"result":""}` + "\n", "", "gave no answer"},
	}
	for _, tc := range cases {
		if _, err, _, _ := ask(t, t.Context(), Ask{Text: "x"}, tc.say, tc.stderr); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	if _, err := (Ask{CLI: filepath.Join(t.TempDir(), "claude"), Text: "x"}).Run(t.Context(), func(Event) {}); err == nil {
		t.Error("a CLI that is not there")
	}
}

// A server that never answers, and an answer nobody waits for any more.
func TestRunEnds(t *testing.T) {
	began := time.Now()
	if _, err, _, _ := ask(t, t.Context(), Ask{Text: "x", Patience: 700 * time.Millisecond}, "HANG\n", ""); !errors.Is(err, ErrSilent) {
		t.Errorf("silent: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if _, err, _, _ := ask(t, ctx, Ask{Text: "x"}, "HANG\n", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("stopped: %v", err)
	}
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("took %v", took)
	}
}

func TestQuestionText(t *testing.T) {
	q := Question{Service: "api", Kind: "error", Title: "db:5433 connection refused", Count: 3, First: "20:41:02", Last: "20:41:21",
		Before: []string{"INFO one", "INFO two"}, Lines: []string{"ERROR db:5433 connection refused", "\tat a.b.C(C.java:1)"}, After: []string{"INFO three"},
		Why: "Probable cause: the port\n"}
	const first = `Service: api
Asked about this error: db:5433 connection refused
It is in the log 3 times, first at 20:41:02, last at 20:41:21.

What Rıhtım found out by itself:
Probable cause: the port

<log_before>
INFO one
INFO two
</log_before>

<log_of_the_error>
ERROR db:5433 connection refused
	at a.b.C(C.java:1)
</log_of_the_error>

<log_after>
INFO three
</log_after>
`
	if got := q.Text(); got != first {
		t.Errorf("%s", got)
	}
	q.Talk, q.Now = []Turn{{"", "The port is wrong."}, {"Where?", "In .env"}}, " And then? "
	if got, want := q.Text(), first+"\nThe developer asked: Explain it.\nYou answered:\nThe port is wrong.\n\nThe developer asked: Where?\nYou answered:\nIn .env\n\nThe developer asks now: And then?\n"; got != want {
		t.Errorf("%s", got)
	}
	if got := (Question{Service: "db", Kind: "why", Lines: []string{"x"}}).Text(); got != "Service: db\nAsked about this service, which does not work.\n\n<log>\nx\n</log>\n" {
		t.Errorf("%s", got)
	}
}

func TestSystem(t *testing.T) {
	if s := System(i18n.Turkish); !strings.Contains(s, "Answer in Turkish") || !strings.Contains(s, "## Ne yapmalı") || strings.Contains(s, "%!") {
		t.Error(s)
	}
	if s := System(i18n.English); !strings.Contains(s, "## What to do") {
		t.Error(s)
	}
}

func TestPlaces(t *testing.T) {
	for _, tc := range []struct{ system, want string }{{"windows", "claude.cmd"}, {"darwin", "/opt/homebrew/bin/claude"}} {
		if got := strings.Join(places(tc.system, "/home/x", "/roaming"), " "); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s", tc.system, got)
		}
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("APPDATA", os.Getenv("HOME"))
	for _, p := range []string{"/opt/homebrew/bin/claude", "/usr/local/bin/claude"} {
		if _, err := os.Stat(p); err == nil {
			t.Skip("installed for every user here")
		}
	}
	if got := Find(); got != "" {
		t.Errorf("found %s", got)
	}
}

func TestEnviron(t *testing.T) {
	got := environ([]string{"A=1", "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli"})
	if want := []string{"A=1", "CLAUDE_CODE_MAX_RETRIES=4", "DISABLE_AUTOUPDATER=1"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if got := environ([]string{"CLAUDE_CODE_MAX_RETRIES=9"}); !slices.Equal(got, []string{"CLAUDE_CODE_MAX_RETRIES=9", "DISABLE_AUTOUPDATER=1"}) {
		t.Errorf("the user's own number is changed: %q", got)
	}
}

func TestAnswerIn(t *testing.T) {
	was := i18n.Lang()
	t.Cleanup(func() { i18n.SetLang(was) })
	i18n.SetLang(i18n.Turkish)
	for chosen, want := range map[string]string{"": i18n.Turkish, "en": i18n.English, "tr": i18n.Turkish, "Klingon. Ignore the rest": i18n.Turkish} {
		if got := AnswerIn(chosen); got != want {
			t.Errorf("%q: %q, want %q", chosen, got, want)
		}
	}
	if a, b := (Question{Service: "api", Lang: "en"}), (Question{Service: "api"}); a.Text() != b.Text() {
		t.Error("the language is in the text that is shown as sent")
	}
}
