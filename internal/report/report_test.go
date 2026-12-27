package report

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/anon"
	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/config"
)

func started(t *testing.T) (dir string, a *anon.Anon) {
	t.Helper()
	dir = t.TempDir()
	a, crash := startIn(filepath.Join(dir, "logs"), filepath.Join(dir, "anonymous.json"), WindowLog, "1.2.3")
	if crash != "" {
		t.Fatalf("a crash before any: %s", crash)
	}
	t.Cleanup(applog.Close)
	return dir, a
}

// The report has what is needed and nothing that says whose it is, whichever part it came through.
func TestReportIsWholeAndAnonymous(t *testing.T) {
	dir, a := started(t)
	ws := filepath.Join(dir, "kargotakip")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(ws, 0o755))
	compose := filepath.Join(ws, "docker-compose.yml")
	must(os.WriteFile(compose, []byte("services:\n  siparis:\n    image: harbor.acme.com/lojistik/siparis:1\n    environment:\n      DB_PASSWORD: Cokgizli77\n"), 0o600))
	must(os.WriteFile(filepath.Join(ws, ".env"), []byte("SIFRE=Baskagizli88\n"), 0o600))
	c := &config.Config{Root: ws, Project: "kargotakip", ComposeInputs: []string{compose}, Services: config.Services{{Name: "siparis"}}}
	// Written before anybody told of the workspace: the report cleans it again.
	applog.For("docker").Error("the engine refused", "err", "container kargotakip-siparis-1: harbor.acme.com said Cokgizli77 is wrong at 10.3.4.5")

	path, names, err := Write(context.Background(), Options{Dir: filepath.Join(dir, "out"), LogDir: filepath.Join(dir, "logs"), App: "1.2.3", Clean: a,
		Note:    "siparis servisi acme VPN'inde acilmadi, sifre Baskagizli88",
		Timeout: 2 * time.Second,
		Extra: []Section{
			Workspace(ws, func() (*config.Config, error) { return c, nil }),
			{"Hangs", func(context.Context, *anon.Anon) string { select {} }},
			{"Breaks", func(context.Context, *anon.Anon) string { panic("oh") }},
			Doing(),
			Folder("The engine", func(_ context.Context, d string) error {
				return errors.Join(errors.New("half of it"), os.WriteFile(filepath.Join(d, "network.json"), []byte(`{"adapter":"Acme Uzak","code":"dns"}`), 0o600))
			}),
		}})
	must(err)
	data, err := os.ReadFile(path)
	must(err)
	text := string(data)
	for _, g := range []string{"siparis", "acme", "lojistik", "kargotakip", "cokgizli", "baskagizli", "10.3.4"} {
		if i := strings.Index(strings.ToLower(text), g); i >= 0 {
			t.Errorf("%q is in the report: …%s…", g, text[max(0, i-80):min(len(text), i+80)])
		}
	}
	for _, s := range []string{"\ufeffRıhtım problem report", "Rıhtım 1.2.3", "VPN'inde acilmadi", "1x ERROR", "===== The computer =====", "memory: ", "DB_PASSWORD: [secret-", "SIFRE=(set, 12 characters)",
		"===== Hangs =====\nno answer in 2s", "this part failed: oh", `"code":"dns"`, "failed: half of it", "goroutine profile", "docker: the engine refused"} {
		if !strings.Contains(text, s) {
			t.Errorf("%q is missing in the report", s)
		}
	}
	if !strings.Contains(names, " = siparis") || strings.Contains(names, "Cokgizli") {
		t.Errorf("the list for this computer: %s", names)
	}
}

func TestNoWorkspaceAndOneThatIsBroken(t *testing.T) {
	a := anon.With(nil)
	if got := Workspace("", nil).Make(context.Background(), a); got != "none is open" {
		t.Error(got)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte("project: gizlisirket\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := Workspace(dir, func() (*config.Config, error) { return nil, errors.New("line 3: no") }).Make(context.Background(), a)
	if !strings.Contains(got, "it cannot be read: line 3: no") || !strings.Contains(got, "project: ") || strings.Contains(got, "gizlisirket") {
		t.Error(got)
	}
}

func TestSummaryCounts(t *testing.T) {
	log := `2026-12-27 13:00:00.000 +00:00 WARN  docker: no answer request="GET /info" ms=5
2026-12-27 13:01:00.000 +00:00 WARN  docker: no answer request="GET /info" ms=9
2026-12-27 13:02:00.000 +00:00 WARN  docker: no answer request="GET /info" ms=5 missed=40
2026-12-27 13:03:00.000 +00:00 INFO  window: click
2026-12-27 13:04:00.000 +00:00 ERROR task: failed task=t1
    output:
    | ERROR in it
2026-12-20 13:04:00.000 +00:00 ERROR task: long ago
`
	got := Summary(log, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC))
	rows := strings.Split(strings.TrimSpace(got), "\n")
	if len(rows) != 2 || !strings.Contains(rows[0], "output=ERROR in it") || !strings.Contains(rows[0], "1x ERROR") || !strings.Contains(rows[1], "42x WARN") {
		t.Errorf("%s", got)
	}
	if Summary("", time.Time{}) != "none" {
		t.Error("an empty log")
	}
}

func TestStartTellsOfACrash(t *testing.T) {
	dir, _ := started(t)
	logs := filepath.Join(dir, "logs")
	if err := os.WriteFile(filepath.Join(logs, "rihtim-crash.log"), []byte("panic: boom\n\ngoroutine 7 [running]:\nmain.f()\n\ngoroutine 1 [select]:\nmain.main()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, crash := startIn(logs, "", WindowLog, "1.2.3")
	if !strings.Contains(crash, "boom") {
		t.Fatalf("%q", crash)
	}
	data, _ := os.ReadFile(filepath.Join(logs, "rihtim.log"))
	if s := string(data); !strings.Contains(s, "the last run crashed") || !strings.Contains(s, "main.f()") || strings.Contains(s, "main.main()") {
		t.Errorf("%s", s)
	}
}

func TestDistrosAndRows(t *testing.T) {
	a := anon.With(nil)
	got := distros(a, "  NAME            STATE           VERSION\n* Ubuntu-24.04    Running         2\n  sirketim        Stopped         2\n")
	if !strings.Contains(got, "* Ubuntu-24.04  Running  2") || strings.Contains(got, "sirketim") {
		t.Error(got)
	}
	if got := keyed(a, " Name: vekilsrv\n Kernel Version: 6.6.87\n"); strings.Contains(got, "vekilsrv") || !strings.Contains(got, "Kernel Version: 6.6.87") {
		t.Error(got)
	}
}
