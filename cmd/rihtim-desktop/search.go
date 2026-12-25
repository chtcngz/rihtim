package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/stack"
)

// The editor's IntelliJ-like keys over the workspace's files: Ctrl+N (a file by its name), Ctrl+E
// (the files worked on last: the window keeps them), Ctrl+Shift+F (find in files), Ctrl+Shift+R
// (replace in files).

// The most matches one search lists.
const maxFound = 2000

// The list of the workspace's files is read again after this long: a search as it is typed (a read
// a keystroke) takes the same list.
const indexFresh = 3 * time.Second

type searchState struct {
	mu     sync.Mutex
	root   string
	files  []stack.WorkspaceFile
	at     time.Time
	cancel context.CancelFunc
}

// WorkspaceFiles are the files the app opens: rihtim.yaml, .env, and every file of a service.
func (a *App) WorkspaceFiles() ([]stack.WorkspaceFile, error) {
	_, files, err := a.workspaceFiles(true)
	return files, err
}

// workspaceFiles: fresh, the list read now (it is kept for the searches that follow).
func (a *App) workspaceFiles(fresh bool) (*stack.Stack, []stack.WorkspaceFile, error) {
	s, err := a.current()
	if err != nil {
		return nil, nil, err
	}
	st := &a.search
	st.mu.Lock()
	if !fresh && st.root == s.Root && time.Since(st.at) < indexFresh {
		files := st.files
		st.mu.Unlock()
		return s, files, nil
	}
	st.mu.Unlock()
	files, err := s.WorkspaceFiles()
	if err != nil {
		return nil, nil, err
	}
	st.mu.Lock()
	st.root, st.files, st.at = s.Root, files, time.Now()
	st.mu.Unlock()
	return s, files, nil
}

// FindInFiles finds a text in every text file of the workspace (Ctrl+Shift+F). A newer search stops
// the one still running: it ends with an error the window ignores.
func (a *App) FindInFiles(q stack.FindQuery) (stack.FindResult, error) {
	_, files, err := a.workspaceFiles(false)
	if err != nil {
		return stack.FindResult{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	st := &a.search
	st.mu.Lock()
	if st.cancel != nil {
		st.cancel()
	}
	st.cancel = cancel
	st.mu.Unlock()
	return stack.FindInFiles(ctx, files, q, maxFound)
}

// SearchPreview is a file of the workspace's text, for the search's preview of a match.
func (a *App) SearchPreview(path string) (string, error) {
	_, files, err := a.workspaceFiles(false)
	if err != nil {
		return "", err
	}
	if _, ok := fileIn(files, path); !ok {
		return "", fmt.Errorf("%s is not a file of the workspace", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > stack.MaxTextSize {
		return "", errors.New("over 1 MB")
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

type ReplaceResult struct {
	// Files changed, matches replaced.
	Files    int `json:"files"`
	Replaced int `json:"replaced"`
	// Files left as they were: read-only, or the new text does not read as the file's kind.
	Errors []string `json:"errors"`
}

// ReplaceTarget: a file, and the matches in it to replace (those the search listed and the developer
// kept); none listed: every match.
type ReplaceTarget struct {
	Path string          `json:"path"`
	At   []stack.MatchAt `json:"at"`
}

// ReplaceInFiles replaces q's matches in the files given (Ctrl+Shift+R): each is saved as its editor
// saves it, once its new text reads as its kind (YAML, JSON, env); one that does not is left as it
// was and named in Errors. rihtim.yaml and .env are saved together, once valid together.
func (a *App) ReplaceInFiles(q stack.FindQuery, with string, targets []ReplaceTarget, root string) (ReplaceResult, error) {
	s, err := a.forSave(root)
	if err != nil {
		return ReplaceResult{}, err
	}
	_, files, err := a.workspaceFiles(true)
	if err != nil {
		return ReplaceResult{}, err
	}
	out := ReplaceResult{Errors: []string{}}
	conf := map[string]string{}
	confN := 0
	for _, t := range targets {
		p := t.Path
		f, ok := fileIn(files, p)
		if !ok {
			out.Errors = append(out.Errors, i18n.F("%s: not a file of the workspace", p))
			continue
		}
		if f.ReadOnly {
			out.Errors = append(out.Errors, i18n.F("%s: read-only (generated, or out of the workspace)", f.Rel))
			continue
		}
		data, err := os.ReadFile(f.Path)
		if err != nil {
			out.Errors = append(out.Errors, f.Rel+": "+i18n.Error(err.Error()))
			continue
		}
		text, n, err := stack.ReplaceAt(string(data), q, with, t.At)
		if err != nil {
			return out, err
		}
		if n == 0 {
			continue
		}
		if f.Config != "" {
			conf[f.Config] = text
			confN += n
			continue
		}
		if err := s.WriteFile(f.Path, text); err != nil {
			out.Errors = append(out.Errors, f.Rel+": "+i18n.Error(err.Error()))
			continue
		}
		out.Files++
		out.Replaced += n
	}
	if len(conf) > 0 {
		read := func(id, path string) string {
			if t, ok := conf[id]; ok {
				return t
			}
			data, _ := os.ReadFile(path)
			return string(data)
		}
		rihtim, env := read("rihtim", config.FileIn(s.Root)), read("env", filepath.Join(config.ProjectDir(s.Root), config.EnvFile))
		if err := a.SaveConfig(rihtim, env, root); err != nil {
			out.Errors = append(out.Errors, "rihtim.yaml / .env: "+i18n.Error(err.Error()))
		} else {
			out.Files += len(conf)
			out.Replaced += confN
		}
	}
	if out.Files > 0 {
		a.watcher.poke()
	}
	return out, nil
}

func fileIn(files []stack.WorkspaceFile, path string) (stack.WorkspaceFile, bool) {
	path = filepath.Clean(path)
	for _, f := range files {
		if f.Path == path || (runtime.GOOS == "windows" && strings.EqualFold(f.Path, path)) {
			return f, true
		}
	}
	return stack.WorkspaceFile{}, false
}
