package backup

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestForgetVolumes(t *testing.T) {
	m := NewManager(filepath.Join(t.TempDir(), "backups.json"), nil)
	for _, j := range []BackupJob{
		{Name: "shop db", Volumes: []string{"shop_db"}},
		{Name: "mixed", Volumes: []string{"shop_cache", "other_db"}},
		{Name: "other", Volumes: []string{"other_db"}},
	} {
		if _, err := m.Save(j); err != nil {
			t.Fatal(err)
		}
	}
	deleted, err := m.ForgetVolumes(func(v string) bool { return strings.HasPrefix(v, "shop_") })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(deleted, ",") != "shop db" {
		t.Errorf("deleted %v", deleted)
	}
	jobs := NewManager(m.path, nil).List()
	if len(jobs) != 2 || jobs[0].Name != "mixed" || strings.Join(jobs[0].Volumes, ",") != "other_db" {
		t.Errorf("left %+v", jobs)
	}
}
