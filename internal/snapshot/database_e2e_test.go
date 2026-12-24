package snapshot

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runDatabase starts an image with a database in it, and waits until ready says so.
func runDatabase(t *testing.T, image, ready string, args ...string) string {
	t.Helper()
	if _, err := query(t.Context(), "image", "inspect", image); err != nil {
		if out, err := exec.Command("docker", "pull", "-q", image).CombinedOutput(); err != nil {
			t.Skipf("no %s: %s", image, out)
		}
	}
	command := []string{}
	for i, a := range args {
		if a == "--" {
			args, command = args[:i], args[i+1:]
			break
		}
	}
	id := dockerDo(t, append(append(append([]string{"run", "-d"}, args...), image), command...)...)
	t.Cleanup(func() { dockerDo(t, "rm", "-fv", id) })
	waitFor(t, id, ready)
	return id
}

func waitFor(t *testing.T, id, ready string) {
	t.Helper()
	for until := time.Now().Add(time.Minute); ; time.Sleep(300 * time.Millisecond) {
		if _, err := query(t.Context(), "exec", id, "sh", "-ec", ready); err == nil {
			return
		} else if time.Now().After(until) || dockerDo(t, "inspect", "-f", "{{.State.Running}}", id) != "true" {
			t.Fatal("not ready:", err, dockerDo(t, "logs", "--tail", "15", id))
		}
	}
}

// follow runs the commands a developer is given, without a shell.
func follow(t *testing.T, commands []string) {
	t.Helper()
	for _, c := range commands {
		var args []string
		for i, part := range strings.Split(c, `"`) {
			if i%2 == 1 {
				args = append(args, part)
			} else {
				args = append(args, strings.Fields(part)...)
			}
		}
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", c, err, out)
		}
	}
}

func nothingLeft(t *testing.T, s Store) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(s.Base, ".pending-*")); len(left) != 0 {
		t.Error("left:", left)
	}
}

// neverCrashed: PostgreSQL took nothing that was run beside it for a crash of its own, for which it ends
// every connection.
func neverCrashed(t *testing.T, id string) {
	t.Helper()
	out, err := exec.Command("docker", "logs", id).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(out)) {
		if strings.Contains(line, "terminated by signal") || strings.Contains(line, "terminating any other active") || strings.Contains(line, "not properly shut down") {
			t.Error("the database crashed: ", line)
		}
	}
}

