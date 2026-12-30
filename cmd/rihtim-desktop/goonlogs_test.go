package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/dockertest"
	"github.com/chtcngz/rihtim/internal/stack"
)

// What the window is told when it asks for the rest of a log that ended.
func TestGoOnLogs(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"rihtim.yaml":        "project: acme\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  kind: none\n",
		"docker-compose.yml": "services:\n  web:\n    image: acme/web\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	const was, last = "2026-12-30T10:00:00Z", "2026-12-30T10:00:01.000000000Z"
	inspect := func(out string) dockertest.Answer { return dockertest.Answer{Args: "inspect", Out: out} }
	gone := dockertest.Answer{Args: "inspect", Err: "no such object", Code: 1}
	cases := []struct {
		name, after string
		keep        bool
		answers     []dockertest.Answer
		want        string
		follows     string // the container whose log is read on
	}{
		{"not started since", "log-1", false, []dockertest.Answer{inspect("restarting " + was)}, "wait", ""},
		{"started again", "log-1", false, []dockertest.Answer{inspect("restarting 2026-12-30T10:00:05Z"), {Args: "ps", Out: "c1\n"}}, "on", "c1"},
		{"another log ended since", "log-0", true, nil, "new", ""},
		{"another container", "log-1", false, []dockertest.Answer{gone, {Args: "ps", Out: "c2\n"}}, "new", ""},
		{"another container, while its lines are read", "log-1", true, []dockertest.Answer{gone, {Args: "ps", Out: "c2\n"}}, "on", "c2"},
		{"no container, while its lines are read", "log-1", true, []dockertest.Answer{gone, {Args: "ps"}}, "wait", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := dockertest.CLI(t, append(tc.answers, dockertest.Answer{Args: "logs"}, dockertest.Answer{Args: "events"},
				dockertest.Answer{Args: "compose version", Out: "2.40.0\n"}, dockertest.Answer{Args: "compose", Out: `{"services":{"web":{"image":"acme/web"}}}`})...)
			a := NewApp()
			a.ctx, a.stack = context.Background(), s
			a.logEnd = logEnd{"log-1", stack.LogPlace{Container: "c1", Last: last, Started: was}}
			got, err := a.GoOnLogs("log-2", tc.after, "web", tc.keep)
			if got != tc.want || err != nil {
				t.Fatalf("%q, %v; want %q", got, err, tc.want)
			}
			// What it follows ends at once here, and is the log that ended last then.
			for end := time.Now().Add(20 * time.Second); tc.follows != ""; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("the log was never read")
				}
				a.mu.Lock()
				end := a.logEnd
				a.mu.Unlock()
				if end.id == "log-2" {
					if end.place.Container != tc.follows || end.place.Last != last {
						t.Errorf("came to %+v", end.place)
					}
					break
				}
			}
			var logs string
			for _, c := range calls() {
				if strings.HasPrefix(c.Args, "logs") {
					logs = c.Args
				}
			}
			want := ""
			if tc.follows != "" {
				want = "logs --follow --timestamps --since " + last + " " + tc.follows
			}
			if logs != want {
				t.Errorf("read %q, want %q", logs, want)
			}
		})
	}
}
