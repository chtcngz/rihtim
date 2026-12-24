package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestError(t *testing.T) {
	defer SetLang(English)
	const busy = `rebuild api: %!`
	if Error("no workspace folder named") != "no workspace folder named" {
		t.Fatal("English errors stay")
	}
	SetLang(Turkish)
	for in, want := range map[string]string{
		"":                          "",
		"no workspace folder named": "çalışma alanı klasörü verilmedi",
		`unknown service "api"`:     `bilinmeyen servis: "api"`,
		"port 8080: in use; it is back on port 90": "8080 portu: in use; yeniden 90 portunda",
		// The wrapped one too, and what stands before an unknown wrapper.
		"stop containers using data: volume name is required": "data birimini kullanan konteynerler durdurulamadı: birim adı gerekli",
		"api: db: volume name is required":                    "api: db: birim adı gerekli",
		// Several errors, a line for each, one inside another.
		"db did not start: port 5432 is held by the container pg (project shop); free the port, or publish the service on another one in its compose file\nalso not started: api": "db başlamadı: 5432 portunu pg konteyneri kullanıyor (proje shop); portu boşaltın ya da servisi compose dosyasında başka bir porttan yayınlayın\nbaşlamayan diğerleri: api",
		"rihtim.yaml:\n  services: none defined":               "rihtim.yaml:\n  services: hiç servis tanımlı değil",
		"rihtim.yaml: yaml: line 3: did not find expected key": "rihtim.yaml: yaml: satır 3: beklenen anahtar bulunamadı",
		// Docker's own words, codes the window reads and names with a verb in them stay.
		"Error response from daemon: conflict": "Error response from daemon: conflict",
		"cancelled":                            "cancelled",
		"auth":                                 "auth",
		busy:                                   busy,
	} {
		if got := Error(in); got != want {
			t.Errorf("Error(%q) = %q, want %q", in, got, want)
		}
		if got := Error(Error(in)); got != want {
			t.Errorf("Error(%q) twice = %q, want %q", in, got, want)
		}
	}
}

// Every Turkish error takes each argument of its English format once.
func TestErrorFormats(t *testing.T) {
	for en, tr := range trErrors {
		if errorVerb.MatchString(en) != errorVerb.MatchString(tr) {
			t.Errorf("%q and %q take different arguments", en, tr)
			continue
		}
		seen := map[string]bool{}
		next := 0
		for _, m := range errorVerb.FindAllStringSubmatch(tr, -1) {
			if m[2] == "%" {
				continue
			}
			n := m[1]
			if n == "" {
				next++
				n = strconv.Itoa(next)
			}
			seen[n] = true
		}
		if want := len(errorFormat(en, tr).verbs); len(seen) != want || (want > 0 && !seen[strconv.Itoa(want)]) {
			t.Errorf("%q takes %d arguments, %q takes %v", en, want, tr, seen)
		}
	}
}

// Codes the code or the window reads, not texts someone sees.
var errorCodes = map[string]bool{
	"backup-required": true, "unsupported": true, "unsafe-peer": true, "kept": true, "held": true, "denied": true,
	"gone": true, "uncertain": true, "crowded": true, "invalid": true, "changed": true, "limit": true, "disabled": true,
	"api": true, "auth": true, "connection": true, "busy": true, "timeout": true, "unavailable": true, "missing": true,
	"invalid-port": true, "cancelled": true, "bound": true, "closed": true,
}

// The app's own errors all have a Turkish text, so that a new one does not reach the window in
// English unseen.
func TestErrorsTranslated(t *testing.T) {
	words := regexp.MustCompile(`\p{L}{2,}`)
	eachCall(t, func(path, fun string, args []ast.Expr) {
		if fun != "errors.New" && fun != "fmt.Errorf" && !(fun == "fail" && strings.Contains(filepath.ToSlash(path), "/config/")) {
			return
		}
		text := literal(args[0])
		if _, ok := trErrors[text]; !ok && !errorCodes[text] && words.MatchString(errorVerb.ReplaceAllString(text, "")) {
			t.Errorf("%s: no Turkish in errors_tr.go for %q", filepath.ToSlash(path), text)
		}
	})
}

// What the Go side says through T and F has a Turkish text too.
func TestTextsTranslated(t *testing.T) {
	eachCall(t, func(path, fun string, args []ast.Expr) {
		if fun != "i18n.T" && fun != "i18n.F" {
			return
		}
		text := literal(args[0])
		if _, ok := tr[text]; !ok && text != "%s" {
			t.Errorf("%s: no Turkish in tr.go for %q", filepath.ToSlash(path), text)
		}
	})
}

// eachCall goes through the calls of the app's own code: a function by its name (fail, i18n.T).
func eachCall(t *testing.T, do func(path, fun string, args []ast.Expr)) {
	t.Helper()
	check := func(path string) {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				do(path, fun.Name, call.Args)
			case *ast.SelectorExpr:
				if pkg, ok := fun.X.(*ast.Ident); ok {
					do(path, pkg.Name+"."+fun.Sel.Name, call.Args)
				}
			}
			return true
		})
	}
	for _, dir := range []string{"..", filepath.Join("..", "..", "cmd", "rihtim-desktop")} {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || strings.HasSuffix(d.Name(), "test") || d.Name() == "frontend") {
				return filepath.SkipDir
			}
			if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				check(path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// literal is a string expression with %s for the parts only known when it runs.
func literal(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.BasicLit:
		s, _ := strconv.Unquote(e.Value)
		return s
	case *ast.BinaryExpr:
		return literal(e.X) + literal(e.Y)
	case *ast.ParenExpr:
		return literal(e.X)
	}
	return "%s"
}