func TestE2EBackUpPostgres(t *testing.T) {
	needDocker(t)
	// Ready on TCP: the server that sets the first database up listens on its socket only.
	cases := map[string]struct {
		image, ready string
		args         []string
		d            Database
	}{
		"official": {"postgres:17-alpine", "pg_isready -h 127.0.0.1", []string{"-e", "POSTGRES_PASSWORD=x", "-e", "POSTGRES_USER=own", "-e", "POSTGRES_DB=shop", "-e", "PGHOST=nowhere.invalid"},
			Database{User: "own", Database: "shop", Port: "5432"}},
		"old, asks for a password, own port": {"postgres:13", "pg_isready -h 127.0.0.1 -p 5555", []string{"-e", "POSTGRES_PASSWORD=p w$1", "-e", "POSTGRES_INITDB_ARGS=--auth=scram-sha-256", "-e", "PGPORT=5555"},
			Database{User: "postgres", Password: "p w$1", Database: "postgres", Port: "5555"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, root := workspace(t, "pg")
			id := runDatabase(t, c.image, c.ready, c.args...)
			c.d.Kind, c.d.Container, c.d.Service, c.d.Image = "postgres", id, "db", c.image
			c.d.Name = strings.TrimPrefix(dockerDo(t, "inspect", "-f", "{{.Name}}", id), "/")
			started := dockerDo(t, "inspect", "-f", "{{.State.StartedAt}}", id)
			sql := func(db, q string) string {
				t.Helper()
				return dockerDo(t, "exec", "-e", "PGHOST=", "-e", "PGPASSWORD="+c.d.Password, "-e", "PGDATABASE="+db, id, "psql", "-XAtqw", "-v", "ON_ERROR_STOP=1", "-U", c.d.User, "-c", q)
			}
			sql(c.d.Database, `CREATE DATABASE "odd = name'x"`)
			sql(c.d.Database, "CREATE TABLE t AS SELECT i, md5(i::text) FROM generate_series(1, 200000) i")
			sql("odd = name'x", "CREATE TABLE u AS SELECT 'here' AS v")

			b, err := s.BackUp(t.Context(), load(t, root), c.d, nil)
			if err != nil {
				t.Fatal(err)
			}
			nothingLeft(t, s)
			list, err := s.ListBackups()
			if err != nil || len(list) != 1 || list[0].Broken || list[0].ID != b.ID || list[0].Project != "pg" {
				t.Fatalf("%+v %v", list, err)
			}
			var names []string
			for _, f := range b.Files {
				names = append(names, f.Database)
				if got, _ := hashFile(filepath.Join(s.BackupFolder(b.ID), f.Name)); got != f.Sum || f.Bytes == 0 {
					t.Errorf("%+v", f)
				}
			}
			if all := strings.Join(names, "|"); !strings.Contains(all, "odd = name'x") || !strings.Contains(all, c.d.Database) || strings.Contains(all, "template") {
				t.Error(all)
			}
			if text := get(t, filepath.Join(s.BackupFolder(b.ID), manifestName)); c.d.Password != "" && strings.Contains(text, c.d.Password) {
				t.Error("the password is written down:", text)
			}
			if got := dockerDo(t, "inspect", "-f", "{{.State.StartedAt}}", id); got != started {
				t.Error("the database was restarted")
			}

			// As the window tells to, beside the data in use.
			sql(c.d.Database, "TRUNCATE t")
			if c.d.Password == "" {
				t.Setenv("PGHOST", "")
				for i := range list[0].Restore {
					list[0].Restore[i] = strings.Replace(list[0].Restore[i], "exec -i", "exec -i -e PGHOST=", 1)
				}
			} else {
				for i := range list[0].Restore {
					list[0].Restore[i] = strings.Replace(list[0].Restore[i], "exec -i", `exec -i -e "PGPASSWORD=`+c.d.Password+`"`, 1)
				}
			}
			follow(t, list[0].Restore)
			if got := sql(c.d.Database+"_restored", "SELECT count(*), max(md5) FROM t"); got != sql(c.d.Database, "SELECT 200000, max(md5(i::text)) FROM generate_series(1, 200000) i") {
				t.Error("restored:", got)
			}
			if got := sql("odd_name_x_restored", "SELECT v FROM u"); got != "here" {
				t.Error("restored:", got)
			}

			wrong := c.d
			wrong.User = "nobody"
			if _, err = s.BackUp(t.Context(), load(t, root), wrong, nil); err == nil || !strings.Contains(err.Error(), "nobody") {
				t.Error("a wrong login:", err)
			}
			nothingLeft(t, s)
			neverCrashed(t, id)
		})
	}
}

// Cancelled, or with its docker client killed, a backup leaves no pg_dump in the container: it would
// keep its transaction and its locks open.
func TestE2EBackUpCancelled(t *testing.T) {
	needDocker(t)
	s, root := workspace(t, "stops")
	id := runDatabase(t, "postgres:17-alpine", "pg_isready -h 127.0.0.1", "-e", "POSTGRES_PASSWORD=x")
	d := Database{Kind: "postgres", Container: id, Name: "db", Service: "db", User: "postgres", Database: "postgres", Port: "5432"}
	sql := func(q string) string { return dockerDo(t, "exec", id, "psql", "-XAtqU", "postgres", "-c", q) }
	sql("CREATE TABLE t AS SELECT i FROM generate_series(1, 10) i")
	// Behind this lock the dump stays where it is, for as long as the test needs it to.
	lock := exec.Command("docker", "exec", id, "psql", "-XqU", "postgres", "-c", "BEGIN; LOCK TABLE t; SELECT pg_sleep(20)")
	if err := lock.Start(); err != nil {
		t.Fatal(err)
	}
	const dumping = "SELECT count(*) FROM pg_stat_activity WHERE application_name = 'pg_dump' OR application_name = 'rihtim backup'"
	until := func(want, what string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); sql(dumping) != want; time.Sleep(100 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	for end := time.Now().Add(10 * time.Second); sql("SELECT count(*) FROM pg_locks WHERE relation = 't'::regclass AND mode = 'AccessExclusiveLock' AND granted") != "1"; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no lock")
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := s.BackUp(ctx, load(t, root), d, nil); done <- err }()
	until("1", "no dump")
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	until("0", "the cancelled dump goes on in the container")
	nothingLeft(t, s)

	// As when Rıhtım itself is killed: nobody closes anything.
	client := exec.Command("docker", "exec", "-i", "-e", "PGUSER=postgres", id, "sh", "-c", inContainer, "sh", "pg_dump", "-w", "-Fc")
	in, err := client.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err = client.Start(); err != nil {
		t.Fatal(err)
	}
	until("1", "no dump")
	_ = client.Process.Kill()
	_ = client.Wait()
	until("0", "the dump goes on without its client")
	_ = lock.Process.Kill()
	_ = lock.Wait()
	neverCrashed(t, id)
}

