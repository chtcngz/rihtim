package enginecopy

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// From this computer's engine to a second one and back, with each of the two kinds of image store on
// the other side: a database that runs, and files of every sort.
func TestE2ECopy(t *testing.T) {
	if docker.DefaultManager().ActiveClient() == nil || exec.Command("docker", "info").Run() != nil {
		t.Skip("no Docker engine")
	}
	const dind, pg, tool = "docker:29.1.4-dind", "postgres:16-alpine", "alpine:3.22"
	for _, i := range []string{dind, pg, tool} {
		if exec.Command("docker", "image", "inspect", i).Run() != nil && exec.Command("docker", "pull", "-q", i).Run() != nil {
			t.Skip("missing image: " + i)
		}
	}
	// Rıhtım copies one at a time: a copy begins and ends by removing every helper on both engines, and
	// this computer's is the same one for both kinds.
	var one sync.Mutex
	for _, store := range []string{"true", "false"} {
		t.Run("containerd store "+store, func(t *testing.T) {
			t.Parallel()
			id := fmt.Sprintf("rihtim-copy-%s-%d", store, time.Now().UnixNano())
			cli := func(args ...string) string {
				t.Helper()
				out, err := exec.Command("docker", args...).CombinedOutput()
				if err != nil {
					t.Fatalf("docker %v: %v: %s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			until := func(what string, ok func() bool) {
				t.Helper()
				for end := time.Now().Add(time.Minute); !ok(); time.Sleep(300 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("waited for " + what)
					}
				}
			}
			db, files, image, second := id+"-db", id+"-files", "rihtim.local/"+id+":1", id+"-engine"
			t.Cleanup(func() {
				exec.Command("docker", "rm", "-f", "-v", second, db).Run()
				exec.Command("docker", "volume", "rm", db, files).Run()
				exec.Command("docker", "rmi", image).Run()
			})
			cli("run", "-d", "--privileged", "--name", second, "-e", "DOCKER_TLS_CERTDIR=", "-p", "127.0.0.1::2375", dind, "--feature", "containerd-snapshotter="+store)
			cli("run", "-d", "--name", db, "-e", "POSTGRES_HOST_AUTH_METHOD=trust", "-v", db+":/var/lib/postgresql/data", pg)
			sql := func(q string) string {
				out, _ := exec.Command("docker", "exec", db, "psql", "-h", "127.0.0.1", "-U", "postgres", "-Atc", q).CombinedOutput()
				return strings.TrimSpace(string(out))
			}
			until("the database", func() bool { return sql("select 1") == "1" })
			sql("create table t as select g, md5(g::text) m from generate_series(1, 200000) g")
			const look = `cd /d && stat -c '%n %a %u:%g %h %F %t,%T' . a b c f dev x .wh.old "x/ü ş" && readlink c && cat "x/ü ş"`
			cli("run", "--rm", "-v", files+":/d", tool, "sh", "-ec", `cd /d; echo hi >a; ln a b; ln -s a c; mkfifo f; mknod dev c 1 3; mkdir -m 700 x; echo z >"x/ü ş"; touch .wh.old; chown 70000:3 a; chmod 4755 a; chown 999:998 . x; chmod 1750 .`)
			cli("commit", db, image)
			until("the second engine", func() bool { return exec.Command("docker", "exec", second, "docker", "info").Run() == nil })

			from := docker.DefaultManager().ActiveClient()
			to := docker.NewClient(docker.DockerContext{ID: "second", Type: docker.ContextTCP, Host: "tcp://" + cli("port", second, "2375/tcp")})
			var last Progress
			show := func(p Progress) { last = p }
			copyOne := func(c *Copier, w Wish) {
				t.Helper()
				one.Lock()
				defer one.Unlock()
				if err := c.Copy(t.Context(), w); err != nil {
					t.Fatalf("%v: %+v", err, last)
				}
			}
			c := &Copier{From: from, To: to, Journal: filepath.Join(t.TempDir(), "copy.json"), Show: show}
			w := Wish{Images: []string{pg, tool, image}, Volumes: []string{db, files}}
			begun := time.Now()
			copyOne(c, w)
			t.Logf("copied in %v", time.Since(begun).Round(time.Millisecond))
			there := func(args ...string) string {
				t.Helper()
				return cli(append([]string{"exec", second, "docker"}, args...)...)
			}
			run := func(run func(...string) string) string {
				return run("run", "--rm", "--network", "none", "-v", files+":/d", tool, "sh", "-ec", look)
			}
			if was, is := run(cli), run(there); was != is || !strings.Contains(is, ". 1750 999:998") {
				t.Errorf("the files were\n%s\nand are\n%s", was, is)
			}
			if cli("inspect", "-f", "{{.State.Running}}", db) != "true" {
				t.Error("the database was not started again")
			}
			there("run", "-d", "--name", "db", "-v", db+":/var/lib/postgresql/data", image)
			var got string
			until("the copied database", func() bool {
				out, err := exec.Command("docker", "exec", second, "docker", "exec", "db", "psql", "-h", "127.0.0.1", "-U", "postgres", "-Atc", "select count(*), min(m) from t").Output()
				got = strings.TrimSpace(string(out))
				return err == nil
			})
			if want := sql("select count(*), min(m) from t"); got != want || !strings.HasPrefix(got, "200000|") {
				t.Errorf("the database has %s, not %s", got, want)
			}

			p, err := c.Plan(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range w.Images {
				if i := slices.IndexFunc(p.Images, func(im Image) bool { return slices.Contains(im.Names, n) }); i < 0 || p.Images[i].Target != Same {
					t.Errorf("%s is not taken for the same", n)
				}
			}
			// And back: the volume as the database over there left it.
			there("rm", "-f", "db")
			cli("rm", "-f", db)
			cli("volume", "rm", files)
			cli("rmi", image)
			back := &Copier{From: to, To: from, Journal: c.Journal, Show: show}
			copyOne(back, Wish{Images: []string{image}, Volumes: []string{db, files}})
			if a, b := run(there), run(cli); a != b {
				t.Errorf("back they are\n%s\nnot\n%s", b, a)
			}
		})
	}
}
