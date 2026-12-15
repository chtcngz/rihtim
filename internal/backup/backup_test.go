package backup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestBackupJobCRUDAndLocalRetention(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "backups.json")
	outDir := filepath.Join(dir, "archives")

	mgr := NewManager(cfgPath, docker.NewContextManager(filepath.Join(dir, "contexts.json")))
	mgr.archive = func(_ context.Context, vol string) ([]byte, error) {
		return []byte("fake-tar-gz-" + vol), nil
	}

	job, err := mgr.Save(BackupJob{
		Name:      "Postgres Daily",
		Enabled:   true,
		Volumes:   []string{"pgdata"},
		Schedule:  "daily",
		Retention: 2,
		Destination: BackupDestination{
			Type:     "local",
			LocalDir: outDir,
		},
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Seed 2 older files so retention=2 prunes the oldest after running.
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	old1 := filepath.Join(outDir, "pgdata-20260101-010000.tar.gz")
	old2 := filepath.Join(outDir, "pgdata-20260102-010000.tar.gz")
	_ = os.WriteFile(old1, []byte("old1"), 0o600)
	_ = os.WriteFile(old2, []byte("old2"), 0o600)
	_ = os.Chtimes(old1, time.Now().Add(-48*time.Hour), time.Now().Add(-48*time.Hour))
	_ = os.Chtimes(old2, time.Now().Add(-24*time.Hour), time.Now().Add(-24*time.Hour))

	arts, err := mgr.RunJob(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("RunJob: %v", err)
	}
	if len(arts) != 1 || arts[0].Size != int64(len("fake-tar-gz-pgdata")) {
		t.Fatalf("unexpected artifacts: %+v", arts)
	}
	entries, _ := os.ReadDir(outDir)
	if len(entries) != 2 {
		t.Fatalf("expected retention=2 files, got %d", len(entries))
	}
	if _, err := os.Stat(old1); !os.IsNotExist(err) {
		t.Fatalf("expected oldest backup %s to be pruned", old1)
	}

	// Reload persistence check.
	mgr2 := NewManager(cfgPath, nil)
	if len(mgr2.List()) != 1 || mgr2.List()[0].LastStatus != "ok" {
		t.Fatalf("reloaded jobs = %+v", mgr2.List())
	}
}

func TestIsDueSchedules(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 30, 0, 0, time.UTC)

	if !isDue(BackupJob{Schedule: "hourly", LastRun: now.Add(-65 * time.Minute)}, now) {
		t.Error("hourly should be due after 65m")
	}
	if isDue(BackupJob{Schedule: "hourly", LastRun: now.Add(-20 * time.Minute)}, now) {
		t.Error("hourly should not be due after 20m")
	}
	if !isDue(BackupJob{Schedule: "daily", ScheduleTime: "09:00", LastRun: now.Add(-24 * time.Hour)}, now) {
		t.Error("daily should be due after scheduled time today")
	}
	if isDue(BackupJob{Schedule: "daily", ScheduleTime: "09:00", LastRun: now.Add(-1 * time.Hour)}, now) {
		t.Error("daily already ran today after 09:00")
	}
	if !isDue(BackupJob{Schedule: "every:4h", LastRun: now.Add(-5 * time.Hour)}, now) {
		t.Error("every:4h should be due after 5h")
	}
}

func TestIsDueWeeklyOnChosenDay(t *testing.T) {
	fri := time.Date(2026, 12, 11, 10, 30, 0, 0, time.UTC) // a Friday
	job := BackupJob{Schedule: "weekly", ScheduleDay: "fri", ScheduleTime: "09:00"}

	if !isDue(job, fri) {
		t.Error("weekly fri 09:00 should be due on Friday 10:30 when it never ran")
	}
	job.LastRun = fri.Add(-7 * 24 * time.Hour)
	if !isDue(job, fri) {
		t.Error("weekly fri should be due a week after last Friday's run")
	}
	job.LastRun = fri.Add(-2 * 24 * time.Hour) // a manual run on Wednesday
	if !isDue(job, fri) {
		t.Error("a manual run earlier in the week must not skip the chosen day")
	}
	job.LastRun = fri.Add(-30 * time.Minute)
	if isDue(job, fri) {
		t.Error("weekly already ran this Friday")
	}
	job.LastRun = time.Time{}
	if isDue(job, fri.Add(-2*time.Hour)) {
		t.Error("weekly should wait for 09:00 on Friday")
	}
	if isDue(job, fri.Add(24*time.Hour)) {
		t.Error("weekly fri should not run on Saturday")
	}
	job.LastRun = fri.Add(-8 * 24 * time.Hour)
	if isDue(job, fri.Add(-24*time.Hour)) {
		t.Error("weekly fri should not run on Thursday even if a week has passed")
	}
}

func TestUploadS3SigV4(t *testing.T) {
	var authHeader, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		if r.Header.Get("X-Amz-Content-Sha256") == "" || r.Header.Get("X-Amz-Date") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	err := UploadS3(context.Background(), BackupDestination{
		Type:        "s3",
		S3Endpoint:  srv.URL,
		S3Region:    "eu-central-1",
		S3Bucket:    "rihtim-backups",
		S3Prefix:    "prod",
		S3AccessKey: "AKIAEXAMPLE",
		S3SecretKey: "secret-key",
		S3PathStyle: true,
	}, "pgdata.tar.gz", []byte("archive-bytes"))
	if err != nil {
		t.Fatalf("UploadS3: %v", err)
	}
	if gotPath != "/rihtim-backups/prod/pgdata.tar.gz" {
		t.Fatalf("gotPath = %q", gotPath)
	}
	if !strings.HasPrefix(authHeader, "AWS4-HMAC-SHA256 Credential=AKIAEXAMPLE/") || !strings.Contains(authHeader, "Signature=") {
		t.Fatalf("unexpected SigV4 Authorization header: %q", authHeader)
	}
}

