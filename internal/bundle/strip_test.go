package bundle

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
)

const madeUpKey = "-----BEGIN PRIVATE KEY-----\nTUFERVVQS0VZ\n-----END PRIVATE KEY-----\n"

// A workspace with made-up secrets wherever they are found in real ones.
var secretWorkspace = map[string]string{
	"rihtim.yaml": "project: shop\ncompose: {files: [docker-compose.yml]}\nservices:\n  api: {port: 3000, host_env: {DB_PASSWORD: Mavi-Deniz-7}}\n",
	"docker-compose.yml": `services:
  db: # the database
    image: postgres:16
    environment:
      POSTGRES_USER: postgres
      POSTGRES_PASSWORD: Mavi-Deniz-7
      POSTGRES_INITDB_ARGS_FILE: /run/secrets/db_password
    volumes: ["./initdb:/docker-entrypoint-initdb.d:ro"]
    secrets: [db_password]
  api:
    image: node:22
    env_file: [api.env, envs/db.env]
    environment:
      DATABASE_URL: postgres://postgres:Mavi-Deniz-7@db:5432/shop
      SIFRE: ${SIFRE}
      MAIL_PASSWORD: ${MAIL_PASSWORD:-posta-kutusu-1}
    command: ["node", "--password", "Kirmizi9"]
secrets:
  db_password: {file: ./secrets/db_password.txt}
`,
	".env":                    "PORT=8080\nSIFRE=cok-gizli-1\nGIZLI_ANAHTAR=anahtar-degeri-2\nLOG_LEVEL=debug\nREDIS_URL=redis://:kanarya42@redis:6379\n",
	".env.example":            "PORT=\nSIFRE=changeme\n",
	"api.env":                 "API_KEY=api-degeri-3\nGREETING=hello\n# TOKEN=eski-jeton-9\n",
	".env.local":              "LOCAL_TOKEN=yerel-4\n",
	"envs/db.env":             "DB_PASS=Mavi-Deniz-7\n",
	"api/.env":                "STRIPE_SECRET=odeme-5\n",
	"server.key":              madeUpKey,
	"ca.pem":                  "-----BEGIN CERTIFICATE-----\nU0VSVA==\n-----END CERTIFICATE-----\n",
	"certs/both.pem":          "-----BEGIN CERTIFICATE-----\nU0VSVA==\n-----END CERTIFICATE-----\n" + madeUpKey,
	"id_rsa":                  "anything",
	"secrets/db_password.txt": "Mavi-Deniz-7\n",
	"secrets/multi.txt":       "one-6\ntwo-6\n",
	".npmrc":                  "//npm.example.com/:_authToken=npm-degeri-7\n",
	".docker/config.json":     `{"auths": {"x": {"auth": "b3R1cnVtOmFjbWE="}}}`,
	"initdb/01.sql":           "CREATE USER app WITH PASSWORD 'uygulama-8';\nCREATE TABLE t (id int);\n",
	"config/app.json":         `{"clientSecret": "istemci-10", "title": "Shop"}`,
	"web/tr.json":             `{"password": "Şifre"}`,
	"src/login.js":            "const password = 'kodda-11'; // Mavi-Deniz-7\n",
	"dump.bin":                "\x00\x01",
	"readme.md":               "Run it.\n",
	".git/config":             "url = https://u:git-12@example.com\n",
}

var secretValues = []string{"Mavi-Deniz-7", "Kirmizi9", "posta-kutusu-1", "cok-gizli-1", "anahtar-degeri-2", "kanarya42", "api-degeri-3", "eski-jeton-9",
	"yerel-4", "odeme-5", "TUFERVVQS0VZ", "anything", "one-6", "npm-degeri-7", "b3R1cnVtOmFjbWE", "uygulama-8", "istemci-10", "git-12"}

func writeAll(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func unzip(t *testing.T, path string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string]string{}
	for _, f := range zr.File {
		in, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(in)
		in.Close()
		if _, twice := out[f.Name]; twice {
			t.Errorf("%s is in the zip twice", f.Name)
		}
		out[f.Name] = string(data)
	}
	return out
}

func needCompose(t *testing.T) {
	t.Helper()
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("no docker compose")
	}
}

