package workspaces

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func isolate(t *testing.T) string {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("APPDATA", cfg)
	t.Setenv("HOME", cfg)
	home := filepath.Join(t.TempDir(), "Rihtim")
	t.Setenv("RIHTIM_WORKSPACES", home)
	return home
}

const yaml = "project: shop\nservices:\n  s:\n    image: x\n"

func TestDeleteMadeHere(t *testing.T) {
	home := isolate(t)
	root := FreeFolder(home, "shop")
	writeFile(t, filepath.Join(root, "rihtim.yaml"), yaml)
	writeFile(t, filepath.Join(root, "docker-compose.yml"), "services: {}\n")
	writeFile(t, filepath.Join(root, ".rihtim", "state.json"), "{}")
	if err := Add("", root, true); err != nil {
		t.Fatal(err)
	}
	d, err := PlanDelete(root)
	if err != nil {
		t.Fatal(err)
	}
	if !d.WholeFolder || d.Project != "shop" || d.Name != "shop" {
		t.Fatalf("plan %+v", d)
	}
	if err := DeleteFiles(d); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("folder kept: %v", err)
	}
	if _, err := os.Stat(home); err != nil {
		t.Errorf("the workspaces folder went: %v", err)
	}
	if len(List()) != 0 {
		t.Errorf("still listed: %+v", List())
	}
}

func TestDeleteInProjectFolder(t *testing.T) {
	isolate(t)
	root := t.TempDir() // the developer's own project, imported in place
	writeFile(t, filepath.Join(root, "rihtim.yaml"), yaml)
	writeFile(t, filepath.Join(root, "docker-compose.yml"), "services: {}\n")
	writeFile(t, filepath.Join(root, ".rihtim", "state.json"), "{}")
	if err := Add("", root, false); err != nil {
		t.Fatal(err)
	}
	d, err := PlanDelete(root)
	if err != nil {
		t.Fatal(err)
	}
	if d.WholeFolder || len(d.Files) != 2 {
		t.Fatalf("plan %+v", d)
	}
	if err := DeleteFiles(d); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "docker-compose.yml")); err != nil {
		t.Errorf("the project's own file went: %v", err)
	}
	for _, f := range []string{"rihtim.yaml", ".rihtim"} {
		if _, err := os.Stat(filepath.Join(root, f)); !os.IsNotExist(err) {
			t.Errorf("%s kept", f)
		}
	}
}

func TestDeleteWithVariants(t *testing.T) {
	home := isolate(t)
	root := FreeFolder(home, "shop")
	writeFile(t, filepath.Join(root, "rihtim.yaml"), yaml)
	_ = Add("", root, false)
	// A variant listed with shop as its base.
	list := load()
	list = append(list, Entry{Name: "shop-2", Root: filepath.Join(home, "shop-2"), Base: "shop"})
	if err := save(list); err != nil {
		t.Fatal(err)
	}
	d, err := PlanDelete(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Variants) != 1 {
		t.Fatalf("plan %+v", d)
	}
	if err := DeleteFiles(d); err == nil {
		t.Fatal("deleted a base with variants")
	}
	if _, err := os.Stat(root); err != nil {
		t.Errorf("folder went: %v", err)
	}
}
