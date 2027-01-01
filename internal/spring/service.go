package spring

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
)

type containerFiles struct {
	ctx context.Context
	id  string
}

func (f containerFiles) Head(p string, max int64) ([]byte, error) {
	return docker.ReadHead(f.ctx, f.id, p, max)
}

func (f containerFiles) Names(dir string) []string {
	d, err := docker.ListDir(f.ctx, f.id, dir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(d.Entries))
	for _, e := range d.Entries {
		out = append(out, e.Name)
	}
	return out
}

// Of tells what a container's program is: by the command it was made with, else, where that is a
// script, by the processes it runs.
func (m *Manager) Of(ctx context.Context, d docker.ContainerDetails) App {
	m.mu.Lock()
	app, known := m.apps[d.ID]
	m.mu.Unlock()
	if known {
		return app
	}
	files := containerFiles{ctx, d.ID}
	app = Detect(append(slices.Clone(d.Entrypoint), d.Cmd...), d.WorkDir, files)
	if !app.Spring && d.Running {
		if ps, err := docker.Top(ctx, d.ID); err == nil && len(ps.Titles) > 0 {
			for _, row := range ps.Rows {
				if app = Detect(row[len(row)-1:], d.WorkDir, files); app.Spring {
					break
				}
			}
		}
	}
	// One that is not may only not have started its java yet.
	if app.Spring {
		m.mu.Lock()
		if m.apps == nil {
			m.apps = map[string]App{}
		}
		m.apps[d.ID] = app
		m.mu.Unlock()
	}
	return app
}

// Source tells whether a project's build file names Spring Boot.
func Source(dir string) bool { return buildNames(dir, "org.springframework.boot") }

// SourceDocs tells whether it names springdoc or springfox.
func SourceDocs(dir string) bool {
	return buildNames(dir, "springdoc-openapi") || buildNames(dir, "springfox-")
}

// SourceSettings are those of the project's own application files, for a service that runs in the IDE.
func SourceSettings(dir string, env map[string]string) map[string]string {
	return projectSettings([][]readFile{{func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, "src", "main", "resources", name))
		if err != nil || len(data) > appFileMax {
			return nil
		}
		return data
	}}}, nil, env)
}

func buildNames(dir, what string) bool {
	for _, name := range []string{"pom.xml", "build.gradle", "build.gradle.kts"} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(f, 1<<20))
		f.Close()
		if strings.Contains(string(data), what) {
			return true
		}
	}
	return false
}
