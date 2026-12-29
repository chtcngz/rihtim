package report

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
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
	for _, s := range []string{"\ufeffRıhtım problem report", "Rıhtım 1.2.3", "VPN'inde acilmadi", "1x ERROR", "===== The computer =====", "memory: ", "1 services, 1 compose files",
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
	if !strings.Contains(got, "it cannot be read: line 3: no") || strings.Contains(got, "project: ") || strings.Contains(a.Text("no gizlisirket"), "gizlisirket") {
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

// A whole workspace of an invented company, every name of it searched for in the finished report. Half of
// them nobody tells the report of; the errors have to stay readable all the same.
func TestNoNameOfAWorkspaceIsInTheReport(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the docker of this test is a shell script")
	}
	dir, a := started(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ws := filepath.Join(dir, "medilon-hastane")
	must(os.MkdirAll(filepath.Join(ws, "ayarlar"), 0o755))
	compose := `name: medilon
services:
  poliklinik-randevu:
    image: harbor.medilon.com.tr/klinik/randevu-api:2.1-yazokulu
    container_name: medilon_randevu
    environment:
      HASTA_KABUL_URL: http://hasta-kabul:8080/kabul/bekleyen
      RECETE_TOPIC: recete.yazildi
      DB_PASSWORD: Cokgizli77
    labels:
      traefik.http.routers.randevu.rule: PathPrefix(` + "`/poliklinik`" + `)
    volumes: [lab_sonuclari:/veri/tahlil]
  user-service: {image: postgres:16}
  catalog: {image: redis:7}
  invoice-worker: {image: medilonhub/invoice-worker}
volumes: {lab_sonuclari: {}}
networks: {ameliyathane: {}}
`
	file := filepath.Join(ws, "docker-compose.yml")
	must(os.WriteFile(file, []byte(compose), 0o600))
	must(os.WriteFile(filepath.Join(ws, ".env"), []byte("PROTOKOL_NO=998877665544\nSIGORTA_URL=http://sigorta.medilon.local\n"), 0o600))
	c := &config.Config{Root: ws, Project: "medilon", ComposeInputs: []string{file},
		Services: config.Services{{Name: "poliklinik-randevu", Group: "Klinik", EnvFiles: []string{"ayarlar/eczane.env"}}, {Name: "user-service"}, {Name: "catalog"}, {Name: "invoice-worker"}},
		Warnings: []string{"poliklinik-randevu and hasta-kabul have the same route, /poliklinik: the gateway sends it to the one that is on"}}

	bin := filepath.Join(dir, "bin")
	must(os.MkdirAll(bin, 0o755))
	must(os.WriteFile(filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case "$1" in
version) printf 'Client:\n Version: 29.1.3\n Context: medilon-uzak\n';;
compose) echo 'Docker Compose version v2.40.3';;
info) printf ' Containers: 3\n Server Version: 29.1.3\n Name: medilonsrv\n Labels:\n  ekip=radyoloji\n Insecure Registries:\n  harbor.medilon.com.tr\nWARNING: No swap limit support\n';;
ps) printf 'aa\tmedilon_randevu\tharbor.medilon.com.tr/klinik/randevu-api:2.1-yazokulu\texited\tExited (1) 2 minutes ago\n'
    printf 'bb\tmedilon-user-service-1\tpostgres:16\trunning\tUp 2 hours (unhealthy)\n'
    printf 'cc\tmedilon-radyoloji-1\tredis:7\trunning\tUp 2 hours\n';;
inspect) echo 'exit=1 oom=false restarts=4 policy=always finished=2026-12-29T10:00:00Z error=';;
logs) cat <<'END'
2026-12-29 10:00:00 ERROR 1 --- [main] tr.com.medilon.randevu.RandevuService : Hasta 12345678901 bulunamadi, police BX-4471
org.postgresql.util.PSQLException: ERROR: relation "ameliyat_listesi" does not exist
	at tr.com.medilon.randevu.RandevuRepository.doktoraGore(RandevuRepository.java:88)
	at org.springframework.boot.SpringApplication.run(SpringApplication.java:12)
