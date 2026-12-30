package importer

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/bundle"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/snapshot"
	"github.com/chtcngz/rihtim/internal/stack"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// tree is every file and folder under root, with what is in it and when it was written.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		out[rel] = "folder"
		if !d.IsDir() {
			data, _ := os.ReadFile(path)
			info, _ := d.Info()
			out[rel] = info.ModTime().String() + "\n" + string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func changed(before, after map[string]string) (names []string) {
	for n, v := range after {
		if before[n] != v && v != "folder" || before[n] == "" {
			names = append(names, filepath.ToSlash(n))
		}
	}
	for n := range before {
		if after[n] == "" {
			names = append(names, "-"+filepath.ToSlash(n))
		}
	}
	slices.Sort(names)
	return names
}

var linkProject = map[string]string{
	"docker-compose.yml": `services:
  web:
    image: nginx:alpine
    env_file: [web.env]
    environment: {GREETING: "${GREETING}"}
    volumes: ["./html:/usr/share/nginx/html"]
  extra:
    image: busybox
    profiles: [tools]
`,
	"docker-compose.override.yml": "services:\n  web:\n    labels: {from: override}\n",
	".env":                        "GREETING=hello\nCOMPOSE_PROFILES=tools\n",
	".env.example":                "GREETING=\n",
	"web.env":                     "A=1\n",
	"html/index.html":             "hi\n",
}

// linkedWorkspace opens linkProject where it is.
func linkedWorkspace(t *testing.T) (project string, s *stack.Stack) {
	t.Helper()
	needCompose(t)
	project = filepath.Join(t.TempDir(), "My Shop")
	writeFiles(t, project, linkProject)
	p, err := Make(Options{Source: project, Link: true, Target: filepath.Join(t.TempDir(), "myshop")})
	if err != nil {
		t.Fatal(err)
	}
	root, err := Apply(p)
	if err != nil {
		t.Fatal(err)
	}
	if s, err = stack.Open(root); err != nil {
		t.Fatal(err)
	}
	return project, s
}

// Opened where it is, the project is what docker compose up runs in the folder, and the folder stays
// exactly as it was: nothing added, nothing written, also once Rıhtım wrote what it runs.
func TestLinkLeavesTheProjectAlone(t *testing.T) {
	needCompose(t)
	home := t.TempDir()
	t.Setenv("RIHTIM_WORKSPACES", home)
	project := filepath.Join(t.TempDir(), "My Shop")
	files := maps.Clone(linkProject)
	delete(files, ".env") // Open makes one of .env.example in a workspace of its own files
	files["docker-compose.yml"] = strings.Replace(files["docker-compose.yml"], "${GREETING}", "x", 1)
	writeFiles(t, project, files)
	before := tree(t, project)

	p, err := Make(Options{Source: project, Link: true})
	if err != nil {
		t.Fatal(err)
	}
	// docker compose's name of the folder, not Rıhtım's my-shop: else its containers are not found.
	if p.Name != "myshop" || !p.Link || p.InPlace || p.Fresh || len(p.Copies) != 0 {
		t.Errorf("plan %+v", p)
	}
	if want := []string{"docker-compose.yml", "docker-compose.override.yml"}; !slices.Equal(p.Files, want) {
		t.Errorf("files %v, want %v", p.Files, want)
	}
	root, err := Apply(p)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(root) != home {
		t.Errorf("Rıhtım's files are in %s", root)
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	c, st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Root != project || c.HomeDir() != root || c.FileDir() != root || st.Fresh {
		t.Errorf("root %s, home %s, fresh %v", c.Root, c.HomeDir(), st.Fresh)
	}
	if _, err := generate.Write(c, st); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(generate.FilesOf(root).Override); err != nil {
		t.Error("the override is not in Rıhtım's folder", err)
	}
	if got := changed(before, tree(t, project)); len(got) != 0 {
		t.Errorf("changed in the project: %v", got)
	}
	var own []string
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		own = append(own, e.Name())
	}
	if !slices.Equal(own, []string{".rihtim", "rihtim.yaml"}) {
		t.Errorf("Rıhtım's folder has %v", own)
	}
}

func TestLinkTakesTheProfilesOfTheProject(t *testing.T) {
	_, s := linkedWorkspace(t)
	c, st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !generate.Enabled(c.Service("extra"), st) {
		t.Error("COMPOSE_PROFILES of .env turns extra on")
	}
	if v, _ := c.Service("web").Env.Get("GREETING"); v != "hello" {
		t.Errorf(".env of the project's folder is not read: %q", v)
	}
}

// Every way the app edits a file of the project changes the one in the project's folder; Rıhtım's
// own settings go to its own.
func TestLinkEditsTheProjectsFiles(t *testing.T) {
	project, s := linkedWorkspace(t)
	step := func(name string, want []string, do func() error) {
		t.Helper()
		before, own := tree(t, project), tree(t, s.Root)
		if err := do(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := changed(before, tree(t, project)); !slices.Equal(got, want) {
			t.Errorf("%s changed %v in the project, want %v", name, got, want)
		}
		got := changed(own, tree(t, s.Root))
		if touched := slices.Contains(got, "rihtim.yaml"); touched != (name == "rihtim.yaml's entry") {
			t.Errorf("%s: rihtim.yaml changed: %v", name, touched)
		}
	}
	compose := filepath.Join(project, "docker-compose.yml")
	step("the compose file", []string{"docker-compose.yml"}, func() error {
		return s.WriteFile(compose, strings.Replace(linkProject["docker-compose.yml"], "nginx:alpine", "nginx:1.29", 1))
	})
	step("a mounted file", []string{"html/index.html"}, func() error { return s.WriteFile(filepath.Join(project, "html", "index.html"), "bye\n") })
	step("an env file", []string{"web.env"}, func() error { return s.WriteFile(filepath.Join(project, "web.env"), "A=2\n") })
	step("the YAML tab", []string{"docker-compose.yml"}, func() error {
		return s.SaveYAML("web", "compose", "web:\n  image: nginx:1.28\n  env_file: [web.env]\n  volumes: [\"./html:/usr/share/nginx/html\"]\n", false)
	})
	before := tree(t, project)
	if _, err := s.CreateFile("web", stack.NewFile{Kind: "mount", Path: "conf/a.conf", Target: "/etc/a.conf"}); err != nil {
		t.Fatal(err)
	}
	if got := changed(before, tree(t, project)); !slices.Equal(got, []string{"conf", "conf/a.conf", "docker-compose.yml"}) {
		t.Errorf("a new file changed %v", got)
	}
	step("the Switch tab", nil, func() error {
		return s.SaveLocalRun("web", stack.LocalRunInput{Switch: true, LocalPort: 18080})
	})
	step("rihtim.yaml's entry", nil, func() error {
		return s.SaveYAML("web", "rihtim", "web:\n  group: front\n", false)
	})
	// A compose file docker compose cannot read is not kept.
	was, _ := os.ReadFile(compose)
	if err := s.WriteFile(compose, "services:\n  web:\n    imagine: x\n"); err == nil {
		t.Error("a broken compose file is saved")
	}
	if now, _ := os.ReadFile(compose); !bytes.Equal(was, now) {
		t.Error("the compose file is not put back")
	}
	files, err := s.WorkspaceFiles()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range files {
		if f.Config != "" {
			seen[f.Path] = !f.ReadOnly
		}
	}
	if !seen[filepath.Join(s.Root, "rihtim.yaml")] || !seen[filepath.Join(project, ".env")] {
		t.Errorf("the search has not both settings files, to be edited: %v", seen)
	}
}

func TestLinkedVariantAndBundle(t *testing.T) {
	project, s := linkedWorkspace(t)
	variant := filepath.Join(t.TempDir(), "v")
	writeFiles(t, variant, map[string]string{"rihtim.yaml": "base: " + filepath.ToSlash(s.Root) + "\nproject: other\n"})
	v, err := config.Load(variant)
	if err != nil {
		t.Fatal(err)
	}
	if v.Base != s.Root || v.Root != project || v.HomeDir() != variant {
		t.Errorf("variant of %s, project %s, home %s", v.Base, v.Root, v.HomeDir())
	}

	zip := filepath.Join(t.TempDir(), "b.zip")
	if _, _, err := bundle.ExportZip(s.Root, zip, "test", bundle.ZipOptions{WithEnv: true}); err != nil {
		t.Fatal(err)
	}
	into := filepath.Join(t.TempDir(), "there")
	if _, err := bundle.Extract(zip, into, false); err != nil {
		t.Fatal(err)
	}
	onlyTheProject := func(dir string) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(dir, "docker-compose.yml")); err != nil {
			t.Error(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "rihtim.yaml")); err == nil {
			t.Errorf("rihtim.yaml is in %s", dir)
		}
		if out, err := exec.Command("docker", "compose", "--project-directory", dir, "config", "-q").CombinedOutput(); err != nil {
			t.Errorf("docker compose does not read it: %s", out)
		}
	}
	onlyTheProject(into)
	// A variant's is the project it was made from.
	if _, _, err := bundle.ExportZip(variant, zip, "test", bundle.ZipOptions{WithEnv: true}); err != nil {
		t.Fatal(err)
	}
	into = filepath.Join(t.TempDir(), "variant")
	if _, err := bundle.Extract(zip, into, false); err != nil {
		t.Fatal(err)
	}
	onlyTheProject(into)

	c, st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(t.TempDir(), "plain")
	if _, err := bundle.ExportCompose(c, st, plain); err != nil {
		t.Fatal(err)
	}
	onlyTheProject(plain)
}

