package stack

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func svcWith(vols ...[3]string) composeService {
	var s composeService
	for _, v := range vols {
		s.Volumes = append(s.Volumes, struct {
			Type     string `json:"type"`
			Source   string `json:"source"`
			Target   string `json:"target"`
			ReadOnly bool   `json:"read_only"`
		}{Type: v[0], Source: v[1], Target: v[2], ReadOnly: v[0] == "bind" && v[2] == "/etc/ro"})
	}
	return s
}

func TestRealmDir(t *testing.T) {
	if !realmDir(svcWith([3]string{"bind", "/x", "/opt/keycloak/data/import"})) {
		t.Error("the import folder")
	}
	if !realmDir(svcWith([3]string{"bind", "/x/r.json", "/opt/keycloak/data/import/r.json"})) {
		t.Error("a file in it")
	}
	if realmDir(svcWith([3]string{"bind", "/x", "/opt/keycloak/data/importer"})) {
		t.Error("another folder")
	}
}

func TestInContainerDB(t *testing.T) {
	s := svcWith()
	if !inContainerDB(s) {
		t.Error("no KC_DB: dev-file in the container")
	}
	s.Environment = map[string]string{"KC_DB": "postgres"}
	if inContainerDB(s) {
		t.Error("postgres")
	}
	s = svcWith([3]string{"volume", "kc", "/opt/keycloak/data"})
	if inContainerDB(s) {
		t.Error("dev-file on a volume")
	}
	s = svcWith()
	s.Command = []string{"start-dev", "--db", "postgres"}
	if inContainerDB(s) {
		t.Error("--db in the command")
	}
}

func TestChangedMounts(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "realm.json")
	rw := filepath.Join(dir, "rw")
	ro := filepath.Join(dir, "ro")
	for _, d := range []string{rw, ro} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{file, filepath.Join(rw, "a"), filepath.Join(ro, "b")} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	svc := svcWith([3]string{"bind", file, "/etc/realm.json"}, [3]string{"bind", rw, "/data"},
		[3]string{"bind", ro, "/etc/ro"}, [3]string{"volume", "v", "/v"})
	got := changedMounts(svc, time.Now().Add(-time.Minute))
	if len(got) != 2 || got[0] != file || got[1] != filepath.Join(ro, "b") {
		t.Errorf("changed after start: %v", got)
	}
	if got := changedMounts(svc, time.Now().Add(time.Minute)); len(got) != 0 {
		t.Errorf("none changed: %v", got)
	}
}
