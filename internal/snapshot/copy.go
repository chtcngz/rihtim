package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

const copyPrefix = ".copy-"

// copying is on disk while a workspace is made from a snapshot, for tidy to undo it after a crash.
type copying struct{ Dest, Project string }

// CopyTo makes a workspace of its own from a snapshot in the folder dest, which must not exist, as
// the compose project named project. The one the snapshot is of is not touched. check looks at the
// new workspace before its volumes are filled, and is given their names.
func (s Store) CopyTo(ctx context.Context, id, dest, project string, progress Progress, check func(root string, volumes []string) error) (err error) {
	release, err := s.lock()
	if err != nil {
		return err
	}
	defer release()
	ctx = run.PinDocker(ctx)
	s.tidy(ctx)
	m, err := s.Get(id)
	if err != nil {
		return err
	}
	if project == "" || project == m.Project {
		return errors.New(i18n.T("The new workspace needs another project name"))
	}
	if err = s.check(ctx, m, progress); err != nil {
		return err
	}
	if len(m.Volumes) > 0 {
		used, err := query(ctx, "volume", "ls", "-q", "--filter", "label="+projectLabel+"="+project)
		if err != nil {
			return err
		}
		if used != "" {
			return errors.New(i18n.F("Docker already has volumes of a project named %s. Pick another name", project))
		}
	}
	if err = os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(copying{dest, project})
	if err != nil {
		return err
	}
	if _, err = os.Lstat(dest); err == nil {
		return errors.New(i18n.F("%s is there already", dest))
	}
	mark := filepath.Join(s.Base, copyPrefix+project)
	if err = place(mark, 0o600, func(w io.Writer) error { _, err := w.Write(data); return err }); err != nil {
		return err
	}
	if err = os.Mkdir(dest, 0o755); err != nil {
		os.Remove(mark)
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.undoCopy(context.WithoutCancel(ctx), mark, copying{dest, project}))
			return
		}
		err = os.Remove(mark)
	}()
	for n := range m.Files {
		if err = s.putFile(id, n, filepath.Join(dest, filepath.FromSlash(n))); err != nil {
			return err
		}
	}
	if err = renameProject(dest, project); err != nil {
		return err
	}
	if err = installed(dest); err != nil {
		return err
	}
	if c, err := config.Load(dest); err != nil {
		return err
	} else if c.Project != project {
		return fmt.Errorf("the project's name could not be changed: it is %s", c.Project)
	}
	var names []string
	for _, v := range m.Volumes {
		name := project + "_" + v.Key
		if err = makeVolume(ctx, name, project, v.Key, copyLabel+"="+project); err != nil {
			return err
		}
		names = append(names, name)
	}
	if check != nil {
		if err = check(dest, names); err != nil {
			return err
		}
	}
	e := s.engine()
	total, done := 2*m.Bytes(), int64(0)
	for i, v := range m.Volumes {
		count := progress.at("unpack", names[i], total)
		count(done)
		if err = e.unpack(ctx, s.archivePath(id, v.Name), names[i], fillScript, count); err != nil {
			return fmt.Errorf("%s: %w", names[i], err)
		}
		done += v.Tree.Bytes
		reached("filled " + v.Key)
		count = progress.at("verify", names[i], total)
		count(done)
		got, err := e.tree(ctx, names[i], ".", nil, count)
		if err != nil {
			return fmt.Errorf("%s: %w", names[i], err)
		}
		if got.ID != v.Tree.ID {
			return errors.New(i18n.F("What was written to the volume %s does not read back the same", names[i]))
		}
		done += v.Tree.Bytes
	}
	return ctx.Err()
}

func (s Store) tidyCopies(ctx context.Context) {
	left, _ := filepath.Glob(filepath.Join(s.Base, copyPrefix+"*"))
	for _, mark := range left {
		var c copying
		if data, err := os.ReadFile(mark); err == nil && json.Unmarshal(data, &c) == nil && filepath.IsAbs(c.Dest) && c.Project != "" {
			_ = s.engine().clear(ctx)
			_ = s.undoCopy(ctx, mark, c)
		}
	}
}

// undoCopy removes an unfinished workspace: its folder, and the volumes made for it.
func (s Store) undoCopy(ctx context.Context, mark string, c copying) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	names, err := query(ctx, "volume", "ls", "-q", "--filter", "label="+copyLabel+"="+c.Project)
	if err == nil && names != "" {
		_, err = query(ctx, append([]string{"volume", "rm"}, strings.Fields(names)...)...)
	}
	if err = errors.Join(err, os.RemoveAll(c.Dest)); err != nil {
		return err // the mark stays: tried again next time
	}
	return os.Remove(mark)
}

// renameProject changes the project's name in the workspace's file, and nothing else in it.
func renameProject(dir, project string) error {
	file := config.FileIn(dir)
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err = yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("%s has no settings", file)
	}
	root := doc.Content[0]
	// The copy holds the project's files itself: it is not linked to the original's folder.
	config.Unlink(root)
	i := 0
	for i < len(root.Content) && root.Content[i].Value != "project" {
		i += 2
	}
	if i < len(root.Content) {
		root.Content[i+1].SetString(project)
	} else {
		root.Content = append([]*yaml.Node{{Kind: yaml.ScalarNode, Value: "project"}, {Kind: yaml.ScalarNode, Value: project}}, root.Content...)
	}
	if data, err = yaml.Marshal(&doc); err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o644)
}

// StopProject stops the running containers of a project, and gives the services they are of. told is
// given each container's id first.
func StopProject(ctx context.Context, project string, told func(id string)) ([]string, error) {
	ctx = run.PinDocker(ctx)
	var services []string
	// Again: Rıhtım's own switch container may have started one meanwhile.
	for range 4 {
		out, err := query(ctx, "ps", "--no-trunc", "--filter", "label="+projectLabel+"="+project, "--format", `{{.ID}} {{.Label "com.docker.compose.service"}}`)
		if err != nil {
			return services, err
		}
		if out == "" {
			slices.Sort(services)
			return slices.Compact(services), nil
		}
		ids := []string{"stop"}
		for line := range strings.Lines(out) {
			id, service, _ := strings.Cut(strings.TrimSpace(line), " ")
			if told != nil {
				told(id)
			}
			ids, services = append(ids, id), append(services, service)
		}
		if _, err = query(ctx, ids...); err != nil {
			return services, err
		}
	}
	return services, errors.New(i18n.T("The workspace's containers keep starting again"))
}
