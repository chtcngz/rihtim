package lab

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
)

type LogicalBackup struct {
	Service, Project, Kind, Created, Checksum, File, Engine string
	Bytes                                                   int64
}

// Use the database's own online snapshot protocol, never copy an active data directory.
func (s ArchiveStore) Live(ctx context.Context, c *config.Config, service, kind string, validate func() error) (LogicalBackup, error) {
	var zero LogicalBackup
	var dump, verify []string
	var filename string
	switch kind {
	case "postgres":
		filename = "database.dump"
		dump = []string{"sh", "-ec", `exec pg_dump -h /var/run/postgresql -U "${POSTGRES_USER:-postgres}" -d "${POSTGRES_DB:-${POSTGRES_USER:-postgres}}" -w -Fc`}
		verify = []string{"pg_restore", "--file=/dev/null", "--exit-on-error"}
	case "redis":
		filename = "dump.rdb"
		dump = []string{"sh", "-ec", `f=$(mktemp); trap 'rm -f "$f"' EXIT; redis-cli -h 127.0.0.1 --rdb "$f" >/dev/null; redis-check-rdb "$f" >/dev/null; cat "$f"`}
		verify = []string{"sh", "-ec", `f=$(mktemp); trap 'rm -f "$f"' EXIT; cat >"$f"; redis-check-rdb "$f" >/dev/null`}
	default:
		return zero, errors.New("select a supported database")
	}
	d := engine{run.DockerEnv()}
	engineID, e := d.query(ctx, "info", "--format", "{{.ID}}")
	if e != nil || engineID == "" {
		return zero, errors.New("cannot verify engine")
	}
	list, e := d.members(ctx, c)
	if e != nil {
		return zero, e
	}
	member, e := unique(list, service)
	if e != nil {
		return zero, e
	}
	base := filepath.Join(s.Base, ".logical")
	if e = os.MkdirAll(base, 0700); e != nil {
		return zero, e
	}
	tmp, e := os.MkdirTemp(base, ".pending-")
	if e != nil {
		return zero, e
	}
	defer os.RemoveAll(tmp)
	f, e := os.OpenFile(filepath.Join(tmp, filename), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return zero, e
	}
	defer f.Close()
	cmd := run.Command(ctx, "docker", append([]string{"exec", member.ID}, dump...)...)
	cmd.Env = d.env
	h := sha256.New()
	cmd.Stdout = io.MultiWriter(f, h)
	if e = cmd.Run(); e != nil {
		return zero, fmt.Errorf("%s online export failed, check local database credentials and client tools: %w", kind, e)
	}
	if e = f.Sync(); e != nil {
		return zero, e
	}
	n, e := f.Seek(0, io.SeekStart)
	if e != nil || n != 0 {
		return zero, errors.New("cannot rewind dump")
	}
	check := run.Command(ctx, "docker", append([]string{"exec", "-i", member.ID}, verify...)...)
	check.Env = d.env
	saved := sha256.New()
	check.Stdin = io.TeeReader(f, saved)
	if e = check.Run(); e != nil {
		return zero, fmt.Errorf("database rejected the saved dump: %w", e)
	}
	if _, e = io.Copy(saved, f); e != nil {
		return zero, e
	}
	sum := fmt.Sprintf("%x", h.Sum(nil))
	if fmt.Sprintf("%x", saved.Sum(nil)) != sum {
		return zero, errors.New("dump checksum mismatch")
	}
	info, e := f.Stat()
	if e != nil || info.Size() == 0 {
		return zero, errors.New("empty database export")
	}
	if e = f.Close(); e != nil {
		return zero, e
	}
	after, e := d.members(ctx, c)
	if e != nil {
		return zero, e
	}
	same, e := unique(after, service)
	if e != nil || same.ID != member.ID || same.Started != member.Started {
		return zero, errors.New("database restarted during export")
	}
	current, e := (engine{run.DockerEnv()}).query(ctx, "info", "--format", "{{.ID}}")
	if e != nil || current != engineID {
		return zero, errors.New("engine changed during export")
	}
	if e = validate(); e != nil {
		return zero, e
	}
	now := time.Now().UTC()
	dest := filepath.Join(base, now.Format("20060102T150405.000000000")+"-"+kind)
	result := LogicalBackup{service, c.Project, kind, now.Format(time.RFC3339Nano), sum, filepath.Join(dest, filename), engineID, info.Size()}
	data, e := json.MarshalIndent(result, "", "  ")
	if e != nil {
		return zero, e
	}
	if e = os.WriteFile(filepath.Join(tmp, "manifest.json"), data, 0600); e != nil {
		return zero, e
	}
	if e = os.Rename(tmp, dest); e != nil {
		return zero, e
	}
	return result, nil
}
