package anon

import (
	"strings"
	"testing"
)

func TestNamesAreRestoredButNoSecret(t *testing.T) {
	a := With(nil)
	a.Learn("service", "siparis")
	a.Learn("secret", "hunter2hunter2")
	line := a.Text("siparis failed at pg.acme-ofis.com with hunter2hunter2")
	if strings.Contains(line, "siparis") || strings.Contains(line, "hunter2") {
		t.Fatalf("not anonymous: %s", line)
	}
	got := a.Restore(line)
	if !strings.HasPrefix(got, "siparis failed at ") || !strings.Contains(got, "acme-ofis") {
		t.Errorf("Restore(%q) = %q", line, got)
	}
	if strings.Contains(got, "hunter2") {
		t.Errorf("a secret is shown: %s", got)
	}
	names := a.Names(line)
	for s, v := range names {
		if strings.HasPrefix(s, "secret-") || strings.Contains(v, "hunter2") {
			t.Errorf("a secret is among the names: %s = %s", s, v)
		}
	}
	if len(names) < 2 {
		t.Errorf("names = %v", names)
	}
	if other := With(nil).Restore(line); other != line {
		t.Errorf("one that was told nothing made %q", other)
	}
}

// The quick search finds what the pattern does.
func TestEachStandInIsThePattern(t *testing.T) {
	text := "a-12345 x-1234 service-3f9a1. (host-00000)=domain-abcde.com Xx-12345 _a-12345 a-123456 a-b-12345 -12345 ş-12345 path-12345é a-12345"
	var got []string
	eachStandIn(text, func(s, e int) { got = append(got, text[s:e]) })
	if want := standIn.FindAllString(text, -1); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %v, the pattern finds %v", got, want)
	}
}
