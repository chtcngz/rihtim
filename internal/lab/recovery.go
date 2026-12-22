package lab

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
	"gopkg.in/yaml.v3"
)

// manualEntry is the path of an archive entry that is kept in a snapshot and never restored by it.
type manualEntry string

func (p manualEntry) Error() string {
	return fmt.Sprintf("%q (a special file, a symbolic link or an unsupported name) requires manual recovery", string(p))
}

// escapes tells whether an archive entry leaves its volume, by the archive's own (slash) rules: a name
// only Windows cannot have (a:b, nul) does not.
func escapes(name string) bool {
	clean := path.Clean(name)
	return path.IsAbs(name) || clean == ".." || strings.HasPrefix(clean, "../")
}

// tree is what an archive holds. Its identity ignores tar ordering, timestamps and archive padding.
type tree struct {
	id, manual string // manual: the first entry a restore refuses, "" when it takes them all
	size       int64
}

// treeID is the identity of an archive that can be restored.
func treeID(r io.Reader) (string, error) {
	t, err := readTree(r)
	if err == nil && t.manual != "" {
		err = manualEntry(t.manual)
	}
	if err != nil {
		return "", err
	}
	return t.id, nil
}

// readTree reads a tar, gzipped or not, to its end.
func readTree(r io.Reader) (t tree, err error) {
	in := bufio.NewReaderSize(r, 1<<20)
	r = in
	if head, _ := in.Peek(2); string(head) == "\x1f\x8b" {
		gz, err := gzip.NewReader(in)
		if err != nil {
			return t, err
		}
		defer gz.Close()
		r = gz
	}
	tr := tar.NewReader(r)
	var entries []string
	seen := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return t, err
		}
		n := path.Clean(h.Name)
		if escapes(h.Name) || seen[n] {
			return t, errors.New("unsafe or duplicate archive member")
		}
		seen[n] = true
		plain := filepath.IsLocal(h.Name) && !strings.ContainsAny(h.Name, ":\\")
		switch h.Typeflag {
		case tar.TypeDir, tar.TypeReg:
		case tar.TypeLink:
			plain = plain && filepath.IsLocal(h.Linkname)
		default:
			plain = false
		}
		if !plain && t.manual == "" {
			t.manual = n
		}
		hash := sha256.New()
		if err = json.NewEncoder(hash).Encode([]any{n, h.Typeflag, h.Mode, h.Uid, h.Gid, h.Size, h.Linkname}); err != nil {
			return t, err
		}
		size, err := io.Copy(hash, tr)
		if err != nil {
			return t, err
		}
		t.size += size
		entries = append(entries, fmt.Sprintf("%x", hash.Sum(nil)))
	}
	if len(entries) == 0 {
		return t, errors.New("empty archive")
	}
	if _, err = io.Copy(io.Discard, r); err != nil {
		return t, err
	}
	slices.Sort(entries)
	t.id = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(entries, ""))))
	return t, nil
}

func (d engine) helper(ctx context.Context) (string, error) {
	for _, tag := range []string{"alpine:3.22", "alpine:3.20"} {
		if img, e := d.query(ctx, "image", "inspect", "--format", "{{.Id}}", tag); e == nil && strings.HasPrefix(img, "sha256:") {
			return img, nil
		}
	}
	return "", errors.New("offline volume backup needs a cached alpine:3.22 or alpine:3.20 image")
}

// Only attach a newly allocated volume, never an existing project volume.
func (d engine) restoreVolume(ctx context.Context, file, project, key, image string) (string, error) {
	name := project + "_" + key
	if !volumeName.MatchString(name) || key == "" {
		return "", errors.New("invalid volume key")
	}
	in, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer in.Close()
	want, err := treeID(in)
	if err != nil {
		return "", err
	}
	if _, err = in.Seek(0, 0); err != nil {
		return "", err
	}
	if _, err = d.query(ctx, "volume", "create", "--label", "com.docker.compose.project="+project, "--label", "com.docker.compose.volume="+key, "--label", "rihtim.recovery="+project, name); err != nil {
		return "", err
	}
	if !d.owned(ctx, name, project) {
		return "", errors.New("recovery volume name collision")
	}
	helper := helperName()
	load := run.Command(ctx, "docker", "run", "--rm", "--name", helper, "--network=none", "--read-only", "-i", "--mount", "type=volume,src="+name+",dst=/data,volume-nocopy", image, "tar", "xzpf", "-", "-C", "/data")
	load.Env = d.env
	load.Stdin = in
	if err = load.Run(); err != nil {
		return name, errors.Join(fmt.Errorf("extract %s: %w", name, err), d.discard(helper))
	}
	got, err := d.volumeTree(ctx, image, name)
	if err != nil {
		return name, err
	}
	if got != want {
		return name, fmt.Errorf("volume verification failed for %s", name)
	}
	return name, nil
}

