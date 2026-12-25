package main

import (
	"testing"

	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/stack"
)

// The notices about services are in the language the window speaks.
func TestChangesInTurkish(t *testing.T) {
	i18n.SetLang(i18n.Turkish)
	defer i18n.SetLang(i18n.English)
	at := func(where string) stack.ServiceStatus {
		return stack.ServiceStatus{Name: "mig", Label: "mig", Route: "/api", LocalPort: 8080, Where: where, Container: &stack.Container{ExitCode: 3}}
	}
	for _, c := range []struct {
		was, now    string
		title, body string
	}{
		{stack.WhereDocker, stack.WhereDown, "mig durdu", "Konteyneri kapandı (kod 3). Loglarına bakın."},
		{stack.WhereDocker, stack.WherePaused, "mig duraklatıldı", "Devam etmek için konteyneri sürdürün."},
		{stack.WherePaused, stack.WhereDocker, "mig sürdürüldü", "Konteyneri yeniden çalışıyor."},
		{stack.WhereDocker, stack.WhereDone, "mig bitti", "İşi çalıştı ve 0 koduyla bitti."},
		{stack.WhereDocker, stack.WhereHost, "mig → makineniz", "Ağ geçidi /api isteklerini 8080 portundaki sürecinize gönderiyor"},
		{stack.WhereHost, stack.WhereDocker, "mig → Docker", "Süreciniz durdu; konteyneri yeniden çalışıyor."},
		{stack.WhereHost, stack.WherePinned, "mig hiçbir yerde çalışmıyor", "Süreciniz durdu ve servis makinenize sabitlenmiş durumda."},
	} {
		got := changes(map[string]stack.ServiceStatus{"mig": at(c.was)}, map[string]stack.ServiceStatus{"mig": at(c.now)})
		if len(got) != 1 || got[0].title != c.title || got[0].body != c.body {
			t.Errorf("%v to %v: %+v", c.was, c.now, got)
		}
	}
}

// A process Docker cannot reach is told once, when it has been so for a while.
func TestUnreachableIsTold(t *testing.T) {
	at := func(unreachable bool) map[string]stack.ServiceStatus {
		return map[string]stack.ServiceStatus{"ui": {Name: "ui", Label: "ui", LocalPort: 5173, Where: stack.WhereDocker, Unreachable: unreachable}}
	}
	if got := changes(at(false), at(true)); len(got) != 1 || got[0].title != "Docker cannot reach your ui" {
		t.Errorf("%+v", got)
	}
	if got := append(changes(at(true), at(true)), changes(at(true), at(false))...); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}
