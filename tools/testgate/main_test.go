package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := map[string]Kind{
		"internal/stack/stack.go":                          GoCode,
		"cmd/rihtim/main.go":                               GoCode,
		"tools/testgate/main.go":                           GoCode,
		"internal/stack/stack_test.go":                     GoTest,
		"internal/importer/testdata/compose.yml":           GoTest,
		"internal/plugins/zz_gen.go":                       Other,
		"cmd/rihtim-desktop/frontend/app.js":               FrontendCode,
		"cmd/rihtim-desktop/frontend/style.css":            Other,
		"cmd/rihtim-desktop/frontend/index.html":           Other,
		"cmd/rihtim-desktop/tests/logs.test.cjs":           FrontendTest,
		"README.md":                                        Other,
		".github/workflows/build.yml":                      Other,
		"scripts/perf-load.sh":                             Other,
		"cmd/rihtim-desktop/frontend/vendor/lib/thing.css": Other,
	}
	for p, want := range cases {
		if got := Classify(p); got != want {
			t.Errorf("Classify(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestCheckChanges(t *testing.T) {
	cases := []struct {
		name     string
		files    []string
		problems int
		mention  string
	}{
		{"nothing", nil, 0, ""},
		{"docs only", []string{"README.md", "docs/guide.md"}, 0, ""},
		{"go with test", []string{"internal/stack/stack.go", "internal/stack/stack_test.go"}, 0, ""},
		{"go with a test elsewhere", []string{"internal/stack/stack.go", "internal/run/run_test.go"}, 0, ""},
		{"go with testdata only", []string{"internal/importer/importer.go", "internal/importer/testdata/x.yml"}, 0, ""},
		{"go without test", []string{"internal/stack/stack.go"}, 1, "internal/stack/stack.go"},
		{"frontend with test", []string{"cmd/rihtim-desktop/frontend/logs.js", "cmd/rihtim-desktop/tests/logs.test.cjs"}, 0, ""},
		{"frontend without test", []string{"cmd/rihtim-desktop/frontend/logs.js"}, 1, "frontend"},
		{"frontend with a go test only", []string{"cmd/rihtim-desktop/frontend/logs.js", "internal/stack/stack_test.go"}, 1, "frontend"},
		{"both without tests", []string{"internal/stack/stack.go", "cmd/rihtim-desktop/frontend/app.js"}, 2, ""},
		{"css alone", []string{"cmd/rihtim-desktop/frontend/style.css"}, 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := CheckChanges(c.files)
			if len(r.Problems) != c.problems {
				t.Fatalf("problems = %q, want %d", r.Problems, c.problems)
			}
			if c.mention != "" && !strings.Contains(strings.Join(r.Problems, "\n"), c.mention) {
				t.Errorf("problems %q do not mention %q", r.Problems, c.mention)
			}
		})
	}
}

func TestParseProfile(t *testing.T) {
	const profile = `mode: set
github.com/chtcngz/rihtim/internal/a/a.go:3.10,5.2 2 1
github.com/chtcngz/rihtim/internal/a/a.go:7.10,9.2 3 0
github.com/chtcngz/rihtim/internal/b/b.go:1.1,2.2 5 0
github.com/chtcngz/rihtim/internal/b/b.go:1.1,2.2 5 4

`
	p, err := ParseProfile(strings.NewReader(profile))
	if err != nil {
		t.Fatal(err)
	}
	// b.go's block is listed twice and counts once, covered by the second.
	if p != (Profile{Statements: 10, Covered: 7}) {
		t.Fatalf("profile = %+v", p)
	}
	if got := p.Percent(); got != 70 {
		t.Errorf("Percent = %v, want 70", got)
	}
	if (Profile{}).Percent() != 0 {
		t.Error("an empty profile is not 0%")
	}
	for _, bad := range []string{"mode: set\nx.go:1.1,2.2 1\n", "mode: set\nx.go:1.1,2.2 a 1\n"} {
		if _, err := ParseProfile(strings.NewReader(bad)); err == nil {
			t.Errorf("no error for %q", bad)
		}
	}
}

func TestCheckCoverage(t *testing.T) {
	base := Profile{Statements: 1000, Covered: 500} // 50%
	cases := []struct {
		head Profile
		fail bool
	}{
		{Profile{Statements: 1000, Covered: 500}, false}, // same
		{Profile{Statements: 1100, Covered: 600}, false}, // up
		{Profile{Statements: 1000, Covered: 499}, false}, // 49.9: within 0.1
		{Profile{Statements: 1000, Covered: 498}, true},  // 49.8
		{Profile{Statements: 1200, Covered: 500}, true},  // untested code added: 41.7
		{Profile{Statements: 0, Covered: 0}, true},       // no tests ran at all
	}
	for _, c := range cases {
		r := CheckCoverage(base, c.head, 0.1)
		if got := len(r.Problems) > 0; got != c.fail {
			t.Errorf("head %+v: fail = %v, want %v (%q)", c.head, got, c.fail, r.Notes)
		}
	}
}

// The commands end to end: coverage from files, changes from a real git repository.
func TestRun(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	base := write("base.out", "mode: set\na.go:1.1,2.2 10 1\nb.go:1.1,2.2 10 0\n")
	up := write("up.out", "mode: set\na.go:1.1,2.2 10 1\nb.go:1.1,2.2 10 1\n")
	down := write("down.out", "mode: set\na.go:1.1,2.2 10 0\nb.go:1.1,2.2 10 0\n")

	var out, errOut bytes.Buffer
	if code := run([]string{"coverage", "-base", base, "-head", up}, &out, &errOut); code != 0 {
		t.Errorf("coverage up: exit %d, %s", code, errOut.String())
	}
	if code := run([]string{"coverage", "-base", base, "-head", down}, &out, &errOut); code != 1 {
		t.Errorf("coverage down: exit %d, want 1", code)
	}
	if code := run([]string{"coverage", "-base", base}, &out, &errOut); code != 2 {
		t.Errorf("coverage without -head: exit %d, want 2", code)
	}
	if code := run([]string{"coverage", "-base", base, "-head", filepath.Join(dir, "none")}, &out, &errOut); code != 2 {
		t.Errorf("coverage of a missing file: exit %d, want 2", code)
	}
	if code := run(nil, &out, &errOut); code != 2 {
		t.Errorf("no command: exit %d, want 2", code)
	}
	if code := run([]string{"nope"}, &out, &errOut); code != 2 {
		t.Errorf("unknown command: exit %d, want 2", code)
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo := filepath.Join(dir, "repo")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	write("repo/README.md", "x")
	git("add", ".")
	git("commit", "-q", "-m", "base")
	git("checkout", "-q", "-b", "feature")
	write("repo/internal/x/x.go", "package x")
	git("add", ".")
	git("commit", "-q", "-m", "code")

	wd, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	if code := run([]string{"changes", "-base", "main", "-head", "feature"}, &out, &errOut); code != 1 {
		t.Errorf("code without test: exit %d, want 1", code)
	}
	write("repo/internal/x/x_test.go", "package x")
	git("add", ".")
	git("commit", "-q", "-m", "test")
	if code := run([]string{"changes", "-base", "main", "-head", "feature"}, &out, &errOut); code != 0 {
		t.Errorf("code with test: exit %d, %s", code, errOut.String())
	}
	if code := run([]string{"changes", "-base", "nope", "-head", "feature"}, &out, &errOut); code != 2 {
		t.Errorf("unknown base: exit %d, want 2", code)
	}
}
