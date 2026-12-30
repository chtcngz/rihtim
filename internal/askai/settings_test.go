package askai

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	secret  = "sk-company-0123456789-7f2a"
	written = `{
    "permissions": {"allow": ["Bash(npm run test *)"], "deny": []},
    "env": {
        "ANTHROPIC_BASE_URL": "https://llm.example",
        "ANTHROPIC_AUTH_TOKEN": "` + secret + `",
        "CLAUDE_CODE_MAX_OUTPUT_TOKENS": "8000"
    },
    "somethingNew": {"a": [1, 2.50, null], "ü": "<&>"}
}
`
)

func editor(t *testing.T, text string) Editor {
	t.Helper()
	dir := t.TempDir()
	e := Editor{Path: filepath.Join(dir, "settings.json"), Managed: filepath.Join(dir, "managed.json")}
	if text != "" {
		if err := os.WriteFile(e.Path, []byte(text), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func readIt(t *testing.T, e Editor, show bool) Settings {
	t.Helper()
	s, err := e.Read(show)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func backups(t *testing.T, e Editor) []string {
	t.Helper()
	list, err := filepath.Glob(e.Path + ".rihtim-*.bak")
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestSettingsKeyIsCovered(t *testing.T) {
	e := editor(t, written)
	s := readIt(t, e, false)
	if strings.Contains(s.Text+s.Key, "company") || s.Key != bullets+" 7f2a" || s.KeyName != envToken || s.URL != "https://llm.example" || s.New || !strings.Contains(s.Text, `"8000"`) {
		t.Errorf("%+v", s)
	}
	if s := readIt(t, e, true); s.Text != written || s.Key != secret {
		t.Errorf("shown: %+v", s)
	}
	// A broken file covers its key too, and says where it is broken without quoting it.
	broken := strings.Replace(written, `"env": {`, `"env": { oops`, 1)
	if s := readIt(t, editor(t, broken), false); strings.Contains(s.Text+s.Error, "company") || !strings.Contains(s.Error, "line 3") {
		t.Errorf("broken: %+v", s)
	}
	two := `{"env":{"A_TOKEN":"aaaaaaaaaaaaaaaaaaaa7f2a","B_API_KEY":"bbbbbbbbbbbbbbbbbbbb7f2a","PASSWORD":"short"}}`
	e = editor(t, two)
	s = readIt(t, e, false)
	if strings.Contains(s.Text, "aaaa") || strings.Contains(s.Text, "bbbb") || strings.Contains(s.Text, "short") {
		t.Errorf("two keys: %s", s.Text)
	}
	if back, err := e.Edit(s.Text, s.Stamp, nil, true); err != nil || back.Text != two {
		t.Errorf("each gets its own back: %s, %v", back.Text, err)
	}
}

func TestSettingsSave(t *testing.T) {
	e := editor(t, written)
	s := readIt(t, e, false)
	got, err := e.Edit(s.Text, s.Stamp, map[string]string{"url": " https://new.example/a?b=1&c ", "model": "qwen3-coder"}, false)
	if err != nil || strings.Contains(got.Text, "company") {
		t.Fatalf("%+v, %v", got, err)
	}
	if fileText(t, e.Path) != written {
		t.Error("an edit wrote the file")
	}
	backup, err := e.Save(got.Text, got.Stamp)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(written, "https://llm.example", "https://new.example/a?b=1&c", 1)
	want = strings.Replace(want, "\"<&>\"}\n", "\"<&>\"},\n    \"model\": \"qwen3-coder\"\n", 1)
	if now := fileText(t, e.Path); now != want {
		t.Errorf("wrote\n%s\nwant\n%s", now, want)
	}
	if fileText(t, filepath.Join(filepath.Dir(e.Path), backup)) != written {
		t.Error("the backup is not the old file")
	}
	if runtime.GOOS != "windows" {
		for path, perm := range map[string]os.FileMode{e.Path: 0o640, backups(t, e)[0]: 0o600} {
			if fi, _ := os.Stat(path); fi.Mode().Perm() != perm {
				t.Errorf("%s has %v", path, fi.Mode())
			}
		}
	}
	// The same again writes nothing.
	s = readIt(t, e, false)
	if b, err := e.Save(s.Text, s.Stamp); err != nil || b != "" || len(backups(t, e)) != 1 {
		t.Errorf("%q, %v, %d backups", b, err, len(backups(t, e)))
	}
}

func TestSettingsNotSaved(t *testing.T) {
	e := editor(t, written)
	s := readIt(t, e, false)
	for name, c := range map[string][2]string{
		"broken":         {strings.Replace(s.Text, "},\n    \"some", "}\n    \"some", 1), "line 8"},
		"empty":          {"", "not valid JSON"},
		"a list":         {"[]", "{ }"},
		"env is a text":  {`{"env":"x"}`, "env"},
		"half a key":     {strings.Replace(s.Text, "7f2a", "7f2", 1), "covered key"},
		"two files' sum": {"{}{}", "not valid JSON"},
	} {
		if _, err := e.Save(c[0], s.Stamp); err == nil || !strings.Contains(err.Error(), c[1]) || strings.Contains(err.Error(), "company") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for f, v := range map[string]string{"url": "llm.example", "key": "two words", "model": "a & b"} {
		if _, err := e.Edit(s.Text, s.Stamp, map[string]string{f: v}, false); err == nil {
			t.Errorf("%s takes %q", f, v)
		}
	}
	if fileText(t, e.Path) != written || len(backups(t, e)) != 0 {
		t.Error("the file or its folder was changed")
	}
	// Another program wrote it meanwhile (the CLI does, when a permission is allowed for good).
	if err := os.WriteFile(e.Path, []byte(`{"theirs":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Save(s.Text, s.Stamp); err != errChanged || fileText(t, e.Path) != `{"theirs":1}` {
		t.Errorf("their change is lost: %v", err)
	}
	if _, err := e.Edit(s.Text, s.Stamp, nil, false); err != errChanged {
		t.Errorf("%v", err)
	}
	if _, err := e.Try(t.Context(), s.Text, s.Stamp); err != errChanged {
		t.Errorf("%v", err)
	}
}

func TestSettingsNewFile(t *testing.T) {
	dir := t.TempDir()
	e := Editor{Path: filepath.Join(dir, ".claude", "settings.json"), Managed: filepath.Join(dir, "none")}
	s := readIt(t, e, false)
	if !s.New || s.Error != "" {
		t.Errorf("%+v", s)
	}
	got, err := e.Edit(s.Text, s.Stamp, map[string]string{"url": "http://llm", "key": "new-key", "model": "m1"}, false)
	if err != nil || got.Key != "new-key" { // a key just written could not be brought back, so it is not covered
		t.Fatalf("%+v, %v", got, err)
	}
	if b, err := e.Save(got.Text, got.Stamp); err != nil || b != "" {
		t.Fatal(b, err)
	}
	want := "{\n  \"env\": {\n    \"ANTHROPIC_BASE_URL\": \"http://llm\",\n    \"ANTHROPIC_AUTH_TOKEN\": \"new-key\"\n  },\n  \"model\": \"m1\"\n}\n"
	if now := fileText(t, e.Path); now != want {
		t.Errorf("wrote\n%s", now)
	}
}

func TestSettingsFileKeepsItsForm(t *testing.T) {
	// Windows line ends, and the mark at the start.
	e := editor(t, "\ufeff{\r\n\t\"model\": \"a\"\r\n}\r\n")
	s := readIt(t, e, false)
	got, err := e.Edit(s.Text, s.Stamp, map[string]string{"model": "b"}, false)
	if err != nil || strings.Contains(got.Text, "\r") {
		t.Fatalf("%q, %v", got.Text, err)
	}
	if _, err := e.Save(got.Text, got.Stamp); err != nil || fileText(t, e.Path) != "{\r\n\t\"model\": \"b\"\r\n}\r\n" {
		t.Errorf("%q, %v", fileText(t, e.Path), err)
	}
	// A link to a file kept elsewhere stays a link.
	real := filepath.Join(t.TempDir(), "mine.json")
	if err := os.WriteFile(real, []byte(`{"model":"a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := editor(t, "")
	if err := os.Symlink(real, link.Path); err != nil {
		t.Skip("no links here: ", err)
	}
	s = readIt(t, link, false)
	if _, err := link.Save(`{"model":"c"}`, s.Stamp); err != nil || fileText(t, real) != `{"model":"c"}` {
		t.Errorf("%q, %v", fileText(t, real), err)
	}
	if fi, _ := os.Lstat(link.Path); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link became a file")
	}
}

func TestSettingsBackupsDoNotPileUp(t *testing.T) {
	e := editor(t, `{"model":"m"}`)
	for i := range backupsKept + 3 {
		s := readIt(t, e, false)
		if _, err := e.Save(`{"model":"m`+strings.Repeat("x", i+1)+`"}`, s.Stamp); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(backups(t, e)); n > backupsKept || n == 0 {
		t.Errorf("%d backups", n)
	}
}

func TestSettingsFields(t *testing.T) {
	for _, c := range []struct {
		name, text string
		fields     map[string]string
		want       string
	}{
		{"one line", `{"model":"a"}`, map[string]string{"url": "http://x"}, "{\"model\":\"a\", \"env\": {\n  \"ANTHROPIC_BASE_URL\": \"http://x\"\n}}"},
		{"the only one goes", `{"env": { "ANTHROPIC_BASE_URL" : "http://x" }, "b":1}`, map[string]string{"url": ""}, `{"env": {}, "b":1}`},
		{"the first goes", `{"model": "a", "b": 1}`, map[string]string{"model": ""}, `{"b": 1}`},
		{"the last goes", "{\n  \"b\": 1,\n  \"model\": \"a\"\n}", map[string]string{"model": ""}, "{\n  \"b\": 1\n}"},
		{"none to take out", `{"b":1}`, map[string]string{"url": "", "key": "", "model": ""}, `{"b":1}`},
		{"the model in env", `{"model":"a","env":{"ANTHROPIC_MODEL":"b"}}`, map[string]string{"model": "c"}, `{"model":"a","env":{"ANTHROPIC_MODEL":"c"}}`},
		{"the other key", `{"env":{"ANTHROPIC_API_KEY":"k"}}`, map[string]string{"key": "n"}, `{"env":{"ANTHROPIC_API_KEY":"n"}}`},
		{"braces in texts", `{"a":"} { \" ,","env":{"X":"}"}}`, map[string]string{"url": "http://x"}, `{"a":"} { \" ,","env":{"X":"}", "ANTHROPIC_BASE_URL": "http://x"}}`},
		{"by the same name inside", `{"x":{"env":{"q":1},"model":"no"},"model":"a"}`, map[string]string{"model": "b"}, `{"x":{"env":{"q":1},"model":"no"},"model":"b"}`},
	} {
		if got, err := withFields(c.text, c.fields); err != nil || got != c.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", c.name, err, got, c.want)
		}
	}
}

func TestSettingsTry(t *testing.T) {
	var key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2"}]}`))
	}))
	defer srv.Close()
	e := editor(t, written)
	s := readIt(t, e, false)
	got, err := e.Edit(s.Text, s.Stamp, map[string]string{"url": srv.URL}, false)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := e.Try(t.Context(), got.Text, got.Stamp); err != nil || len(m.Names) != 2 || key != "Bearer "+secret {
		t.Errorf("%+v, %v, %q", m, err, key)
	}
	if fileText(t, e.Path) != written {
		t.Error("a trial wrote the file")
	}
	// The company's file wins, and the window says over what.
	if err := os.WriteFile(e.Managed, []byte(`{"model":"theirs","env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := readIt(t, e, false); strings.Join(s.Managed, " ") != "url model" {
		t.Errorf("managed: %q", s.Managed)
	}
	if _, err := e.Try(t.Context(), got.Text, got.Stamp); err == nil {
		t.Error("asked the user's server")
	}
}