func TestScheduleTimeValidation(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "backups.json"), nil)
	base := BackupJob{Name: "db", Volumes: []string{"pgdata"}, Schedule: "daily"}

	for _, bad := range []string{"25:99", "24:00", "12:60", "abc", "12", "1:5", "-1:00"} {
		j := base
		j.ScheduleTime = bad
		if _, err := mgr.Save(j); err == nil {
			t.Errorf("Save accepted invalid time %q", bad)
		}
	}
	j := base
	j.ScheduleTime = "3:05"
	saved, err := mgr.Save(j)
	if err != nil {
		t.Fatalf("Save(3:05): %v", err)
	}
	if saved.ScheduleTime != "03:05" {
		t.Errorf("ScheduleTime = %q, want 03:05", saved.ScheduleTime)
	}

	// A stored invalid time must not make the job run at the start of the day.
	now := time.Date(2026, 12, 11, 0, 1, 0, 0, time.UTC)
	if isDue(BackupJob{Schedule: "daily", ScheduleTime: "25:99", LastRun: now.Add(-2 * time.Hour)}, now) {
		t.Error("daily with invalid time should fall back to 24h interval, not run at 00:01")
	}
	if pastScheduleTimeToday("25:99", now) {
		t.Error("pastScheduleTimeToday should be false for an invalid time")
	}
}

func TestNeverRunJobOmitsLastRun(t *testing.T) {
	b, err := json.Marshal(BackupJob{Name: "db"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "lastRun") {
		t.Errorf("never-run job serialised lastRun: %s", b)
	}
}

func TestRunJobReportsProgress(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(filepath.Join(dir, "backups.json"), nil)
	mgr.archive = func(ctx context.Context, v string) ([]byte, error) { return []byte("x"), nil }
	job, err := mgr.Save(BackupJob{Name: "two", Volumes: []string{"a", "b"}, Destination: BackupDestination{Type: "local", LocalDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	var got []RunProgress
	mgr.SetProgressHook(func(p RunProgress) { got = append(got, p) })
	if _, err := mgr.RunJob(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Volume != "a" || got[1].Index != 2 || !got[2].Done {
		t.Errorf("progress = %+v", got)
	}
}

func TestPruneLocalRetentionOnlyTouchesExactVolume(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, age time.Duration) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-age)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	write("pg-20260101-000000.tar.gz", 3*time.Hour)
	write("pg-20260101-010000.tar.gz", 2*time.Hour)
	write("pg-20260101-020000.tar.gz", 1*time.Hour)
	others := []string{
		"pg-replica-20251201-000000.tar.gz",
		"pg-replica-20251201-010000.tar.gz",
		"pg-replica-20251201-020000.tar.gz",
		"pg-notes.tar.gz",
	}
	for i, n := range others {
		write(n, time.Duration(10+i)*time.Hour)
	}

	pruneLocalRetention(dir, "pg", 1)

	if _, err := os.Stat(filepath.Join(dir, "pg-20260101-020000.tar.gz")); err != nil {
		t.Fatalf("newest pg archive should be kept: %v", err)
	}
	for _, n := range []string{"pg-20260101-000000.tar.gz", "pg-20260101-010000.tar.gz"} {
		if _, err := os.Stat(filepath.Join(dir, n)); !os.IsNotExist(err) {
			t.Fatalf("old pg archive %s should be pruned, stat err=%v", n, err)
		}
	}
	for _, n := range others {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("%s belongs to another volume and must not be deleted: %v", n, err)
		}
	}
}

func TestStopContainersDuringBackup(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(filepath.Join(dir, "backups.json"), nil)
	var events []string
	mgr.stopUsers = func(_ context.Context, vol string) ([]string, error) {
		events = append(events, "stop "+vol)
		return []string{"c1"}, nil
	}
	mgr.startContainers = func(_ context.Context, ids []string) error {
		events = append(events, "start "+strings.Join(ids, ","))
		return nil
	}
	mgr.archive = func(_ context.Context, vol string) ([]byte, error) {
		events = append(events, "archive "+vol)
		return []byte("x"), nil
	}

	// Live (default): containers are left alone.
	if _, err := mgr.BackupVolumeNow(context.Background(), "pgdata", dir, false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(events, "|"); got != "archive pgdata" {
		t.Fatalf("live backup events = %q", got)
	}

	// Stopped: stop, copy, start again, in that order.
	events = nil
	if _, err := mgr.BackupVolumeNow(context.Background(), "pgdata", dir, true); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(events, "|"); got != "stop pgdata|archive pgdata|start c1" {
		t.Fatalf("stopped backup events = %q", got)
	}

	// A failed copy still starts the containers again.
	events = nil
	mgr.archive = func(_ context.Context, vol string) ([]byte, error) {
		events = append(events, "archive "+vol)
		return nil, os.ErrPermission
	}
	job, err := mgr.Save(BackupJob{Name: "db", Volumes: []string{"pgdata"}, StopContainers: true, Destination: BackupDestination{Type: "local", LocalDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.RunJob(context.Background(), job.ID); err == nil {
		t.Fatal("expected the job to fail")
	}
	if got := strings.Join(events, "|"); got != "stop pgdata|archive pgdata|start c1" {
		t.Fatalf("failed backup events = %q", got)
	}
}
