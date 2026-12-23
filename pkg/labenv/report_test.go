package labenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProcessUpdate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LAB_MODE", "first")
	t.Setenv("LAB_SECRET", "must-never-leak")
	for _, value := range []string{"first", "second", ""} {
		t.Setenv("LAB_MODE", value)
		if err := publish(dir, "api", []string{"LAB_MODE", "RIHTIM_MISSING_REPORT_TEST"}); err != nil {
			t.Fatal(err)
		}
		b, e := os.ReadFile(filepath.Join(dir, "environment.json"))
		if e != nil || !strings.Contains(string(b), `"LAB_MODE":"`+value+`"`) || strings.Contains(string(b), "must-never-leak") || !strings.Contains(string(b), `"Missing":["RIHTIM_MISSING_REPORT_TEST"]`) {
			t.Fatal("unexpected report", e)
		}
	}
	if e := publish(dir, "api", nil); e == nil {
		t.Fatal("no explicit selection")
	}
}
