package anon

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
)

// Nobody told of these names; a report hides them all the same, and keeps what the fault is.
func TestStrictHidesWhatItDoesNotKnow(t *testing.T) {
	cases := []struct {
		text   string
		theirs bool
		gone   []string
		stay   []string
	}{
		{`service "poliklinik-randevu" depends on undefined service "hasta_kabul": invalid compose project`, false, []string{"poliklinik", "randevu", "hasta", "kabul"}, []string{`service "`, `" depends on undefined service "`, `: invalid compose project`}},
		{`network tedarik_default not found`, false, []string{"tedarik"}, []string{"network word-", "_default not found"}},
		{`Container claims-user-1 Error response from daemon: Conflict. The container name "/user-service" is already in use`, false, []string{"claims", "user-1", "user-service"}, []string{"Error response from daemon: Conflict. The container name", "is already in use"}},
		{`ERROR: relation "musteri_adres" does not exist at character 15`, true, []string{"musteri", "adres"}, []string{"ERROR: relation ", " does not exist at character 15"}},
		{`Caused by: org.postgresql.util.PSQLException: ERROR: duplicate key value violates unique constraint "uk_police_no"`, true, []string{"police"}, []string{"Caused by: org.postgresql.util.PSQLException: ERROR: duplicate key value violates unique constraint"}},
		{`	at tr.gov.hastane.randevu.RandevuController.olustur(RandevuController.java:42)`, true, []string{"hastane", "randevu", "olustur"}, []string{"Controller", ".java:42)"}},
		{`main.processSiparis(0xc000012345, {0x1, 0x2})`, true, []string{"siparis"}, []string{"main.process-word-"}},
		{`InvoiceNotFoundException: invoice 12345678901 of customerId=77`, true, []string{"invoice", "12345678901", "customer"}, []string{"NotFoundException", "=77"}},
		{`PathPrefix(/poliklinik) on env HASTANE_API_URL topic=orders.created group='user'`, false, []string{"poliklinik", "hastane", "orders", "'user'"}, []string{"PathPrefix(/", "_API_URL", "created"}},
		{`token aB3xK9pQ7zR2mN5v`, true, []string{"aB3xK9"}, []string{"token text-"}},
		{`kargo-10001 and word-1a2b3`, false, []string{"kargo"}, []string{"-10001 and word-1a2b3"}},
		{`failed to solve: process "/bin/sh -c mvn package" did not complete successfully: exit code: 1`, false, nil, []string{`failed to solve: process "/bin/sh -c mvn package" did not complete successfully: exit code: 1`}},
		{`driver failed programming external connectivity on endpoint x; toomanyrequests: You have reached your unauthenticated pull rate limit`, false, nil, []string{`driver failed programming external connectivity on endpoint x; toomanyrequests: You have reached your unauthenticated pull rate limit`}},
		{`Error: Unable to access jarfile app.jar; Git commit: 57d3ebd, Cgroup Driver: cgroupfs`, false, nil, []string{`Error: Unable to access jarfile app.jar; Git commit: 57d3ebd, Cgroup Driver: cgroupfs`}},
		{`Bind for 0.0.0.0:8080 failed: port is already allocated`, false, nil, []string{`Bind for 0.0.0.0:8080 failed: port is already allocated`}},
		{`open //./pipe/dockerDesktopLinuxEngine: Sistem belirtilen dosyayı bulamıyor.`, false, nil, []string{`open //./pipe/dockerDesktopLinuxEngine: Sistem belirtilen dosyayı bulamıyor.`}},
		{`Get "https://registry-1.docker.io/v2/": net/http: TLS handshake timeout`, false, nil, []string{`Get "https://registry-1.docker.io/v2/": net/http: TLS handshake timeout`}},
		{`dial tcp 127.0.0.1:5432: connect: connection refused`, false, nil, []string{`dial tcp 127.0.0.1:5432: connect: connection refused`}},
		{`java.lang.NullPointerException: null at org.springframework.boot.SpringApplication.run(SpringApplication.java:12)`, true, nil, []string{`java.lang.NullPointerException: null at org.springframework.boot.SpringApplication.run(SpringApplication.java:12)`}},
		{`yaml: line 14: mapping values are not allowed in this context`, false, nil, []string{`yaml: line 14: mapping values are not allowed in this context`}},
		{`image postgres:16-alpine, sha256:0123456789ab, traefik v3.6.4`, false, nil, []string{`image postgres:16-alpine, sha256:0123456789ab, traefik v3.6.4`}},
	}
	for _, c := range cases {
		a := fixed()
		got := a.StrictText(c.text, c.theirs)
		for _, g := range c.gone {
			if strings.Contains(strings.ToLower(got), strings.ToLower(g)) {
				t.Errorf("%q is still in %q", g, got)
			}
		}
		for _, s := range c.stay {
			if !strings.Contains(got, s) {
				t.Errorf("%q is missing in %q", s, got)
			}
		}
		if again := a.StrictText(got, c.theirs); again != got {
			t.Errorf("a second pass changes it:\n%q\n%q", got, again)
		}
	}
}

// One name is followed through a report, however it is written.
func TestStrictSameWordSameStandIn(t *testing.T) {
	a := fixed()
	got := a.Strict("randevu-api failed\nRANDEVU_API_URL is not set\nRandevuService", false)
	marks := regexp.MustCompile(`word-[0-9a-f]{5}`).FindAllString(got, -1)
	if len(marks) != 3 || marks[0] != marks[1] || marks[1] != marks[2] {
		t.Errorf("%s", got)
	}
	if !strings.Contains(a.Given(got), marks[0]+" = randevu") {
		t.Errorf("the list for this computer: %s", a.Given(got))
	}
}