func TestExportZipLeavesNoSecret(t *testing.T) {
	needCompose(t)
	root := t.TempDir()
	writeAll(t, root, secretWorkspace)
	report, err := Preview(root)
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "p.zip")
	m, written, err := ExportZip(root, zipPath, "test", ZipOptions{Seen: report.ID})
	if err != nil {
		t.Fatal(err)
	}
	files := unzip(t, zipPath)
	for rel, text := range files {
		for _, v := range secretValues {
			if strings.Contains(text, v) {
				t.Errorf("%s holds %s:\n%s", rel, v, text)
			}
		}
	}
	for _, rel := range []string{".env", "server.key", "certs/both.pem", "id_rsa", "secrets/multi.txt", ".docker/config.json"} {
		if _, ok := files[rel]; ok {
			t.Errorf("%s is in the zip", rel)
		}
	}
	for rel, want := range map[string]string{
		"api.env":                 "API_KEY=FILL_IN_API_KEY\nGREETING=hello\n# TOKEN=***\n",
		"secrets/db_password.txt": files["envs/db.env"][len("DB_PASS="):],
		"readme.md":               secretWorkspace["readme.md"],
		"ca.pem":                  secretWorkspace["ca.pem"],
		"dump.bin":                secretWorkspace["dump.bin"],
		"web/tr.json":             secretWorkspace["web/tr.json"],
		"config/app.json":         `{"clientSecret": "FILL_IN_CLIENT_SECRET", "title": "Shop"}`,
	} {
		if files[rel] != want {
			t.Errorf("%s: %q, want %q", rel, files[rel], want)
		}
	}
	for _, want := range []string{"PORT=8080\n", "SIFRE=FILL_IN_SIFRE\n", "GIZLI_ANAHTAR=FILL_IN_GIZLI_ANAHTAR\n", "LOG_LEVEL=debug\n", "redis://:FILL_IN_REDIS_URL_PASSWORD@redis:6379"} {
		if !strings.Contains(files[".env.example"], want) {
			t.Errorf(".env.example lacks %q:\n%s", want, files[".env.example"])
		}
	}
	if !strings.Contains(files["docker-compose.yml"], "db: # the database") || !strings.Contains(files["docker-compose.yml"], "POSTGRES_USER: postgres\n") {
		t.Errorf("the compose file lost more than its secrets:\n%s", files["docker-compose.yml"])
	}

	// The report names what the zip was made without, and shows no value.
	ask := map[string]Question{}
	for _, q := range written.Questions {
		ask[q.ID] = q
	}
	if q := ask["file:ca.pem"]; q.Why != whyCertificate || q.Out {
		t.Errorf("ca.pem: %+v", q)
	}
	if q := ask["file:dump.bin"]; q.Why != whyOpaque || q.Out {
		t.Errorf("dump.bin: %+v", q)
	}
	if q := ask["name:config/app.json"]; !q.Out || len(q.Names) != 1 || q.Names[0] != "clientSecret" {
		t.Errorf("config/app.json: %+v", q)
	}
	if q := ask["code:src/login.js"]; q.Out || !strings.Contains(files["src/login.js"], "kodda-11") {
		t.Errorf("src/login.js: %+v\n%s", q, files["src/login.js"])
	}
	if len(m.Needs) == 0 || len(m.Missing) != 5 {
		t.Errorf("needs %+v, missing %v", m.Needs, m.Missing)
	}

	// What the person says goes.
	if _, _, err = ExportZip(root, zipPath, "test", ZipOptions{Choices: map[string]bool{"code:src/login.js": true, "file:dump.bin": true, "name:config/app.json": false}}); err != nil {
		t.Fatal(err)
	}
	files = unzip(t, zipPath)
	if _, there := files["dump.bin"]; there || strings.Contains(files["src/login.js"], "kodda-11") || !strings.Contains(files["config/app.json"], "istemci-10") {
		t.Errorf("the choices were not followed: %v %q %q", there, files["src/login.js"], files["config/app.json"])
	}

	// With everything, as it is.
	if _, _, err = ExportZip(root, zipPath, "test", ZipOptions{WithEnv: true}); err != nil {
		t.Fatal(err)
	}
	files = unzip(t, zipPath)
	for rel, text := range secretWorkspace {
		if rel != ".git/config" && rel != "rihtim.yaml" && files[rel] != text {
			t.Errorf("--with-env changed %s", rel)
		}
	}

	// A file that came after the list was shown is not written unseen.
	writeAll(t, root, map[string]string{"new.env": "NEW_PASSWORD=yeni-13\n"})
	other := filepath.Join(t.TempDir(), "q.zip")
	if _, _, err := ExportZip(root, other, "test", ZipOptions{Seen: report.ID}); !errors.Is(err, ErrChanged) {
		t.Errorf("written without being shown again: %v", err)
	}
	if _, err := os.Stat(other); err == nil {
		t.Error("a zip was written")
	}
}

