#!/usr/bin/env python3
"""Turns a COPY of the rihtim repo into the trial build that runs beside the installed Rıhtım.
usage: hazirla.py <copy of the repo> <datacc.tar saved as rihtim-deneme/datacc:latest> <datacc version>
Never run it on the repo itself: none of this belongs in a branch."""
import json, re, shutil, sys, pathlib
root, tar, version = pathlib.Path(sys.argv[1]), sys.argv[2], sys.argv[3]
assert not (root / '.git').exists(), 'a copy without .git is needed'

def edit(path, *pairs):
    p = root / path; s = p.read_text(encoding='utf8')
    for old, new in pairs:
        assert s.count(old) >= 1, (path, old)
        s = s.replace(old, new)
    p.write_text(s, encoding='utf8')

# its own settings, lists, snapshots and backups
for f in ('internal/explorer/datacc_versions.go', 'internal/snapshot/store.go', 'internal/pull/route.go', 'internal/workspaces/workspaces.go',
          'internal/audit/audit.go', 'internal/docker/context.go', 'internal/guardrails/guardrails.go', 'internal/backup/backup.go',
          'internal/plugins/plugins.go', 'cmd/rihtim-desktop/app.go'):
    edit(f, ('(dir, "rihtim", ', '(dir, "rihtim-deneme", '))
edit('internal/workspaces/workspaces.go', ('filepath.Join(documentsDir(), "Rihtim")', 'filepath.Join(homeDir(), "Rihtim-Deneme")'))
# its own images and helper containers: neither app touches the other's
edit('internal/explorer/datacc.go', ('"getccapps/datacc:latest"', '"rihtim-deneme/datacc:latest"'))
for f in ('internal/explorer/agent.go', 'tools/kafkaimage/main.go'):
    edit(f, ('rihtim.local/kafka-agent', 'rihtim-deneme.local/kafka-agent'))
edit('internal/explorer/agent.go', (r'^rihtim\.local', r'^rihtim-deneme\.local'))
edit('internal/docker/explorer.go', ('const explorerHelper = "explorer"', 'const explorerHelper = "explorer-deneme"'),
     ('{HelperLabel + "=" + explorerHelper, InternalLabel + "=true"}', '{HelperLabel + "=" + explorerHelper}'))
edit('internal/explorer/manager.go', ('"rihtim-explorer-"', '"rihtim-deneme-explorer-"'))
edit('cmd/rihtim-desktop/explorer.go', ('\tgo a.watchDatacc(ctx, m, time.Minute, time.Hour)\n', ''))
# its own window
edit('cmd/rihtim-desktop/main.go', ('rihtim-desktop-7a3d91c2', 'rihtim-desktop-deneme'), ('"Rıhtım"', '"Rıhtım (deneme)"'))
edit('cmd/rihtim-desktop/app.go', ('"Rıhtım — "+s.Root', '"Rıhtım (deneme) — "+s.Root'),
     ('dirs := []string{a.settings.Workspace, os.Getenv("RIHTIM_HOME"), exeDir(), cwd()}', 'dirs := []string{a.settings.Workspace, sampleWorkspace()}'))
edit('cmd/rihtim-desktop/winres/winres.json', ('"Rıhtım"', '"Rıhtım (deneme)"'))
# the engine is Docker Desktop's, whatever DOCKER_HOST says: an engine in WSL cannot mount C:\\ folders
edit('cmd/rihtim-desktop/main.go', ('func main() {\n', '''func main() {
	if goruntime.GOOS == "windows" {
		for _, k := range []string{"DOCKER_CONTEXT", "DOCKER_TLS", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH"} {
			os.Unsetenv(k)
		}
		os.Setenv("DOCKER_HOST", "npipe:////./pipe/docker_engine")
	}
'''), ('\t"log"\n', '\t"log"\n\t"os"\n'))
# the sample workspace is inside the exe and is written to <home>/Rihtim-Deneme on the first start
shutil.copytree(root / 'examples/data-playground', root / 'cmd/rihtim-desktop/ornek')
(root / 'cmd/rihtim-desktop/ornek.go').write_text('''package main

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/chtcngz/rihtim/internal/workspaces"
)

//go:embed ornek
var sampleFiles embed.FS

// sampleWorkspace writes the sample workspace once and gives its folder.
func sampleWorkspace() string {
	root := filepath.Join(workspaces.DefaultHome(), "data-playground")
	if _, err := os.Stat(filepath.Join(root, "rihtim.yaml")); err == nil {
		return root
	}
	from, err := fs.Sub(sampleFiles, "ornek")
	if err != nil {
		return ""
	}
	err = fs.WalkDir(from, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		to := filepath.Join(root, filepath.FromSlash(path))
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		b, err := fs.ReadFile(from, path)
		if err != nil {
			return err
		}
		return os.WriteFile(to, b, 0o755)
	})
	if err != nil {
		return ""
	}
	return root
}
''', encoding='utf8')
# the themed datacc
image = root / 'internal/explorer/dataccimage'
shutil.copy(tar, image / 'datacc.tar'); (image / 'datacc.json').write_text(json.dumps({'version': version}))
left = [str(p) for p in root.glob('**/*.go') if not p.name.endswith('_test.go') and re.search(r'\(dir, "rihtim"', p.read_text(encoding='utf8'))]
assert not left, left
