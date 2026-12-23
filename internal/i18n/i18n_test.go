package i18n

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestLanguage(t *testing.T) {
	defer SetLang(English)
	for in, want := range map[string]string{"tr": Turkish, "tr-TR": Turkish, "tr_TR.UTF-8": Turkish, "TR": Turkish, "en": English, "de": English, "": English} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	if T("Start all") != "Start all" {
		t.Fatal("English is the text as written")
	}
	SetLang("tr")
	if T("Start all") != "Tümünü başlat" || T("no such text") != "no such text" {
		t.Fatalf("Turkish: %q", T("Start all"))
	}
	if got := F("%s: %d of %d up", "shop", 3, 5); got != "shop: 5 servisten 3 tanesi ayakta" {
		t.Fatalf("reordered format: %q", got)
	}
}

func TestTaskTitles(t *testing.T) {
	defer SetLang(English)
	if Task("Start api") != "Start api" {
		t.Fatal("English titles stay")
	}
	SetLang(Turkish)
	for in, want := range map[string]string{
		"Start the stack":                    "Yığını başlat",
		"Start api":                          "Başlat: api",
		"Turn on the profile infra":          "Profili aç: infra",
		"Turn off kafka":                     "Kapat: kafka",
		"Update api from feature/x":          "Güncelle: api (feature/x üzerinden)",
		"Reset db (backed up, data deleted)": "Sıfırla: db (yedeklendi, veriler silindi)",
		"AKHQ: move to port 8090":            "AKHQ: 8090 portuna taşı",
		"Apply web's environment":            "Ortamı uygula: web",
		"Export the images of shop":          "İmajları dışa aktar: shop",
		"Import images into shop":            "İmajları içe al: shop",
		"Something new":                      "Something new",
		"Run nginx:1.27":                     "Çalıştır: nginx:1.27",
		"Stop the builder multi":             "Derleyiciyi durdur: multi",
		"Move Docker's disk image":           "Docker'ın disk imajını taşı",
	} {
		if got := Task(in); got != want {
			t.Errorf("Task(%q) = %q, want %q", in, got, want)
		}
	}
}

// Every Turkish format takes the arguments its English one takes.
func TestFormatsMatch(t *testing.T) {
	verb := regexp.MustCompile(`%(\[\d+\])?[sdvq]`)
	for en, tr := range tr {
		if len(verb.FindAllString(en, -1)) != len(verb.FindAllString(tr, -1)) {
			t.Errorf("%q and %q take different arguments", en, tr)
		}
		if strings.Contains(en, "%") && strings.Contains(fmt.Sprintf(tr, 1, 2, 3), "%!") && !strings.Contains(fmt.Sprintf(en, 1, 2, 3), "%!") {
			t.Errorf("%q: %q does not format", en, tr)
		}
	}
}

// The window's own dictionary (frontend/i18n-tr.js) has every text the frontend asks for
// (__("…")), with its markup and no argument the English does not give. CI runs internal's tests,
// so the frontend's are checked here too.
func TestFrontendDictionary(t *testing.T) {
	dir := filepath.Join("..", "..", "cmd", "rihtim-desktop", "frontend")
	data, err := os.ReadFile(filepath.Join(dir, "i18n-tr.js"))
	if err != nil {
		t.Fatal(err)
	}
	dict := map[string]string{}
	entry := regexp.MustCompile(`(?m)^  ("(?:[^"\\]|\\.)*"): ("(?:[^"\\]|\\.)*"),$`)
	// Windows checkouts may use CRLF. Match the same logical lines on each platform.
	lines := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, m := range entry.FindAllStringSubmatch(lines, -1) {
		var k, v string
		if json.Unmarshal([]byte(m[1]), &k) != nil || json.Unmarshal([]byte(m[2]), &v) != nil {
			t.Fatalf("not JSON: %s", m[0])
		}
		dict[k] = v
	}
	if len(dict) < 1000 {
		t.Fatalf("only %d entries read", len(dict))
	}
	call := regexp.MustCompile(`\b__\(("(?:[^"\\]|\\.)*")`)
	files, _ := filepath.Glob(filepath.Join(dir, "*.js"))
	for _, f := range files {
		if strings.HasPrefix(filepath.Base(f), "i18n") {
			continue
		}
		src, _ := os.ReadFile(f)
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			var k string
			if err := json.Unmarshal([]byte(m[1]), &k); err != nil {
				t.Errorf("%s: %s: %v", filepath.Base(f), m[1], err)
				continue
			}
			if _, ok := dict[k]; !ok {
				t.Errorf("%s: no Turkish for %q", filepath.Base(f), k)
			}
		}
	}
	tag := regexp.MustCompile(`</?\w+`)
	arg := regexp.MustCompile(`\{\d+\}`)
	for en, tr := range dict {
		a, b := tag.FindAllString(en, -1), tag.FindAllString(tr, -1)
		sort.Strings(a)
		sort.Strings(b)
		if strings.Join(a, " ") != strings.Join(b, " ") {
			t.Errorf("%q: markup differs in %q", en, tr)
		}
		for _, p := range arg.FindAllString(tr, -1) {
			if !strings.Contains(en, p) {
				t.Errorf("%q: %q takes %s", en, tr, p)
			}
		}
	}
}