func TestLinkedSnapshot(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("APPDATA", cfg)
	project, s := linkedWorkspace(t)
	store, err := snapshot.For(s.Root)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	m, err := store.Take(t.Context(), c, snapshot.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"rihtim.yaml", ".env", "web.env", "docker-compose.yml", "docker-compose.override.yml", ".rihtim/state.json"} {
		if m.Files[n] == "" {
			t.Errorf("%s is not in the snapshot: %v", n, m.Files)
		}
	}
	yaml, _ := os.ReadFile(filepath.Join(s.Root, "rihtim.yaml"))
	writeFiles(t, project, map[string]string{"web.env": "A=9\n"})
	writeFiles(t, s.Root, map[string]string{"rihtim.yaml": string(yaml) + "gateway:\n  port: 8099\n"})
	config.ForgetModel()
	if c, _, err = s.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Restore(t.Context(), c, m.ID, snapshot.RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(project, "web.env")); string(got) != "A=1\n" {
		t.Errorf("web.env: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(s.Root, "rihtim.yaml")); !bytes.Equal(got, yaml) {
		t.Errorf("rihtim.yaml: %s", got)
	}
	for _, n := range []string{"rihtim.yaml", ".rihtim"} {
		if _, err := os.Stat(filepath.Join(project, n)); err == nil {
			t.Errorf("%s was put into the project", n)
		}
	}
	// A new workspace of the snapshot has its own files.
	dest := filepath.Join(t.TempDir(), "copy")
	if err := store.CopyTo(t.Context(), m.ID, dest, "copy", nil, nil); err != nil {
		t.Fatal(err)
	}
	if c, err := config.Load(dest); err != nil || c.Root != dest {
		t.Errorf("the copy reads %v, %v", c, err)
	}
}

func TestLinkRefusesTheProjectsFolder(t *testing.T) {
	needCompose(t)
	project := t.TempDir()
	writeFiles(t, project, linkProject)
	for _, target := range []string{project, filepath.Join(project, "rihtim")} {
		if _, err := Make(Options{Source: project, Link: true, Target: target}); err == nil {
			t.Errorf("Rıhtım's files would go to %s", target)
		}
	}
}

func TestUpOf(t *testing.T) {
	for _, n := range []string{"COMPOSE_FILE", "COMPOSE_PROJECT_NAME", "COMPOSE_PROFILES", "COMPOSE_PATH_SEPARATOR"} {
		if v, ok := os.LookupEnv(n); ok {
			os.Unsetenv(n)
			t.Cleanup(func() { os.Setenv(n, v) })
		}
	}
	const one = "services:\n  a:\n    image: x\n"
	cases := []struct {
		name, folder string
		files        map[string]string
		want         string
		read         []string
		profiles     []string
	}{
		{"the folder's name, as compose makes it", "My App_1.x", map[string]string{"compose.yaml": one}, "myapp_1x", []string{"compose.yaml"}, nil},
		{"name: in the file", "a", map[string]string{"compose.yaml": "name: shop\n" + one}, "shop", []string{"compose.yaml"}, nil},
		{"name: of a variable", "a", map[string]string{"compose.yaml": "name: ${N:-x}-dev\n" + one, ".env": "N=shop\n"}, "shop-dev", []string{"compose.yaml"}, nil},
		{"the override's name wins", "a", map[string]string{"compose.yaml": "name: shop\n" + one, "compose.override.yaml": "name: mine\n" + one}, "mine", []string{"compose.yaml", "compose.override.yaml"}, nil},
		{".env", "a", map[string]string{"docker-compose.yml": "name: shop\n" + one, "dev.yml": one, ".env": "COMPOSE_PROJECT_NAME=envname\nCOMPOSE_PATH_SEPARATOR=,\nCOMPOSE_FILE=docker-compose.yml,dev.yml\nCOMPOSE_PROFILES=x, y\n"}, "envname", []string{"docker-compose.yml", "dev.yml"}, []string{"x", "y"}},
		{"a file of another name", "a", map[string]string{"stack.yml": one, "docker-compose.override.yml": "volumes: {}\n"}, "a", []string{"stack.yml"}, nil},
	}
	for _, c := range cases {
		dir := filepath.Join(t.TempDir(), c.folder)
		writeFiles(t, dir, c.files)
		d, err := Detect(dir)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		u := UpOf(d)
		if u.Name != c.want || !slices.Equal(u.Files, c.read) || !slices.Equal(u.Profiles, c.profiles) {
			t.Errorf("%s: %+v, want %s %v %v", c.name, u, c.want, c.read, c.profiles)
		}
	}
}

func TestRunningIn(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"docker-compose.yml": "", "dev.yml": ""})
	ct := func(project, service, state, from string, files ...string) docker.Container {
		return docker.Container{Project: project, Service: service, State: state, Labels: map[string]string{
			"com.docker.compose.project.working_dir": from, "com.docker.compose.project.config_files": strings.Join(files, ",")}}
	}
	main, dev := filepath.Join(dir, "docker-compose.yml"), filepath.Join(dir, "dev.yml")
	list := []docker.Container{
		ct("elsewhere", "db", "running", t.TempDir(), main),
		ct("once", "web", "running", dir, main),
		ct("shop", "web", "running", dir, main, dev, filepath.Join(dir, "gone.yml")),
		ct("shop", "db", "running", dir, main, dev),
		ct("shop", "db", "running", dir, main, dev), // a second one of the service
		ct("shop", "job", "exited", dir, main, dev),
	}
	r := runningIn(list, dir)
	if r == nil || r.Project != "shop" || !slices.Equal(r.Services, []string{"db", "web"}) || !slices.Equal(r.Files, []string{"docker-compose.yml", "dev.yml"}) {
		t.Errorf("running %+v", r)
	}
	if r := runningIn(list[5:], dir); r != nil {
		t.Errorf("nothing runs: %+v", r)
	}
}

// Started from the same folder by another path to it: its compose file is the project's own, not a
// second one next to it.
func TestRunningInThroughALink(t *testing.T) {
	dir, link := t.TempDir(), filepath.Join(t.TempDir(), "link")
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("no links here: ", err)
	}
	for _, c := range [][2]string{{link, dir}, {dir, link}} {
		r := runningIn([]docker.Container{{Project: "shop", Service: "web", State: "running", Labels: map[string]string{
			"com.docker.compose.project.working_dir": c[0], "com.docker.compose.project.config_files": filepath.Join(c[0], "docker-compose.yml")}}}, c[1])
		if r == nil || !slices.Equal(r.Files, []string{"docker-compose.yml"}) {
			t.Errorf("started from %s, opened as %s: %+v", c[0], c[1], r)
		}
	}
}