func (d engine) owned(ctx context.Context, name, project string) bool {
	label, e := d.query(ctx, "volume", "inspect", "--format", `{{index .Labels "rihtim.recovery"}}`, name)
	return e == nil && label == project
}

func renameProject(dir, project string) error {
	file := config.FileIn(dir)
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err = yaml.Unmarshal(b, &doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return errors.New("invalid project configuration")
	}
	root := doc.Content[0]
	var value *yaml.Node
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value == "project" {
			value = root.Content[i+1]
		}
	}
	if value == nil {
		value = &yaml.Node{}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "project"}, value)
	}
	value.SetString(project)
	b, err = yaml.Marshal(&doc)
	if err != nil {
		return err
	}
	return os.WriteFile(file, b, 0600)
}

// Fork restores a point in time without mutating the source. Switching back to the
// source is the rollback. No services start during recovery.
func (s ArchiveStore) Fork(ctx context.Context, root, project, id string, check func() error) (result string, err error) {
	m, err := s.read(root, project, id)
	if err != nil {
		return "", err
	}
	if err = m.restorable(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, patience(m.bytes(s)))
	defer cancel()
	next := "recovery-" + strings.ToLower(rand.Text())
	keys := map[string]string{}
	for _, name := range m.Volumes {
		key, ok := strings.CutPrefix(name, project+"_")
		if !ok || key == "" {
			return "", fmt.Errorf("custom volume %s cannot be mapped safely", name)
		}
		keys[name] = key
	}
	d := engine{run.DockerEnv()}
	var image string
	if len(keys) > 0 {
		engineID, e := d.query(ctx, "info", "--format", "{{.ID}}")
		if e != nil || engineID != m.Engine {
			return "", errors.New("Docker engine mismatch")
		}
		image, err = d.helper(ctx)
		if err != nil {
			return "", err
		}
	}
	path, err := s.Restore(root, project, id)
	if err != nil {
		return "", err
	}
	var created []string
	defer func() {
		if err == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		for _, n := range created {
			if d.owned(cleanup, n, next) {
				_, e := d.query(cleanup, "volume", "rm", n)
				err = errors.Join(err, e)
			} else {
				err = errors.Join(err, fmt.Errorf("check recovery volume %s", n))
			}
		}
		err = errors.Join(err, os.RemoveAll(path))
	}()
	folder := "workspace"
	if _, ok := m.Files["variant/rihtim.yaml"]; ok {
		folder = "variant"
		err = rebaseVariant(path, next)
	} else {
		err = renameProject(filepath.Join(path, folder), next)
	}
	if err != nil {
		return "", err
	}
	restored, err := config.Load(filepath.Join(path, folder))
	if err != nil || restored.Project != next {
		return "", errors.New("recovered configuration failed validation")
	}
	// A restored volume must also survive the CLI's first-start cleanup.
	store := state.NewStore(restored.HomeDir())
	if _, err = store.Update(func(s *state.State) { s.Fresh = false }); err != nil {
		return "", err
	}
	for k, raw := range restored.Volumes {
		props, _ := raw.(map[string]any)
		if external, _ := props["external"].(bool); external {
			return "", fmt.Errorf("external volume %s requires manual recovery", k)
		}
		if n, _ := props["name"].(string); n != "" && n != next+"_"+k {
			return "", fmt.Errorf("custom volume %s requires manual recovery", k)
		}
	}
	for _, name := range m.Volumes {
		key := keys[name]
		n, e := d.restoreVolume(ctx, filepath.Join(path, "volumes", name+".tar.gz"), next, key, image)
		if n != "" {
			created = append(created, n)
		}
		if e != nil {
			return "", e
		}
	}
	if len(keys) > 0 {
		for _, env := range [][]string{d.env, run.DockerEnv()} {
			current, e := (engine{env}).query(ctx, "info", "--format", "{{.ID}}")
			if e != nil || current != m.Engine {
				return "", errors.New("Docker engine changed during recovery")
			}
		}
	}
	if err = check(); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	dest := filepath.Join(s.Base, "."+next)
	if err = os.Rename(path, dest); err != nil {
		return "", err
	}
	return filepath.Join(dest, folder), nil
}