// The bundle opens as a workspace, filled in or not; what is typed reaches docker compose as it is.
func TestImportFillsIn(t *testing.T) {
	needCompose(t)
	root := t.TempDir()
	writeAll(t, root, secretWorkspace)
	zipPath := filepath.Join(t.TempDir(), "p.zip")
	if _, _, err := ExportZip(root, zipPath, "test", ZipOptions{}); err != nil {
		t.Fatal(err)
	}
	seen, err := ReadManifest(zipPath)
	if err != nil || len(seen.Needs) == 0 {
		t.Fatalf("%+v %v", seen, err)
	}
	word := map[string]string{}
	for _, n := range seen.Needs {
		word[n.Name] = n.Name
	}

	open := func(values map[string]string) (string, *config.Config) {
		t.Helper()
		target := filepath.Join(t.TempDir(), "w")
		m, err := Extract(zipPath, target, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := Fill(target, m, values); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(target, ".env")); err != nil {
			data, _ := os.ReadFile(filepath.Join(target, ".env.example"))
			os.WriteFile(filepath.Join(target, ".env"), data, 0o600) // as stack.Open does
		}
		if _, err := os.Stat(filepath.Join(target, "rihtim.yaml")); err == nil {
			t.Error("rihtim.yaml is in the bundle")
		}
		writeAll(t, target, map[string]string{"rihtim.yaml": secretWorkspace["rihtim.yaml"]}) // as the importer does
		c, err := config.Load(target)
		if err != nil {
			t.Fatal(err)
		}
		return target, c
	}
	env := func(c *config.Config, service, key string) string {
		v, _ := c.Service(service).Env.Get(key)
		return strings.ReplaceAll(v, "$$", "$") // docker compose config writes a $ as $$
	}

	target, c := open(nil)
	pass := env(c, "db", "POSTGRES_PASSWORD")
	if word[pass] == "" || env(c, "api", "DB_PASS") != pass || env(c, "api", "DATABASE_URL") != "postgres://postgres:"+pass+"@db:5432/shop" {
		t.Errorf("the database and its client no longer agree: %q %q %q", pass, env(c, "api", "DB_PASS"), env(c, "api", "DATABASE_URL"))
	}
	if left := Unfilled(target); len(left) != len(seen.Needs) {
		t.Errorf("%d of %d are to be filled in", len(left), len(seen.Needs))
	}

	const typed = `a'b"c$d\e f#1:2@/ş%`
	values := map[string]string{}
	for w := range word {
		values[w] = typed
	}
	target, c = open(values)
	if left := Unfilled(target); len(left) != 0 {
		t.Errorf("still to be filled in: %+v", left)
	}
	for _, k := range [][2]string{{"db", "POSTGRES_PASSWORD"}, {"api", "DB_PASS"}, {"api", "API_KEY"}, {"api", "SIFRE"}} {
		if got := env(c, k[0], k[1]); got != typed {
			t.Errorf("%s: %q, want %q", k[1], got, typed)
		}
	}
	if got := env(c, "api", "DATABASE_URL"); got != "postgres://postgres:a%27b%22c%24d%5Ce%20f%231%3A2%40%2F%C5%9F%25@db:5432/shop" {
		t.Errorf("DATABASE_URL: %q", got)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "secrets", "db_password.txt")); string(data) != typed+"\n" {
		t.Errorf("db_password.txt: %q", data)
	}
	if out, err := exec.Command("docker", "compose", "--project-directory", target, "-f", filepath.Join(target, "docker-compose.yml"), "config", "-q").CombinedOutput(); err != nil {
		t.Errorf("docker compose does not read it: %s", out)
	}

	// A workspace not filled in, sent on: the same words stay, and are still asked for.
	again, _ := open(nil)
	zip2 := filepath.Join(t.TempDir(), "2.zip")
	m, _, err := ExportZip(again, zip2, "test", ZipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range m.Needs {
		if word[n.Name] == "" {
			t.Errorf("a new word for an old one: %s", n.Name)
		}
	}
	if len(m.Needs) != len(seen.Needs) {
		t.Errorf("%d needs, then %d", len(seen.Needs), len(m.Needs))
	}
	unzip(t, zip2)
}

