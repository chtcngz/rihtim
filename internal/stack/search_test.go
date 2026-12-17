package stack

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceFiles(t *testing.T) {
	s := sample(t)
	dir := filepath.Join(s.Root, "imports", "initdb")
	// Beyond the 300 a folder's tree lists, its packages' folders left out.
	for _, p := range []string{"node_modules/x/index.js", ".git/config", "deep/a/b/02-more.sql"} {
		path := filepath.Join(dir, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte("select 2;\n"), 0o644)
	}
	files, err := s.WorkspaceFiles()
	if err != nil {
		t.Fatal(err)
	}
	byRel := map[string]WorkspaceFile{}
	for _, f := range files {
		byRel[f.Rel] = f
	}
	if files[0].Config != "rihtim" || files[0].Rel != "rihtim.yaml" {
		t.Errorf("rihtim.yaml comes first: %+v", files[0])
	}
	if f := byRel["imports/initdb/deep/a/b/02-more.sql"]; f.Service != "postgis" || !f.Text {
		t.Errorf("a file deep in a mounted folder: %+v", f)
	}
	if f := byRel["envs/infra/.env.postgis"]; f.Service == "" {
		t.Errorf("an env file opens in its service: %+v", f)
	}
	for rel := range byRel {
		if strings.Contains(rel, "node_modules") || strings.Contains(rel, ".git/") {
			t.Errorf("%s is left out", rel)
		}
	}
}

func TestFindInFiles(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) WorkspaceFile {
		p := filepath.Join(root, name)
		os.WriteFile(p, []byte(text), 0o644)
		return WorkspaceFile{Path: p, Rel: name, Text: true}
	}
	files := []WorkspaceFile{
		write("a.yml", "image: Postgres\n  # postgres_db\r\nkey: ğpostgres\n"),
		write("b.sql", "select 1;\n"),
		write("bin.dat", "postgres\x00"),
	}
	r, err := FindInFiles(context.Background(), files, FindQuery{Text: "postgres"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Matches) != 3 || r.Files != 1 || r.Searched != 2 {
		t.Fatalf("matches: %+v", r)
	}
	m := r.Matches[1]
	if m.Line != 2 || m.Col != 4 || m.Len != 8 || m.Preview != "# postgres_db" || m.PStart != 2 {
		t.Errorf("line 2, its indentation out of the preview: %+v", m)
	}
	if m := r.Matches[2]; m.Col != 6 || m.PStart != 6 {
		t.Errorf("columns in UTF-16 units: %+v", m)
	}
	r, _ = FindInFiles(context.Background(), files, FindQuery{Text: "postgres", Case: true, Word: true}, 100)
	if len(r.Matches) != 0 {
		t.Errorf("case and whole word: %+v", r.Matches)
	}
	r, _ = FindInFiles(context.Background(), files, FindQuery{Text: "post\\w+", Regex: true}, 2)
	if len(r.Matches) != 2 || !r.Truncated {
		t.Errorf("limit: %+v", r)
	}
	if _, err := FindInFiles(context.Background(), files, FindQuery{Text: "(", Regex: true}, 2); err == nil {
		t.Error("a bad regex is an error")
	}
}

func TestReplaceText(t *testing.T) {
	got, n, err := ReplaceText("a=1\r\nb=12\nc", FindQuery{Text: `(\w)=(\d+)`, Regex: true}, "$2:$1")
	if err != nil || got != "1:a\r\n12:b\nc" || n != 2 {
		t.Errorf("regex: %q %d %v", got, n, err)
	}
	got, n, _ = ReplaceText("Foo foo $1\n", FindQuery{Text: "foo"}, "$1")
	if got != "$1 $1 $1\n" || n != 2 {
		t.Errorf("plain, case insensitive, $ kept: %q %d", got, n)
	}
}

func TestFindScopeAndDrafts(t *testing.T) {
	root := t.TempDir()
	write := func(name, text, svc string) WorkspaceFile {
		p := filepath.Join(root, name)
		os.WriteFile(p, []byte(text), 0o644)
		return WorkspaceFile{Path: p, Rel: "dir/" + name, Text: true, Service: svc}
	}
	files := []WorkspaceFile{
		write("a.yml", "key: x\n", "api"),
		write("b.YAML", "key: x\n", "db"),
		write(".env", "KEY=x\n", ""),
	}
	files[2].Config = "env"
	count := func(q FindQuery) int {
		t.Helper()
		q.Text = "key"
		r, err := FindInFiles(context.Background(), files, q, 100)
		if err != nil {
			t.Fatal(err)
		}
		return len(r.Matches)
	}
	if n := count(FindQuery{Mask: "*.yml, *.yaml"}); n != 2 {
		t.Errorf("mask, case insensitive: %d", n)
	}
	if n := count(FindQuery{Mask: "!*.env"}); n != 2 {
		t.Errorf("mask leaving out: %d", n)
	}
	if n := count(FindQuery{Mask: "dir/a.*"}); n != 1 {
		t.Errorf("mask by path: %d", n)
	}
	if n := count(FindQuery{Service: "db"}); n != 1 {
		t.Errorf("one service: %d", n)
	}
	if n := count(FindQuery{Service: "@config"}); n != 1 {
		t.Errorf("the configuration: %d", n)
	}
	if n := count(FindQuery{Drafts: map[string]string{files[0].Path: "key key\nkey\n"}}); n != 5 {
		t.Errorf("a draft searched in place of the file: %d", n)
	}
	if _, err := FindInFiles(context.Background(), files, FindQuery{Text: "k", Mask: "[a"}, 10); err == nil {
		t.Error("a bad mask is an error")
	}
}

func TestReplaceAt(t *testing.T) {
	got, n, err := ReplaceAt("ğa a\na a\n", FindQuery{Text: "a"}, "b", []MatchAt{{Line: 1, Col: 3}, {Line: 2, Col: 0}, {Line: 3, Col: 0}})
	if err != nil || got != "ğa b\nb a\n" || n != 2 {
		t.Errorf("only the places given: %q %d %v", got, n, err)
	}
}
