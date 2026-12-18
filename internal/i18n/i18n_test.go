package i18n

import (
	"fmt"
	"regexp"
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
		"Something new":                      "Something new",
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