// A manifest is somebody else's text: no file outside the workspace is written for it.
func TestFillStaysInside(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "w")
	writeAll(t, dir, map[string]string{"outside.env": "A=FILL_IN_A\n", "w/a.env": "A=FILL_IN_A\n"})
	m := parseManifest([]byte(`{"needs": [{"name": "FILL_IN_A", "places": [{"file": "../outside.env", "kind": "env"}, {"file": "a.env", "kind": "env"}]}, {"name": "A", "places": [{"file": "a.env"}]}]}`))
	if len(m.Needs) != 1 {
		t.Errorf("%+v", m.Needs)
	}
	if err := Fill(root, m, map[string]string{"FILL_IN_A": "x", "A": "y"}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "outside.env")); string(data) != "A=FILL_IN_A\n" {
		t.Errorf("a file outside was written: %s", data)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "a.env")); string(data) != "A=x\n" {
		t.Errorf("a.env: %s", data)
	}
}

func TestFillText(t *testing.T) {
	cases := []struct{ kind, in, value, out string }{
		{kindEnv, "A=FILL_IN_A # c", "x y", "A='x y' # c"},
		{kindEnv, `A="FILL_IN_A"`, "x$y", "A='x$y'"},
		{kindEnv, "A=FILL_IN_A", "l1\nl2", `A="l1\nl2"`},
		{kindCompose, "a: FILL_IN_A", "x$y: #", `a: "x$$y: #"`},
		{kindCompose, "a: run --p FILL_IN_A", "x", "a: run --p x"},
		{kindCompose, `a: "u:FILL_IN_A"`, `x"y`, `a: "u:x\"y"`},
		{kindYAML, "a: 'FILL_IN_A'", "it's", `a: "it's"`},
		{kindYAML, "a: |\n  FILL_IN_A\nb: 1", "l1\nl2\n", "a: |\n  l1\n  l2\nb: 1"},
		{kindYAML, "a: [x, FILL_IN_A]", "1", `a: [x, "1"]`},
		{kindJSON, `{"a": "FILL_IN_A"}`, `x"y<`, `{"a": "x\"y<"}`},
		{kindSQL, "PASSWORD 'FILL_IN_A'", "it's", "PASSWORD 'it''s'"},
		{kindXML, "<p>FILL_IN_A</p>", "a&b", "<p>a&amp;b</p>"},
	}
	for _, c := range cases {
		if got := fillText(c.kind, "f", c.in, "FILL_IN_A", c.value); got != c.out {
			t.Errorf("%s %q: %q, want %q", c.kind, c.in, got, c.out)
		}
	}
}

// How long a large project takes to look through: 5,000 source files, 60 MB.
func BenchmarkExportZip(b *testing.B) {
	root := b.TempDir()
	line := "const url = 'https://example.com/a'; // a line of code like any other, password = getPassword()\n"
	text := []byte(strings.Repeat(line, 12<<10/len(line)))
	for i := 0; i < 5000; i++ {
		dir := filepath.Join(root, "src", strconv.Itoa(i%50))
		_ = os.MkdirAll(dir, 0o755)
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)+".js"), text, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	yaml := "project: big\nservices:\n  api:\n    image: alpine\n    env: {DB_PASSWORD: Mavi-Deniz-7, API_KEY: api-degeri-3}\n"
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(yaml), 0o644); err != nil {
		b.Fatal(err)
	}
	for name, opts := range map[string]ZipOptions{"stripped": {}, "as it is": {WithEnv: true}} {
		b.Run(name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, _, err := ExportZip(root, filepath.Join(b.TempDir(), "p.zip"), "test", opts); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("preview", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := Preview(root); err != nil {
				b.Fatal(err)
			}
		}
	})
}
