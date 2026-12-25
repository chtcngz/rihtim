package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	mgr.archive = func(_ context.Context, vol string, w io.Writer) error {
		_, err := io.WriteString(w, "fake-tar-gz-"+vol)
		return err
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

func TestFailedArchiveLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager("", nil)
	mgr.archive = func(_ context.Context, _ string, w io.Writer) error {
		_, _ = io.WriteString(w, "half an archive")
		return errors.New("tar died")
	}
	if _, err := mgr.BackupVolumeNow(context.Background(), "pgdata", dir, false); err == nil {
		t.Fatal("expected an error")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("a failed backup left files behind: %v", entries)
	}
}

// The drive fills up: that is what is told, not what the archiver saw of it (a broken pipe).
func TestArchiveTellsWhyTheDriveRefused(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "a.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	f.Close() // refuses what is written
	_, err = writeArchive(context.Background(), f, "v", func(_ context.Context, _ string, w io.Writer) error {
		_, _ = w.Write([]byte("x"))
		return errors.New("exit status 1: write /dev/stdout: broken pipe")
	})
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("err %v, want the file's own", err)
	}
}

func TestS3BackupStreamsThroughDisk(t *testing.T) {
	payload := strings.Repeat("0123456789", 100_000) // 1 MB
	var got []byte
	var gotLen int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotLen = r.ContentLength
		got, _ = io.ReadAll(r.Body)
		if r.Header.Get("X-Amz-Content-Sha256") != sha256Hex([]byte(payload)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	mgr := NewManager("", nil)
	mgr.archive = func(_ context.Context, _ string, w io.Writer) error {
		for i := 0; i < len(payload); i += 4096 {
			end := min(i+4096, len(payload))
			if _, err := io.WriteString(w, payload[i:end]); err != nil {
				return err
			}
		}
		return nil
	}
	art, err := mgr.backupVolume(context.Background(), "pgdata", BackupDestination{
		Type: "s3", S3Endpoint: srv.URL, S3Bucket: "b", S3AccessKey: "a", S3SecretKey: "s", S3PathStyle: true,
	}, 0, mgr.archive)
	if err != nil {
		t.Fatalf("backupVolume: %v", err)
	}
	if string(got) != payload || gotLen != int64(len(payload)) || art.Size != int64(len(payload)) {
		t.Fatalf("upload mismatch: got %d bytes, Content-Length %d, artifact size %d", len(got), gotLen, art.Size)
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
	mgr.archive = func(ctx context.Context, v string, w io.Writer) error { _, err := io.WriteString(w, "x"); return err }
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
	mgr.archive = func(_ context.Context, vol string, w io.Writer) error {
		events = append(events, "archive "+vol)
		_, err := io.WriteString(w, "x")
		return err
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
	mgr.archive = func(_ context.Context, vol string, w io.Writer) error {
		events = append(events, "archive "+vol)
		return os.ErrPermission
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

// Refused by the gate, a due job does not run, records nothing and stays due; let through, the gate
// is held for the run.
func TestScheduledJobsAskTheGate(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(filepath.Join(dir, "backups.json"), nil)
	held, runs := 0, 0
	mgr.archive = func(ctx context.Context, v string, w io.Writer) error {
		if runs++; held != 1 {
			t.Errorf("gate held %d times during the run", held)
		}
		_, err := io.WriteString(w, "x")
		return err
	}
	job, err := mgr.Save(BackupJob{Name: "j", Enabled: true, Schedule: "hourly", Volumes: []string{"a"}, Destination: BackupDestination{Type: "local", LocalDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetGate(func() (func(), error) { return nil, errors.New("restore in progress") })
	mgr.runDue(t.Context(), time.Now())
	if j := mgr.List()[0]; runs != 0 || j.ID != job.ID || !j.LastRun.IsZero() || j.LastStatus != "" {
		t.Fatalf("ran against the gate: %d runs, %+v", runs, j)
	}
	mgr.SetGate(func() (func(), error) { held++; return func() { held-- }, nil })
	mgr.runDue(t.Context(), time.Now())
	if j := mgr.List()[0]; runs != 1 || held != 0 || j.LastStatus != "ok" {
		t.Fatalf("not run once let through: %d runs, held %d, %+v", runs, held, j)
	}
}

// A run a person asked for is marked: the window shows its end itself. A scheduled one is not.
func TestANoticeSaysWhoAskedForTheRun(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(filepath.Join(dir, "backups.json"), nil)
	fail := false
	mgr.archive = func(_ context.Context, _ string, w io.Writer) error {
		if fail {
			return os.ErrPermission
		}
		_, err := io.WriteString(w, "x")
		return err
	}
	var told []string
	mgr.SetHooks(nil, func(_, title, _ string, asked bool) { told = append(told, fmt.Sprint(title, " ", asked)) })
	job, err := mgr.Save(BackupJob{Name: "db", Volumes: []string{"pgdata"}, Destination: BackupDestination{Type: "local", LocalDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	for _, fail = range []bool{false, true} {
		_, _ = mgr.RunJob(context.Background(), job.ID)
		mgr.runScheduled(context.Background(), job.ID)
	}
	want := "Backup finished: db true|Backup finished: db false|Backup failed: db true|Backup failed: db false"
	if got := strings.Join(told, "|"); got != want {
		t.Fatalf("got %q", got)
	}
}
