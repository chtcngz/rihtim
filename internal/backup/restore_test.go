package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = zw.Close()
	return buf.Bytes()
}

func restoreManager(t *testing.T) (*Manager, *[]string) {
	t.Helper()
	dir := t.TempDir()
	m := NewManager(filepath.Join(dir, "backups.json"), docker.NewContextManager(filepath.Join(dir, "contexts.json")))
	var calls []string
	m.stopUsers = func(_ context.Context, vol string) ([]string, error) {
		calls = append(calls, "stop "+vol)
		return []string{"c1"}, nil
	}
	m.startContainers = func(_ context.Context, ids []string) error {
		calls = append(calls, "start "+strings.Join(ids, ","))
		return nil
	}
	m.archive = func(_ context.Context, vol string, w io.Writer) error {
		calls = append(calls, "archive "+vol)
		_, err := io.WriteString(w, "current-"+vol)
		return err
	}
	m.extract = func(_ context.Context, vol string, r io.Reader) error {
		_, _ = io.Copy(io.Discard, r)
		calls = append(calls, "extract "+vol)
		return nil
	}
	return m, &calls
}

func TestRestoreVolumeStopsUsersAndTakesSafetyBackupFirst(t *testing.T) {
	m, calls := restoreManager(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "pgdata-20261201-030000.tar.gz")
	if err := os.WriteFile(src, tarGz(t, map[string]string{"PG_VERSION": "16"}), 0o600); err != nil {
		t.Fatal(err)
	}
	safety := filepath.Join(dir, "safety")
	res, err := m.RestoreVolume(context.Background(), "pgdata", src, RestoreOptions{SafetyBackupDir: safety})
	if err != nil {
		t.Fatalf("RestoreVolume: %v", err)
	}
	got := strings.Join(*calls, " | ")
	if !strings.HasPrefix(got, "stop pgdata | archive pgdata | extract pgdata") || !strings.HasSuffix(got, "start c1") {
		t.Fatalf("calls = %q", got)
	}
	if res.SafetyBackup == nil || filepath.Dir(res.SafetyBackup.Location) != safety {
		t.Fatalf("safety backup = %+v", res.SafetyBackup)
	}
	if len(res.Restarted) != 1 {
		t.Fatalf("restarted = %v", res.Restarted)
	}
}

