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
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
)

type Snapshot struct {
	Invalid                            bool
	ID, Created, Project, Root, Engine string
	Files                              map[string]string
	Volumes                            []string
	Version                            int
	// Manual names the volumes archived but not restorable here, with the entry in the way (a
	// symbolic link, a special file): their archive has to be unpacked by hand.
	Manual map[string]string `json:",omitempty"`
	// Outside is what the volumes' containers use that is not in here. Null: a snapshot without
	// volumes, or one from before this was recorded.
	Outside []Outside
	// Bytes is what the volumes hold, unpacked.
	Bytes int64 `json:",omitempty"`
	// stamps tell, right after a capture, whether a volume was written to since (engine.stamps).
	stamps map[string]string
}
type ArchiveStore struct{ Base string }

func NewArchiveStore(root string) (ArchiveStore, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ArchiveStore{}, err
	}
	return ArchiveStore{filepath.Join(dir, "rihtim", "snapshots", fmt.Sprintf("%x", sha256.Sum256([]byte(root))))}, nil
}

func sources(c *config.Config) ([]string, error) {
	files := append([]string{c.File}, c.ComposeFiles()...)
	files = append(files, c.ComposeInputs...)
	if c.Compose != nil {
		files = append(files, c.Compose.EnvFiles...)
	}
	for _, s := range c.Services {
		files = append(files, s.EnvFiles...)
	}
	for _, p := range []string{".env", filepath.Join(".rihtim", "state.json")} {
		if c.IsVariant() && p != ".env" {
			continue
		}
		if _, err := os.Lstat(c.Abs(p)); err == nil {
			files = append(files, p)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	var names []string
	for _, p := range files {
		n, err := filepath.Rel(c.Root, c.Abs(p))
		if err != nil || !filepath.IsLocal(n) {
			return nil, errors.New("snapshot input outside workspace")
		}
		names = append(names, filepath.ToSlash(n))
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func digest(src *os.Root, name string, dst *os.Root) (string, error) {
	if !filepath.IsLocal(name) || strings.ContainsAny(name, ":\\") || filepath.ToSlash(filepath.Clean(name)) != name {
		return "", errors.New("invalid snapshot path")
	}
	info, err := src.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("only regular snapshot files are supported")
	}
	f, err := src.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	var w io.Writer = hash
	var out *os.File
	if dst != nil {
		if err = dst.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return "", err
		}
		out, err = dst.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		w = io.MultiWriter(hash, out)
	}
	_, err = io.Copy(w, f)
	if out != nil {
		err = errors.Join(err, out.Sync(), out.Close())
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func (s ArchiveStore) Capture(ctx context.Context, c *config.Config, data bool, validate func() error) (Snapshot, error) {
	var m Snapshot
	names, err := sources(c)
	if err != nil {
		return m, err
	}
	if err = os.MkdirAll(s.Base, 0700); err != nil {
		return m, err
	}
	tmp, err := os.MkdirTemp(s.Base, ".pending-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(tmp)
	src, err := os.OpenRoot(c.Root)
	if err != nil {
		return m, err
	}
	defer src.Close()
	workspace := filepath.Join(tmp, "workspace")
	if err = os.Mkdir(workspace, 0700); err != nil {
		return m, err
	}
	dst, err := os.OpenRoot(workspace)
	if err != nil {
		return m, err
	}
	defer dst.Close()
	m = Snapshot{Version: 1, Root: c.HomeDir(), Project: c.Project, Created: time.Now().UTC().Format(time.RFC3339Nano), Files: map[string]string{}, Volumes: []string{}}
	if c.IsVariant() {
		if err = variantInputs(c, tmp, &m, false); err != nil {
			return Snapshot{}, err
		}
	}
	for _, n := range names {
		sum, e := digest(src, n, dst)
		if e != nil {
			return Snapshot{}, e
		}
		m.Files["workspace/"+n] = sum
	}
	if data {
		if err = captureVolumes(ctx, c, tmp, &m); err != nil {
			return Snapshot{}, err
		}
	}
	if err = validate(); err != nil {
		return Snapshot{}, err
	}
	if c.IsVariant() {
		if err = variantInputs(c, tmp, &m, true); err != nil {
			return Snapshot{}, err
		}
	}
	after, err := sources(c)
	if err != nil || !slices.Equal(names, after) {
		return Snapshot{}, errors.New("workspace inputs changed")
	}
	for _, n := range names {
		if err = ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		sum, e := digest(src, n, nil)
		stored, readErr := digest(dst, n, nil)
		if e != nil || readErr != nil || stored != sum || sum != m.Files["workspace/"+n] {
			return Snapshot{}, errors.New("workspace changed during capture")
		}
	}
	if err = dst.Close(); err != nil {
		return Snapshot{}, err
	}
	if len(m.Volumes) > 0 {
		current, e := (engine{run.DockerEnv()}).query(ctx, "info", "--format", "{{.ID}}")
		if e != nil || current != m.Engine {
			return Snapshot{}, errors.New("Docker engine changed during capture")
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return Snapshot{}, err
	}
	m.ID = fmt.Sprintf("%x", sha256.Sum256(b))
	f, err := os.OpenFile(filepath.Join(tmp, "manifest.json"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return Snapshot{}, err
	}
	_, writeErr := f.Write(b)
	if err = errors.Join(writeErr, f.Sync(), f.Close(), ctx.Err()); err != nil {
		return Snapshot{}, err
	}
	if err = os.Rename(tmp, filepath.Join(s.Base, m.ID)); err != nil {
		return Snapshot{}, err
	}
	return m, nil
}

func (s ArchiveStore) read(root, project, id string) (Snapshot, error) {
	var m Snapshot
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return m, errors.New("invalid snapshot ID")
	}
	dir, err := os.OpenRoot(s.Base)
	if err != nil {
		return m, err
	}
	defer dir.Close()
	b, err := dir.ReadFile(id + "/manifest.json")
	if err != nil {
		return m, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(b)) != id || json.Unmarshal(b, &m) != nil || m.Invalid || m.Version != 1 || m.Root != root || m.Project != project || len(m.Files) == 0 {
		return Snapshot{}, errors.New("invalid snapshot manifest or workspace mismatch")
	}
	if _, err := time.Parse(time.RFC3339Nano, m.Created); err != nil {
		return Snapshot{}, errors.New("invalid snapshot timestamp")
	}
	for _, name := range m.Volumes {
		if !volumeName.MatchString(name) || m.Engine == "" || m.Files["volumes/"+name+".tar.gz"] == "" {
			return Snapshot{}, errors.New("incomplete volume manifest")
		}
	}
	m.ID = id
	return m, nil
}

func (s ArchiveStore) List(root, project string) ([]Snapshot, error) {
	list := []Snapshot{}
	entries, err := os.ReadDir(s.Base)
	if os.IsNotExist(err) {
		return list, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		m, err := s.read(root, project, entry.Name())
		if err != nil {
			m = Snapshot{ID: entry.Name(), Invalid: true}
		}
		list = append(list, m)
	}
	slices.SortFunc(list, func(a, b Snapshot) int { return strings.Compare(b.Created, a.Created) })
	return list, nil
}

// Restore publishes an isolated recovery directory. Never replace a running workspace.
func (s ArchiveStore) Restore(root, project, id string) (string, error) {
	m, err := s.read(root, project, id)
	if err != nil {
		return "", err
	}
	base, err := os.OpenRoot(s.Base)
	if err != nil {
		return "", err
	}
	defer base.Close()
	src, err := base.OpenRoot(id)
	if err != nil {
		return "", err
	}
	defer src.Close()
	tmp, err := os.MkdirTemp(s.Base, ".restore-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	dst, err := os.OpenRoot(tmp)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	for n, want := range m.Files {
		if !strings.HasPrefix(n, "workspace/") && !strings.HasPrefix(n, "variant/") && !strings.HasPrefix(n, "volumes/") {
			return "", errors.New("invalid snapshot file scope")
		}
		sum, err := digest(src, n, dst)
		if err != nil {
			return "", err
		}
		stored, readErr := digest(dst, n, nil)
		if sum != want || readErr != nil || stored != want {
			return "", fmt.Errorf("checksum mismatch for %s", n)
		}
	}
	if err = dst.Close(); err != nil {
		return "", err
	}
	path := filepath.Join(s.Base, ".recovered-"+strings.TrimPrefix(filepath.Base(tmp), ".restore-"))
	if err = os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

func variantInputs(c *config.Config, tmp string, m *Snapshot, verify bool) error {
	src, err := os.OpenRoot(c.HomeDir())
	if err != nil {
		return err
	}
	defer src.Close()
	data, err := src.ReadFile("rihtim.yaml")
	if err != nil {
		return err
	}
	v, ok, err := config.ReadVariant(data)
	if err != nil || !ok || v.Project != c.Project {
		return errors.New("invalid variant")
	}
	base := v.Base
	if !filepath.IsAbs(base) {
		base = filepath.Join(c.HomeDir(), base)
	}
	if filepath.Clean(base) != filepath.Clean(c.Root) {
		return errors.New("nested or changed variant base")
	}
	dest := filepath.Join(tmp, "variant")
	if !verify {
		if err = os.Mkdir(dest, 0700); err != nil {
			return err
		}
	}
	dst, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer dst.Close()
	for _, n := range []string{"rihtim.yaml", ".rihtim/state.json", ".env"} {
		key := "variant/" + n
		if _, err := src.Lstat(n); os.IsNotExist(err) && n != "rihtim.yaml" && m.Files[key] == "" {
			continue
		}
		if verify {
			got, e := digest(src, n, nil)
			saved, r := digest(dst, n, nil)
			if e != nil || r != nil || saved != got || got != m.Files[key] {
				return errors.New("variant inputs changed during capture")
			}
		} else {
			sum, e := digest(src, n, dst)
			if e != nil {
				return e
			}
			m.Files[key] = sum
		}
	}
	return nil
}

func rebaseVariant(tmp, project string) error {
	dir := filepath.Join(tmp, "variant")
	b, err := os.ReadFile(filepath.Join(dir, "rihtim.yaml"))
	if err != nil {
		return err
	}
	v, ok, err := config.ReadVariant(b)
	if err != nil || !ok {
		return errors.New("invalid archived variant")
	}
	v.Base = "../workspace"
	v.Project = project
	return config.WriteVariant(dir, v)
}

// bytes is what the volumes hold, unpacked; for a snapshot that does not tell, a high guess.
func (m Snapshot) bytes(s ArchiveStore) int64 {
	if m.Bytes > 0 {
		return m.Bytes
	}
	var sum int64
	for _, n := range m.Volumes {
		if info, e := os.Stat(filepath.Join(s.Base, m.ID, "volumes", n+".tar.gz")); e == nil {
			sum += info.Size() * 10
		}
	}
	return sum
}
