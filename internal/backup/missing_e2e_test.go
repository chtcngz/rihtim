package backup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Docker makes a volume that is not there when it is mounted. A schedule of a volume that is gone must
// fail: empty archives that pass for good ones would push the real ones out of what is kept.
func TestE2EBackupOfAVolumeThatIsGone(t *testing.T) {
	if docker.DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	vol := fmt.Sprintf("rihtim-tmp-gone-%d", time.Now().UnixNano())
	t.Cleanup(func() { exec.Command("docker", "volume", "rm", "-f", vol).Run() })
	dir := t.TempDir()
	good := filepath.Join(dir, vol+"-20260101-000000.tar.gz")
	if err := os.WriteFile(good, []byte("the real data"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := m.backupVolume(ctx, vol, BackupDestination{Type: "local", LocalDir: dir}, 1, defaultArchiveVolume); err == nil {
		t.Error("a volume that is not there was backed up")
	}
	if _, err := os.Stat(good); err != nil {
		t.Errorf("the good backup is gone: %v", err)
	}
	if exec.Command("docker", "volume", "inspect", vol).Run() == nil {
		t.Error("the backup made the volume")
	}
}