func TestRestoreVolumeRefusesDamagedArchiveBeforeTouchingTheVolume(t *testing.T) {
	m, calls := restoreManager(t)
	src := filepath.Join(t.TempDir(), "x.tar.gz")
	good := tarGz(t, map[string]string{"a": strings.Repeat("x", 4096)})
	if err := os.WriteFile(src, good[:len(good)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RestoreVolume(context.Background(), "pgdata", src, RestoreOptions{}); err == nil {
		t.Fatal("a cut-off archive was restored")
	}
	if len(*calls) != 0 {
		t.Fatalf("the volume was touched: %v", *calls)
	}
}

func TestRestoreVolumeStartsContainersAgainWhenExtractFails(t *testing.T) {
	m, calls := restoreManager(t)
	m.extract = func(context.Context, string, io.Reader) error { return errors.New("boom") }
	src := filepath.Join(t.TempDir(), "x.tar.gz")
	_ = os.WriteFile(src, tarGz(t, map[string]string{"a": "b"}), 0o600)
	if _, err := m.RestoreVolume(context.Background(), "pgdata", src, RestoreOptions{}); err == nil {
		t.Fatal("want the extract error")
	}
	if got := strings.Join(*calls, " | "); got != "stop pgdata | start c1" {
		t.Fatalf("calls = %q", got)
	}
}

// Docker goes down under a backup or a restore that stopped the containers: they are started once it is
// back, and the caller is not kept waiting for that.
func TestStoppedContainersComeBackWithDocker(t *testing.T) {
	old := engineEvery
	engineEvery = time.Millisecond
	t.Cleanup(func() { engineEvery = old })
	m := NewManager("", nil)
	var asked int
	started := make(chan string, 9)
	up := false
	m.startContainers = func(_ context.Context, ids []string) error {
		if !up {
			return errors.New("open the pipe: no such file")
		}
		started <- strings.Join(ids, ",")
		return nil
	}
	m.engineAnswers = func(context.Context) bool {
		asked++
		up = asked == 3
		return up
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the backup is over
	m.startAgain(ctx, []string{"c1", "c2"})
	select {
	case got := <-started:
		if got != "c1,c2" || asked != 3 {
			t.Fatalf("started %q after %d questions", got, asked)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the containers stay stopped")
	}
}

func TestArchivesListsTheVolumesBackupsNewestFirst(t *testing.T) {
	m, _ := restoreManager(t)
	dir := t.TempDir()
	jobDir := t.TempDir()
	for _, n := range []string{"pgdata-20261201-030000.tar.gz", "pgdata-20261203-030000.tar.gz", "pgdata-old-20261202-030000.tar.gz", "redis-20261202-030000.tar.gz", "notes.txt"} {
		_ = os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	_ = os.WriteFile(filepath.Join(jobDir, "pgdata-20261202-030000.tar.gz"), []byte("x"), 0o600)
	if _, err := m.Save(BackupJob{Name: "pg", Volumes: []string{"pgdata"}, Destination: BackupDestination{Type: "local", LocalDir: jobDir}}); err != nil {
		t.Fatal(err)
	}
	arts := m.Archives("pgdata", dir)
	var names []string
	for _, a := range arts {
		names = append(names, filepath.Base(a.Location))
	}
	want := "pgdata-20261203-030000.tar.gz pgdata-20261202-030000.tar.gz pgdata-20261201-030000.tar.gz"
	if strings.Join(names, " ") != want {
		t.Fatalf("archives = %v", names)
	}
}

func TestNextRun(t *testing.T) {
	loc := time.Local
	now := time.Date(2026, 12, 14, 10, 30, 0, 0, loc)
	cases := []struct {
		name string
		job  BackupJob
		want time.Time
	}{
		{"off", BackupJob{Enabled: false, Volumes: []string{"v"}, Schedule: "daily"}, time.Time{}},
		{"never run, no time: due now", BackupJob{Enabled: true, Volumes: []string{"v"}, Schedule: "daily"}, now},
		{"daily at 03:00, ran today", BackupJob{Enabled: true, Volumes: []string{"v"}, Schedule: "daily", ScheduleTime: "03:00", LastRun: time.Date(2026, 12, 14, 3, 0, 5, 0, loc)}, time.Date(2026, 12, 15, 3, 0, 0, 0, loc)},
		{"daily at 23:15, not yet today", BackupJob{Enabled: true, Volumes: []string{"v"}, Schedule: "daily", ScheduleTime: "23:15", LastRun: time.Date(2026, 12, 13, 23, 15, 0, 0, loc)}, time.Date(2026, 12, 14, 23, 15, 0, 0, loc)},
		{"hourly", BackupJob{Enabled: true, Volumes: []string{"v"}, Schedule: "hourly", LastRun: time.Date(2026, 12, 14, 10, 0, 0, 0, loc)}, time.Date(2026, 12, 14, 11, 0, 0, 0, loc)},
		{"every 6h", BackupJob{Enabled: true, Volumes: []string{"v"}, Schedule: "every:6h", LastRun: time.Date(2026, 12, 14, 8, 0, 0, 0, loc)}, time.Date(2026, 12, 14, 14, 0, 0, 0, loc)},
	}
	for _, c := range cases {
		if got := NextRun(c.job, now); !got.Equal(c.want) {
			t.Errorf("%s: NextRun = %v, want %v", c.name, got, c.want)
		}
	}
}

// Restoring a volume that was removed makes it again: there is no data of its own to back up first.
func TestRestoreVolumeThatIsGone(t *testing.T) {
	m, calls := restoreManager(t)
	m.archive = func(context.Context, string, io.Writer) error { return fmt.Errorf("archive: %w", errNoVolume) }
	dir := t.TempDir()
	src := filepath.Join(dir, "pgdata-20261201-030000.tar.gz")
	if err := os.WriteFile(src, tarGz(t, map[string]string{"PG_VERSION": "16"}), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := m.RestoreVolume(context.Background(), "pgdata", src, RestoreOptions{SafetyBackupDir: filepath.Join(dir, "safety")})
	if err != nil || res.SafetyBackup != nil {
		t.Fatalf("err = %v, safety backup = %+v", err, res.SafetyBackup)
	}
	if got := strings.Join(*calls, " | "); !strings.Contains(got, "extract pgdata") {
		t.Fatalf("calls = %q", got)
	}
}