Topic recete.yazildi is not available, GET /api/v1/receteler/77 -> 500
END
;;
esac
`), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	applog.For("task").Error("failed", "title", "Start invoice-worker", "service", "invoice-worker", "err", "exit status 1",
		"output", " Container medilon-invoice-worker-1  Starting\nError response from daemon: network medilon_ameliyathane not found\nservice \"catalog\" depends on undefined service \"eczane-stok\": invalid compose project")
	applog.For("window").Warn("call failed", "what", "SaveServiceNote", "err", "the topic recete.yazildi has no partition 3")
	path, names, err := Write(context.Background(), Options{Dir: filepath.Join(dir, "out"), LogDir: filepath.Join(dir, "logs"), App: "1.2.3", Clean: a,
		Note:  "poliklinik-randevu acilmadi",
		Extra: []Section{Docker(true), Workspace(ws, func() (*config.Config, error) { return c, nil })}})
	must(err)
	data, err := os.ReadFile(path)
	must(err)
	text := string(data)
	low := strings.ToLower(text)
	for _, g := range strings.Fields(`medilon hastane poliklinik randevu klinik yazokulu hasta kabul bekleyen recete yazildi lab_sonuclari sonuclari tahlil user-service catalog invoice
		ameliyat protokol 998877 sigorta eczane radyoloji ekip 12345678901 police bx-4471 doktor cokgizli harbor.`) {
		if i := strings.Index(low, g); i >= 0 {
			t.Errorf("%q is in the report: …%s…", g, text[max(0, i-90):min(len(text), i+90)])
		}
	}
	for _, setup := range []string{"container_name", "environment:", "traefik.http", "DB_PASSWORD", "Insecure Registries", "Labels", ".env"} {
		if strings.Contains(text, setup) {
			t.Errorf("how it is set up is told: %q", setup)
		}
	}
	for _, s := range []string{"Error response from daemon: network ", " not found", "depends on undefined service", "invalid compose project", "err=\"exit status 1\"",
		"org.postgresql.util.PSQLException: ERROR: relation ", "does not exist", "at org.springframework.boot.SpringApplication.run(SpringApplication.java:12)", "exit=1 oom=false restarts=4 policy=always",
		"1 exited, 2 running", "Exited (1) 2 minutes ago", "postgres:16", "WARNING: No swap limit support", "4 services, 1 compose files", "an env file of service-", "have the same route", "has no partition 3", "Server Version: 29.1.3"} {
		if !strings.Contains(text, s) {
			t.Errorf("%q is missing in the report", s)
		}
	}
	// The service that failed is the same one in the log and in Docker's list.
	mark := regexp.MustCompile(`service=(service-[0-9a-f]{5})`).FindStringSubmatch(text)
	if mark == nil || strings.Count(text, mark[1]) < 3 || !strings.Contains(names, mark[1]+" = invoice-worker") {
		t.Errorf("a name cannot be followed: %v", mark)
	}
	if e, d := strings.Index(text, "===== Errors and warnings"), strings.Index(text, "===== The computer"); e < 0 || d < e {
		t.Error("the errors are not first")
	}
	if t.Failed() || testing.Verbose() {
		t.Log(text)
	}
}

func TestAroundKeepsWhatLedToAnError(t *testing.T) {
	var log strings.Builder
	row := func(level, text string) {
		fmt.Fprintf(&log, "2026-12-29 10:00:00.000 +03:00 %-5s app: %s\n", level, text)
	}
	for i := range 500 {
		row("INFO", fmt.Sprintf("line %d.", i))
		if i == 200 {
			row("ERROR", "broke")
			log.WriteString("    output:\n    | the reason\n")
		}
	}
	got := Around(log.String())
	for _, s := range []string{"… 161 lines without an error left out", "line 161.", "line 200.", "    | the reason", "line 205.", "line 350.", "line 499."} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is missing", s)
		}
	}
	for _, s := range []string{"line 160.", "line 206.", "line 349."} {
		if strings.Contains(got, s) {
			t.Errorf("%q is there", s)
		}
	}
	if Around("") != "" {
		t.Error("of nothing there is something")
	}
}

func TestContainerFailed(t *testing.T) {
	for _, c := range []struct {
		state, status string
		want          bool
	}{{"running", "Up 2 hours", false}, {"running", "Up 2 hours (unhealthy)", true}, {"exited", "Exited (0) 1 hour ago", false}, {"exited", "Exited (137) 1 hour ago", true},
		{"created", "Created", false}, {"paused", "Up 1 hour (Paused)", false}, {"restarting", "Restarting (1) 3 seconds ago", true}, {"dead", "Dead", true}} {
		if got := containerFailed(c.state, c.status); got != c.want {
			t.Errorf("%s, %s: %v", c.state, c.status, got)
		}
	}
}
