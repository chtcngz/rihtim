package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// BackupDestination defines where compressed volume archives are written.
type BackupDestination struct {
	Type        string `json:"type"` // local | s3
	LocalDir    string `json:"localDir,omitempty"`
	S3Endpoint  string `json:"s3Endpoint,omitempty"`
	S3Region    string `json:"s3Region,omitempty"`
	S3Bucket    string `json:"s3Bucket,omitempty"`
	S3Prefix    string `json:"s3Prefix,omitempty"`
	S3AccessKey string `json:"s3AccessKey,omitempty"`
	S3SecretKey string `json:"s3SecretKey,omitempty"`
	S3PathStyle bool   `json:"s3PathStyle,omitempty"`
}

// BackupArtifact records a single created archive.
type BackupArtifact struct {
	Volume    string    `json:"volume"`
	Location  string    `json:"location"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

// BackupJob configures a recurring or manual backup for one or more Docker volumes.
type BackupJob struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	ContextID    string   `json:"contextId,omitempty"`
	Volumes      []string `json:"volumes"`
	Schedule     string   `json:"schedule"` // hourly | daily | weekly | every:6h
	ScheduleTime string   `json:"scheduleTime,omitempty"`
	ScheduleDay  string   `json:"scheduleDay,omitempty"` // weekly only: mon | tue | wed | thu | fri | sat | sun
	Retention    int      `json:"retention"`
	// StopContainers stops the running containers that mount a volume while it is archived, and
	// starts them again after: a database copied while it writes can be inconsistent on restore.
	StopContainers bool              `json:"stopContainers,omitempty"`
	Destination    BackupDestination `json:"destination"`
	LastRun        time.Time         `json:"lastRun,omitzero"`     // left out until the job has run once
	LastStatus     string            `json:"lastStatus,omitempty"` // ok | error
	LastError      string            `json:"lastError,omitempty"`
	LastFiles      []BackupArtifact  `json:"lastFiles,omitempty"`
	// NextRun is when the scheduler runs the job next (see NextRun); List fills it, it is not saved.
	NextRun *time.Time `json:"nextRun,omitempty"`
}

// archiveFunc writes a gzipped tar of the named volume to w as it is produced.
type archiveFunc func(ctx context.Context, volumeName string, w io.Writer) error

// archiveImage is the helper image that tars a volume. It is pinned so a backup never depends on
// whatever "latest" happens to be, and so the image a machine already has keeps working offline.
const archiveImage = "alpine:3.22"

// Manager schedules and executes volume backups.
type Manager struct {
	path   string
	ctxMgr *docker.ContextManager

	mu         sync.RWMutex
	jobs       []BackupJob
	onAudit    func(action, target, status, detail string)
	onNotify   func(id, title, body string, asked bool)
	onProgress func(p RunProgress)
	archive    archiveFunc
	// stopUsers stops the running containers that mount volumeName and returns their IDs;
	// startContainers starts them again.
	stopUsers       func(ctx context.Context, volumeName string) ([]string, error)
	startContainers func(ctx context.Context, ids []string) error
	engineAnswers   func(ctx context.Context) bool
	// extract empties volumeName and unpacks the tar.gz read from r into it.
	extract func(ctx context.Context, volumeName string, r io.Reader) error

	// gate, when set, is asked before a scheduled run (SetGate).
	gate func() (done func(), err error)

	stopOnce sync.Once
	stopCh   chan struct{}
}

// DefaultConfigPath returns %APPDATA%\rihtim\backups.json.
func DefaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "backups.json")
}

// DefaultBackupDir returns a sensible default local directory for volume backups.
func DefaultBackupDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "rihtim-backups")
	}
	return filepath.Join(dir, "rihtim", "volume-backups")
}

// NewManager creates and loads a backup Manager backed by path.
func NewManager(path string, ctxMgr *docker.ContextManager) *Manager {
	m := &Manager{
		path:   path,
		ctxMgr: ctxMgr,
		stopCh: make(chan struct{}),
	}
	m.archive = defaultArchiveVolume
	m.stopUsers = defaultStopVolumeUsers
	m.startContainers = defaultStartContainers
	m.engineAnswers = defaultEngineAnswers
	m.extract = defaultExtractVolume
	m.load()
	return m
}

// SetHooks sets optional audit and desktop notification callbacks. asked: a person started the run
// (RunJob), and who called it shows how it ended; false for a scheduled one.
func (m *Manager) SetHooks(onAudit func(action, target, status, detail string), onNotify func(id, title, body string, asked bool)) {
	m.mu.Lock()
	m.onAudit = onAudit
	m.onNotify = onNotify
	m.mu.Unlock()
}

func (m *Manager) load() {
	if m.path == "" {
		return
	}
	data, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var jobs []BackupJob
	if json.Unmarshal(data, &jobs) == nil {
		m.mu.Lock()
		m.jobs = jobs
		m.mu.Unlock()
	}
}

func (m *Manager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m.jobs, "", "  ")
	if err != nil {
		return err
	}
	return files.Replace(m.path, append(data, '\n'), 0o600)
}

// List returns all configured backup jobs.
func (m *Manager) List() []BackupJob {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]BackupJob, len(m.jobs))
	copy(out, m.jobs)
	now := time.Now()
	for i := range out {
		if next := NextRun(out[i], now); !next.IsZero() {
			out[i].NextRun = &next
		}
	}
	return out
}

// Save creates or updates a BackupJob.
func (m *Manager) Save(job BackupJob) (BackupJob, error) {
	job.Name = strings.TrimSpace(job.Name)
	job.NextRun = nil
	if job.Name == "" {
		return BackupJob{}, errors.New("backup job name is required")
	}
	if len(job.Volumes) == 0 {
		return BackupJob{}, errors.New("select at least one volume to back up")
	}
	if job.Schedule == "" {
		job.Schedule = "daily"
	}
	if t := strings.TrimSpace(job.ScheduleTime); t != "" {
		hh, mm, ok := parseScheduleTime(t)
		if !ok {
			return BackupJob{}, fmt.Errorf("invalid time %q: use HH:MM between 00:00 and 23:59", t)
		}
		job.ScheduleTime = fmt.Sprintf("%02d:%02d", hh, mm)
	} else {
		job.ScheduleTime = ""
	}
	if job.Retention <= 0 {
		job.Retention = 7
	}
	if strings.EqualFold(strings.TrimSpace(job.Schedule), "weekly") {
		day := strings.ToLower(strings.TrimSpace(job.ScheduleDay))
		if day == "" {
			day = "mon"
		}
		if _, ok := weekdays[day]; !ok {
			return BackupJob{}, fmt.Errorf("unknown weekday %q for weekly backup", job.ScheduleDay)
		}
		job.ScheduleDay = day
	} else {
		job.ScheduleDay = ""
	}
	if job.Destination.Type == "" {
		job.Destination.Type = "local"
	}
	if job.Destination.Type == "local" && strings.TrimSpace(job.Destination.LocalDir) == "" {
		job.Destination.LocalDir = DefaultBackupDir()
	}
	if job.Destination.Type == "s3" && strings.TrimSpace(job.Destination.S3Bucket) == "" {
		return BackupJob{}, errors.New("S3 bucket is required")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if job.ID == "" {
		var b [4]byte
		_, _ = rand.Read(b[:])
		job.ID = "bk-" + hex.EncodeToString(b[:])
	}
	updated := false
	for i := range m.jobs {
		if m.jobs[i].ID == job.ID {
			if job.LastRun.IsZero() {
				job.LastRun = m.jobs[i].LastRun
				job.LastStatus = m.jobs[i].LastStatus
				job.LastError = m.jobs[i].LastError
				job.LastFiles = m.jobs[i].LastFiles
			}
			m.jobs[i] = job
			updated = true
			break
		}
	}
	if !updated {
		m.jobs = append(m.jobs, job)
	}
	return job, m.saveLocked()
}

// Delete removes a backup job by ID.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i, j := range m.jobs {
		if j.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("unknown backup job %q", id)
	}
	m.jobs = append(m.jobs[:idx], m.jobs[idx+1:]...)
	return m.saveLocked()
}

// ForgetVolumes takes the volumes gone tells of out of the backup jobs, and deletes the jobs left
// with none (a deleted workspace's). The backup files already made are kept. It returns the names
// of the jobs deleted.
func (m *Manager) ForgetVolumes(gone func(volume string) bool) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	var deleted []string
	kept := m.jobs[:0]
	for _, j := range m.jobs {
		vols := make([]string, 0, len(j.Volumes))
		for _, v := range j.Volumes {
			if gone(v) {
				changed = true
				continue
			}
			vols = append(vols, v)
		}
		if len(vols) == 0 && len(j.Volumes) > 0 {
			deleted = append(deleted, j.Name)
			continue
		}
		j.Volumes = vols
		kept = append(kept, j)
	}
	m.jobs = kept
	if !changed {
		return nil, nil
	}
	return deleted, m.saveLocked()
}

// Start runs the minute-resolution scheduler loop until ctx is cancelled or Stop is called.
func (m *Manager) Start(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		case now := <-ticker.C:
			m.runDue(ctx, now)
		}
	}
}

// SetGate installs what scheduled runs ask first: refused, a job stays due and is tried again at the
// next tick; let through, it calls done at its end. Runs asked for by hand are not gated here.
func (m *Manager) SetGate(gate func() (done func(), err error)) {
	m.mu.Lock()
	m.gate = gate
	m.mu.Unlock()
}

// Gate asks what SetGate installed; without one everything goes through.
func (m *Manager) Gate() (done func(), err error) {
	m.mu.RLock()
	gate := m.gate
	m.mu.RUnlock()
	if gate == nil {
		return func() {}, nil
	}
	return gate()
}

func (m *Manager) runDue(ctx context.Context, now time.Time) {
	for _, job := range m.List() {
		if job.Enabled && isDue(job, now) {
			m.runScheduled(ctx, job.ID)
		}
	}
}

func (m *Manager) runScheduled(ctx context.Context, id string) {
	done, err := m.Gate()
	if err != nil {
		return
	}
	defer done()
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	_, _ = m.runJob(runCtx, id, false)
}

// Stop stops the background scheduler.
func (m *Manager) Stop() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
}

// RunJob executes a saved backup job immediately and updates its history.
func (m *Manager) RunJob(ctx context.Context, id string) ([]BackupArtifact, error) {
	return m.runJob(ctx, id, true)
}

func (m *Manager) runJob(ctx context.Context, id string, asked bool) ([]BackupArtifact, error) {
	m.mu.RLock()
	var job BackupJob
	found := false
	for _, j := range m.jobs {
		if j.ID == id {
			job = j
			found = true
			break
		}
	}
	archiveFn := m.withStoppedUsers(m.archive, job.StopContainers)
	onAudit := m.onAudit
	onNotify := m.onNotify
	m.mu.RUnlock()
	if !found {
		return nil, fmt.Errorf("unknown backup job %q", id)
	}

	onProgress := m.progressHook()
	var artifacts []BackupArtifact
	var errs []string
	for i, vol := range job.Volumes {
		if onProgress != nil {
			onProgress(RunProgress{JobID: id, Volume: vol, Index: i + 1, Total: len(job.Volumes)})
		}
		art, err := m.backupVolume(ctx, vol, job.Destination, job.Retention, archiveFn)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", vol, err))
			continue
		}
		artifacts = append(artifacts, art)
	}

	now := time.Now()
	status := "ok"
	errMsg := ""
	if len(errs) > 0 {
		status = "error"
		errMsg = strings.Join(errs, "; ")
	}

	m.mu.Lock()
	for i := range m.jobs {
		if m.jobs[i].ID == id {
			m.jobs[i].LastRun = now
			m.jobs[i].LastStatus = status
			m.jobs[i].LastError = errMsg
			if len(artifacts) > 0 {
				m.jobs[i].LastFiles = artifacts
			}
			break
		}
	}
	_ = m.saveLocked()
	m.mu.Unlock()

	if onAudit != nil {
		detail := fmt.Sprintf("%d volume(s) backed up", len(artifacts))
		if errMsg != "" {
			detail = errMsg
		}
		onAudit("backup", job.Name, status, detail)
	}
	if onNotify != nil {
		if errMsg != "" {
			onNotify("backup-"+id, i18n.F("Backup failed: %s", job.Name), errMsg, asked)
		} else {
			onNotify("backup-"+id, i18n.F("Backup finished: %s", job.Name), i18n.F("%d volume(s) archived", len(artifacts)), asked)
		}
	}
	if onProgress != nil {
		onProgress(RunProgress{JobID: id, Index: len(job.Volumes), Total: len(job.Volumes), Done: true})
	}
	if errMsg != "" {
		return artifacts, errors.New(errMsg)
	}
	return artifacts, nil
}

// RunProgress reports which volume a running job is archiving; Done marks the end of the run.
type RunProgress struct {
	JobID  string `json:"jobId"`
	Volume string `json:"volume,omitempty"`
	Index  int    `json:"index"`
	Total  int    `json:"total"`
	Done   bool   `json:"done,omitempty"`
}

// SetProgressHook installs a callback that is told about each volume of a running job.
func (m *Manager) SetProgressHook(fn func(p RunProgress)) {
	m.mu.Lock()
	m.onProgress = fn
	m.mu.Unlock()
}

func (m *Manager) progressHook() func(p RunProgress) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.onProgress
}

// BackupVolumeNow archives a single volume immediately to dir (or DefaultBackupDir when empty).
// With stopContainers, the running containers that mount it are stopped for the copy and started again.
func (m *Manager) BackupVolumeNow(ctx context.Context, volume, dir string, stopContainers bool) (BackupArtifact, error) {
	if strings.TrimSpace(volume) == "" {
		return BackupArtifact{}, errors.New("volume name is required")
	}
	if strings.TrimSpace(dir) == "" {
		dir = DefaultBackupDir()
	}
	m.mu.RLock()
	archiveFn := m.withStoppedUsers(m.archive, stopContainers)
	onAudit := m.onAudit
	m.mu.RUnlock()

	art, err := m.backupVolume(ctx, volume, BackupDestination{Type: "local", LocalDir: dir}, 0, archiveFn)
	if onAudit != nil {
		if err != nil {
			onAudit("backup", volume, "error", err.Error())
		} else {
			onAudit("backup", volume, "ok", fmt.Sprintf("%s (%s)", art.Location, docker.FormatBytes(art.Size)))
		}
	}
	return art, err
}

func (m *Manager) backupVolume(ctx context.Context, volume string, dest BackupDestination, retention int, archiveFn archiveFunc) (BackupArtifact, error) {
	now := time.Now()
	safeVol := sanitizeFileToken(volume)
	filename := fmt.Sprintf("%s-%s.tar.gz", safeVol, now.Format("20060102-150405"))

	if dest.Type == "s3" {
		// SigV4 needs the payload's hash and length up front, so the archive is spooled to a
		// temporary file on disk (never memory) and uploaded from there.
		tmp, err := os.CreateTemp("", "rihtim-backup-*.tar.gz")
		if err != nil {
			return BackupArtifact{}, err
		}
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		size, err := writeArchive(ctx, tmp, volume, archiveFn)
		if err != nil {
			return BackupArtifact{}, err
		}
		if err := UploadS3File(ctx, dest, filename, tmpPath); err != nil {
			return BackupArtifact{}, err
		}
		prefix := strings.Trim(dest.S3Prefix, "/")
		loc := "s3://" + dest.S3Bucket + "/" + filename
		if prefix != "" {
			loc = "s3://" + dest.S3Bucket + "/" + prefix + "/" + filename
		}
		return BackupArtifact{
			Volume:    volume,
			Location:  loc,
			Size:      size,
			CreatedAt: now,
		}, nil
	}

	dir := dest.LocalDir
	if dir == "" {
		dir = DefaultBackupDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return BackupArtifact{}, err
	}
	outPath := filepath.Join(dir, filename)
	// Stream into a .partial file next to the target and rename it only once the archive is
	// complete, so a failed or cancelled run never leaves a truncated .tar.gz that looks valid
	// (or that retention would count as a good backup).
	partPath := outPath + ".partial"
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return BackupArtifact{}, err
	}
	size, err := writeArchive(ctx, f, volume, archiveFn)
	if err != nil {
		_ = os.Remove(partPath)
		return BackupArtifact{}, err
	}
	if err := os.Rename(partPath, outPath); err != nil {
		_ = os.Remove(partPath)
		return BackupArtifact{}, err
	}
	if retention > 0 {
		pruneLocalRetention(dir, safeVol, retention)
	}
	return BackupArtifact{
		Volume:    volume,
		Location:  outPath,
		Size:      size,
		CreatedAt: now,
	}, nil
}

// writeArchive streams the volume's archive into f, then syncs and closes f. It returns the
// number of bytes written. f is closed on every path.
func writeArchive(ctx context.Context, f *os.File, volume string, archiveFn archiveFunc) (int64, error) {
	cw := &countingWriter{w: f}
	err := archiveFn(ctx, volume, cw)
	if cw.err != nil {
		// Why it failed (the drive is full): the archiver saw only a broken pipe.
		err = cw.err
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return cw.n, err
}

type countingWriter struct {
	w   io.Writer
	n   int64
	err error // the first write that failed
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if err != nil && c.err == nil {
		c.err = err
	}
	return n, err
}

// isVolumeArchiveName reports whether name is an archive written by
// backupVolume for exactly safeVol: "<safeVol>-YYYYMMDD-HHMMSS.tar.gz".
// A plain prefix match is not enough, because volume "pg" would then also
// match "pg-replica-20260101-000000.tar.gz".
func isVolumeArchiveName(name, safeVol string) bool {
	const suffix = ".tar.gz"
	if !strings.HasPrefix(name, safeVol+"-") || !strings.HasSuffix(name, suffix) {
		return false
	}
	stamp := name[len(safeVol)+1 : len(name)-len(suffix)]
	if len(stamp) != len("20060102-150405") {
		return false
	}
	_, err := time.Parse("20060102-150405", stamp)
	return err == nil
}

func pruneLocalRetention(dir, safeVol string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var matching []os.FileInfo
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if isVolumeArchiveName(n, safeVol) {
			if info, err := e.Info(); err == nil {
				matching = append(matching, info)
			}
		}
	}
	if len(matching) <= keep {
		return
	}
	sort.Slice(matching, func(i, j int) bool {
		if !matching[i].ModTime().Equal(matching[j].ModTime()) {
			return matching[i].ModTime().After(matching[j].ModTime())
		}
		return matching[i].Name() > matching[j].Name()
	})
	for _, old := range matching[keep:] {
		_ = os.Remove(filepath.Join(dir, old.Name()))
	}
}

// withStoppedUsers wraps archive so that, when stop is set, the containers using the volume are
// stopped before the copy and started again after it, whether or not the copy succeeded.
// Callers hold m.mu (read).
func (m *Manager) withStoppedUsers(archive archiveFunc, stop bool) archiveFunc {
	if !stop || m.stopUsers == nil {
		return archive
	}
	stopUsers := m.stopUsers
	return func(ctx context.Context, volume string, w io.Writer) error {
		ids, err := stopUsers(ctx, volume)
		if len(ids) > 0 {
			defer m.startAgain(ctx, ids)
		}
		if err != nil {
			return fmt.Errorf("stop containers using %s: %w", volume, err)
		}
		return archive(ctx, volume, w)
	}
}

// How long the containers a backup or a restore stopped are kept in mind once Docker is gone, and how
// often it is asked whether it is back.
var (
	engineWait  = 30 * time.Minute
	engineEvery = 5 * time.Second
)

// startAgain starts the containers stopped for a backup or a restore. ctx may be over by then: they
// must come back regardless. Where Docker went down meanwhile, they are started when it is back,
// without keeping the caller: nothing else would, as they were stopped when it went.
func (m *Manager) startAgain(ctx context.Context, ids []string) {
	start, answers := m.startContainers, m.engineAnswers
	if start == nil {
		return
	}
	ctx = run.PinDocker(context.WithoutCancel(ctx))
	try := func() error {
		sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return start(sctx, ids)
	}
	if try() == nil || answers == nil {
		return
	}
	go func() {
		for end := time.Now().Add(engineWait); time.Now().Before(end); {
			select {
			case <-m.stopCh:
				return
			case <-time.After(engineEvery):
			}
			if answers(ctx) {
				_ = try()
				return
			}
		}
	}()
}

func defaultEngineAnswers(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return run.Command(ctx, "docker", "version", "--format", "{{.Server.Version}}").Run() == nil
}

func defaultStopVolumeUsers(ctx context.Context, volumeName string) ([]string, error) {
	var stdout, stderr bytes.Buffer
	cmd := run.Command(ctx, "docker", "ps", "-q", "--filter", "volume="+volumeName)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	ids := strings.Fields(stdout.String())
	if len(ids) == 0 {
		return nil, nil
	}
	stderr.Reset()
	stop := run.Command(ctx, "docker", append([]string{"stop"}, ids...)...)
	stop.Stderr = &stderr
	if err := stop.Run(); err != nil {
		// Some may have stopped: hand them all back so they are started again.
		return ids, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return ids, nil
}

func defaultStartContainers(ctx context.Context, ids []string) error {
	var stderr bytes.Buffer
	cmd := run.Command(ctx, "docker", append([]string{"start"}, ids...)...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// errNoVolume: the volume to archive is not there.
var errNoVolume = errors.New("there is no such volume")

func defaultArchiveVolume(ctx context.Context, volumeName string, w io.Writer) error {
	// Docker makes a volume that is not there when it is mounted: its empty archive would pass for a
	// good backup, and push the real ones out of what is kept.
	var why bytes.Buffer
	look := run.Command(ctx, "docker", "volume", "inspect", volumeName)
	look.Stderr = &why
	if err := look.Run(); err != nil {
		if strings.Contains(strings.ToLower(why.String()), "no such volume") {
			return fmt.Errorf("archive volume %s: %w", volumeName, errNoVolume)
		}
		return fmt.Errorf("archive volume %s: %w: %s", volumeName, err, strings.TrimSpace(why.String()))
	}
	if err := ensureArchiveImage(ctx); err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd := run.Command(ctx, "docker", "run", "--rm", "-v", volumeName+":/backup-src:ro", archiveImage, "tar", "czf", "-", "-C", "/backup-src", "--exclude", "./"+restoreStage, ".")
	cmd.Stdout = w
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("archive volume %s: %w: %s", volumeName, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// EnsureImage, where it is set, pulls an image the engine does not have through the registries
// Rıhtım pulls from (internal/pull, set by the app). Without it, docker pull does.
var EnsureImage func(ctx context.Context, image, reason string) error

// ArchiveImage is the helper image backups and restores run (to prepare it ahead of time).
func ArchiveImage() string { return archiveImage }

// ensureArchiveImage makes sure the helper image is present, pulling it once if needed, and
// explains what to do when it can't be pulled (most often: the machine is offline).
func ensureArchiveImage(ctx context.Context) error {
	if err := run.Command(ctx, "docker", "image", "inspect", archiveImage).Run(); err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if EnsureImage != nil {
		if err := EnsureImage(ctx, archiveImage, "backups"); err != nil {
			return fmt.Errorf("backups need the %s image to read the volume, and it is not on this machine and could not be pulled (%v). Connect to the internet or a registry, or load it from a file, then try again", archiveImage, err)
		}
		return nil
	}
	var stderr bytes.Buffer
	cmd := run.Command(ctx, "docker", "pull", archiveImage)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("backups need the %s image to read the volume, and it is not on this machine and could not be pulled (%s). Connect to the internet or a registry mirror and run \"docker pull %s\" once, then try again",
			archiveImage, firstLine(strings.TrimSpace(stderr.String()), err), archiveImage)
	}
	return nil
}

func firstLine(s string, fallback error) string {
	if s == "" {
		return fallback.Error()
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

func sameDay(a, b time.Time) bool {
	y1, m1, d1 := a.In(b.Location()).Date()
	y2, m2, d2 := b.Date()
	return y1 == y2 && m1 == m2 && d1 == d2
}

func isDue(job BackupJob, now time.Time) bool {
	if _, _, ok := parseScheduleTime(job.ScheduleTime); !ok {
		// A stored time that does not parse (saved before validation existed) is ignored,
		// so the job runs on its plain interval instead of at midnight.
		job.ScheduleTime = ""
	}
	sched := strings.ToLower(strings.TrimSpace(job.Schedule))
	if sched == "weekly" {
		if wd, ok := weekdays[strings.ToLower(strings.TrimSpace(job.ScheduleDay))]; ok {
			// Runs once on the chosen weekday, at or after the chosen time.
			if now.Weekday() != wd {
				return false
			}
			if job.ScheduleTime != "" && !pastScheduleTimeToday(job.ScheduleTime, now) {
				return false
			}
			return job.LastRun.IsZero() || !sameDay(job.LastRun, now)
		}
	}
	if job.LastRun.IsZero() {
		if job.ScheduleTime == "" {
			return true
		}
		return pastScheduleTimeToday(job.ScheduleTime, now)
	}
	switch {
	case sched == "hourly":
		return now.Sub(job.LastRun) >= time.Hour
	case sched == "weekly": // older jobs saved without a weekday
		if job.ScheduleTime != "" {
			return now.Sub(job.LastRun) >= 6*24*time.Hour && pastScheduleTimeToday(job.ScheduleTime, now)
		}
		return now.Sub(job.LastRun) >= 7*24*time.Hour
	case strings.HasPrefix(sched, "every:"):
		d, err := time.ParseDuration(strings.TrimPrefix(sched, "every:"))
		if err != nil || d <= 0 {
			return false
		}
		return now.Sub(job.LastRun) >= d
	default: // "daily"
		if job.ScheduleTime != "" {
			if !pastScheduleTimeToday(job.ScheduleTime, now) {
				return false
			}
			return !sameDay(job.LastRun, now)
		}
		return now.Sub(job.LastRun) >= 24*time.Hour
	}
}

func pastScheduleTimeToday(hhmm string, now time.Time) bool {
	hh, mm, ok := parseScheduleTime(hhmm)
	if !ok {
		return false
	}
	target := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
	return !now.Before(target)
}

// parseScheduleTime reads "HH:MM" (or "H:MM") as a time of day between 00:00 and 23:59.
func parseScheduleTime(hhmm string) (hh, mm int, ok bool) {
	hhStr, mmStr, found := strings.Cut(strings.TrimSpace(hhmm), ":")
	if !found || len(hhStr) == 0 || len(hhStr) > 2 || len(mmStr) != 2 {
		return 0, 0, false
	}
	hh, err1 := strconv.Atoi(hhStr)
	mm, err2 := strconv.Atoi(mmStr)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, false
	}
	return hh, mm, true
}

func sanitizeFileToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "volume"
	}
	return b.String()
}
