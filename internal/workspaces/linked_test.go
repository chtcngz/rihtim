package workspaces

import (
	"os"
	"path/filepath"
	"testing"
)

// A workspace linked to a project is found by the project's folder, taken off the list or not, and
// deleting it leaves the project as it is.
func TestLinkedWorkspace(t *testing.T) {
	home := isolate(t)
	project := t.TempDir()
	writeFile(t, filepath.Join(project, "docker-compose.yml"), "services: {}\n")
	root := filepath.Join(home, "shop")
	writeFile(t, filepath.Join(root, "rihtim.yaml"), "project: shop\ncompose:\n  dir: "+filepath.ToSlash(project)+"\n  files: [docker-compose.yml]\n")
	writeFile(t, filepath.Join(root, ".rihtim", "state.json"), "{}")
	if got := LinkedTo(project); got != root {
		t.Errorf("not listed: %q", got)
	}
	if err := Add("shop", root, true); err != nil {
		t.Fatal(err)
	}
	if l := List(); len(l) != 1 || l[0].Dir != project {
		t.Errorf("listed %+v", l)
	}
	if got := LinkedTo(project); got != root {
		t.Errorf("listed: %q", got)
	}
	if got := LinkedTo(root); got != "" {
		t.Errorf("its own folder is no project: %q", got)
	}
	d, err := PlanDelete(root)
	if err != nil {
		t.Fatal(err)
	}
	if d.Dir != project || !d.WholeFolder || d.Root != root {
		t.Fatalf("plan %+v", d)
	}
	if err := DeleteFiles(d); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(project, "docker-compose.yml")); err != nil {
		t.Errorf("the project's file went: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("Rıhtım's folder is left: %v", err)
	}
}