func TestE2EBackUpRedis(t *testing.T) {
	needDocker(t)
	cases := map[string]struct {
		image string
		args  []string
		d     Database
	}{
		"streamed, with a password": {"redis:7-alpine", []string{"--", "--requirepass", "s$e c", "--port", "7001"}, Database{Password: "s$e c", Port: "7001"}},
		"by a file, append only":    {"redis:5-alpine", []string{"--", "--appendonly", "yes"}, Database{Port: "6379"}},
		"no checksum, a user":       {"valkey/valkey:8-alpine", []string{"--", "--rdbchecksum", "no"}, Database{User: "me", Password: "pw", Port: "6379"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, root := workspace(t, "rd")
			cli := "redis-cli -p " + c.d.Port
			auth := "REDISCLI_AUTH="
			if c.d.User == "" && c.d.Password != "" {
				auth += c.d.Password
			}
			do := func(id string, args ...string) string {
				t.Helper()
				return dockerDo(t, append([]string{"exec", "-e", auth, id, "redis-cli", "-p", c.d.Port}, args...)...)
			}
			id := runDatabase(t, c.image, cli+" PING | grep -E 'PONG|NOAUTH'", c.args...)
			c.d.Kind, c.d.Container, c.d.Service, c.d.Image = "redis", id, "cache", c.image
			c.d.Name = strings.TrimPrefix(dockerDo(t, "inspect", "-f", "{{.Name}}", id), "/")
			if c.d.User != "" {
				do(id, "ACL", "SETUSER", c.d.User, "on", ">"+c.d.Password, "~*", "&*", "+@all")
			}
			do(id, "SET", "proof", "here")
			do(id, "EVAL", "for i=1,20000 do redis.call('HSET', 'h'..(i%50), i, string.rep('x', 40)..i) end", "0")
			b, err := s.BackUp(t.Context(), load(t, root), c.d, nil)
			if err != nil {
				t.Fatal(err)
			}
			nothingLeft(t, s)
			do(id, "SET", "proof", "later")
			dockerDo(t, "run", "--rm", "--network=none", "-v", s.BackupFolder(b.ID)+":/b:ro", "--entrypoint", "redis-check-rdb", c.image, "/b/dump.rdb")

			list, err := s.ListBackups()
			if err != nil || len(list) != 1 || list[0].Broken {
				t.Fatalf("%+v %v", list, err)
			}
			t.Cleanup(func() { dockerDo(t, "rm", "-fv", c.d.Name+"-restored") })
			follow(t, list[0].Restore)
			waitFor(t, c.d.Name+"-restored", "redis-cli PING | grep PONG")
			restored := func(args ...string) string {
				return dockerDo(t, append([]string{"exec", c.d.Name + "-restored", "redis-cli"}, args...)...)
			}
			if restored("GET", "proof") != "here" || restored("DBSIZE") != "51" || restored("HLEN", "h7") != "400" {
				t.Error("restored:", restored("GET", "proof"), restored("DBSIZE"), restored("HLEN", "h7"))
			}
			if do(id, "GET", "proof") != "later" {
				t.Error("the Redis in use was touched")
			}

			wrong := c.d
			wrong.Password, wrong.Port = "no", "1"
			if _, err = s.BackUp(t.Context(), load(t, root), wrong, nil); err == nil {
				t.Error("a wrong login")
			}
			nothingLeft(t, s)
		})
	}
	t.Run("no tools", func(t *testing.T) {
		s, root := workspace(t, "none")
		id := runDatabase(t, HelperImage, "true", "--", "sleep", "300")
		for _, kind := range []string{"redis", "postgres"} {
			_, err := s.BackUp(t.Context(), load(t, root), Database{Kind: kind, Container: id, Name: "box", Port: "1"}, nil)
			if err == nil || !strings.Contains(err.Error(), "has no tool") {
				t.Error(kind, err)
			}
		}
	})
}