// Rıhtım's own stacks tell where the fault is; a name in the panic's message is hidden.
func TestStrictKeepsOwnStacks(t *testing.T) {
	a := fixed()
	a.Learn("service", "stack", "binding")
	stack := "goroutine 38 [chan receive, 3 minutes]:\nruntime/debug.Stack()\n\truntime/debug/stack.go:26 +0x5e\ngithub.com/chtcngz/rihtim/internal/stack.(*Runner).Zorp(0xc000123400, {0x9cdcb0?, 0x738ea0?})\n\tgithub.com/chtcngz/rihtim/internal/stack/zorp.go:120 +0x58\nmain.(*App).Zorp(...)\n\tgithub.com/chtcngz/rihtim/cmd/rihtim-desktop/app.go:859\ncreated by main.(*App).Zorp in goroutine 7\n\tgithub.com/chtcngz/rihtim/cmd/rihtim-desktop/app.go:12 +0x1\n#\t0x46f1c1\tmain.(*App).Zorp+0xc1\tgithub.com/chtcngz/rihtim/cmd/rihtim-desktop/app.go:12\n    |     at zorpLog (http://wails.localhost/zorp.js:120:5)"
	if got := a.Strict(stack, false); got != stack {
		t.Errorf("%s", got)
	}
	if got := a.Strict("panic: no route for poliklinik\n\n"+stack, false); strings.Contains(got, "poliklinik") {
		t.Errorf("%s", got)
	}
	if got := a.Strict(stack, true); strings.Contains(got, "Zorp") {
		t.Errorf("somebody else's stack: %s", got)
	}
	if info, ok := debug.ReadBuildInfo(); ok && len(info.Deps) > 0 && !openModule(info.Deps[0].Path+"/x") {
		t.Errorf("a module Rıhtım is built with is hidden: %s", info.Deps[0].Path)
	}
}

func TestLearnsABrokenWorkspacesNames(t *testing.T) {
	file := filepath.Join(t.TempDir(), "docker-compose.yml")
	text := "name: search\nservices:\n  catalog:\n    image: 5\n    container_name: shelf\n    ports: {oops: [}\n"
	good := strings.Replace(text, "    ports: {oops: [}\n", "", 1)
	if err := os.WriteFile(file, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	a := fixed()
	a.LearnFiles(file)
	if got := a.Text("catalog of search, shelf"); strings.Contains(got, "catalog") || strings.Contains(got, "search") || strings.Contains(got, "shelf") {
		t.Error(got)
	}
	a.learnYAML([]byte(text)) // no panic
}

var logCalls = map[string]bool{"Info": true, "Warn": true, "Error": true}

// What Rıhtım writes to its log has to come through a report as it was written. A word missing here goes
// into words.txt, unless it is one of a trade.
func TestStrictKeepsRihtimsOwnMessages(t *testing.T) {
	a := fixed()
	n := 0
	check := func(at, s string) {
		n++
		if got := a.Strict(s, false); got != s {
			t.Errorf("%s: %q becomes %q", at, s, got)
		}
	}
	for _, root := range []string{"../../internal", "../../cmd"} {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(gotoken.NewFileSet(), p, nil, 0)
			if err != nil {
				return nil
			}
			ast.Inspect(f, func(x ast.Node) bool {
				c, ok := x.(*ast.CallExpr)
				if !ok || len(c.Args) == 0 {
					return true
				}
				fn, ok := c.Fun.(*ast.SelectorExpr)
				if !ok || !logCalls[fn.Sel.Name] {
					return true
				}
				for i, arg := range c.Args {
					l, ok := arg.(*ast.BasicLit)
					if !ok || l.Kind != gotoken.STRING || i > 0 && i%2 == 0 {
						continue // a value
					}
					s, _ := strconv.Unquote(l.Value)
					if i > 0 {
						s += "=1"
					}
					check(p, s)
				}
				return true
			})
			return nil
		})
	}
	page, err := os.ReadFile("../../cmd/rihtim-desktop/frontend/diag.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`diagLog\("\w+", "([^"]+)"`).FindAllStringSubmatch(string(page), -1) {
		check("diag.js", m[1])
	}
	if n < 80 {
		t.Errorf("only %d texts were found: the search is broken", n)
	}
}

func TestWordListIsClean(t *testing.T) {
	for _, w := range strings.Fields("customer customers invoice payment hospital patient policy_no musteri müşteri siparis sipariş fatura ödeme odeme kargo banka hasta acme company") {
		if words[w] || turkish[w] {
			t.Errorf("%q tells what somebody's work is", w)
		}
	}
	for _, w := range strings.Fields(wordList + wordListTR) {
		if w != strings.ToLower(w) {
			t.Errorf("%q is never found: small letters", w)
		}
	}
}

func BenchmarkStrict(b *testing.B) {
	a := fixed()
	line := `2026-12-29 10:00:00.000 +03:00 ERROR task: failed err="Error response from daemon: driver failed programming external connectivity on endpoint kargo-takip-siparis-1: listen tcp4 0.0.0.0:8080: bind: address already in use"` + "\n"
	text := strings.Repeat(line, 1000)
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		a.StrictText(text, false)
	}
}
