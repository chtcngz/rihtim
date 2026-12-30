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
	text := "kargo-10001 x-1234 service-3f9a1. (host-00000)=domain-abcde.com ip-private-12345.7 nonascii-spaced-folder-abcde _file-12345 service-123456 project-aaaaa-service-bbbbb secret-12345é -12345 word-face"
	for _, k := range kindNames {
		text += " " + k + "-12345"
	}
	var got []string
	eachStandIn(text, func(s, e int) { got = append(got, text[s:e]) })
	if want := standIn.FindAllString(text, -1); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %v, the pattern finds %v", got, want)
	}
}

func TestAddressesAreRestoredWhole(t *testing.T) {
	a := With(nil)
	line := a.Text("dial tcp 10.20.30.40:5432: refused")
	if strings.Contains(line, "10.20.30") {
		t.Fatalf("not anonymous: %s", line)
	}
	if got := a.Restore(line); !strings.Contains(got, "10.20.30") || strings.Contains(got, "ip-private") {
		t.Errorf("Restore(%q) = %q", line, got)
	}
}

func BenchmarkRestore(b *testing.B) {
	a := With(nil)
	a.Learn("service", "siparis")
	line := a.Text("command failed cmd=docker compose -p siparis up -d siparis said=port is already allocated")
	for b.Loop() {
		a.Restore(line)
	}
}
