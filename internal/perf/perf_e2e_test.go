package perf

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

func cli(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v: %s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

// server starts a PostgreSQL and two clients of it, each a container on its network.
func server(t *testing.T, image string) (Login, Exec, Who) {
	t.Helper()
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	if exec.Command("docker", "image", "inspect", image).Run() != nil {
		if out, err := exec.Command("docker", "pull", "-q", image).CombinedOutput(); err != nil {
			t.Skipf("no %s: %s", image, out)
		}
	}
	network := cli(t, "network", "create", "rihtim-perf-"+strings.ToLower(strings.NewReplacer("/", "-", ".", "-").Replace(t.Name())))
	t.Cleanup(func() { cli(t, "network", "rm", network) })
	run := func(args ...string) string {
		id := cli(t, append([]string{"run", "-d", "--network", network}, args...)...)
		t.Cleanup(func() { cli(t, "rm", "-fv", id) })
		return id
	}
	db := run("--network-alias", "db", "-e", "POSTGRES_USER=shop", "-e", "POSTGRES_PASSWORD=shop", "-e", "PGHOST=nowhere", image)
	who := Who{Addr: map[string]Peer{}, Self: Peer{Name: "db", Kind: Tool}, Host: Peer{Kind: Host}}
	for _, name := range []string{"orders", "reports"} {
		id := run("--init", "-e", "PGHOST=db", "-e", "PGUSER=shop", "-e", "PGPASSWORD=shop", image, "sleep", "600")
		who.Addr[cli(t, "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", id)] = Peer{Name: name, Kind: Service}
		who.Addr[name] = Peer{Name: id}
	}
	l := Login{Container: db, Port: "5432", User: "shop", Password: "shop", Database: "shop"}
	for until := time.Now().Add(time.Minute); exec.Command("docker", "exec", db, "pg_isready", "-h", "127.0.0.1").Run() != nil; time.Sleep(300 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal(cli(t, "logs", "--tail", "15", db))
		}
	}
	return l, cl.ExecOutputAPI, who
}

func TestE2EPostgres(t *testing.T) {
	// RIHTIM_TEST_POSTGRES: other versions, comma separated.
	images := []string{"postgres:17-alpine"}
	if v := os.Getenv("RIHTIM_TEST_POSTGRES"); v != "" {
		images = strings.Split(v, ",")
	}
	for _, image := range images {
		t.Run(image[strings.LastIndex(image, ":")+1:], func(t *testing.T) {
			t.Parallel()
			tryServer(t, image)
		})
	}
}

func tryServer(t *testing.T, image string) {
	l, run, who := server(t, image)
	ctx := t.Context()
	sql := func(service, q string) {
		t.Helper()
		cli(t, "exec", who.Addr[service].Name, "psql", "-Xqc", q)
	}
	sql("orders", "create table stock (id int primary key, n int); insert into stock values (1, 5)")
	// One leaves its transaction open, the other waits for it.
	leave := exec.Command("docker", "exec", "-i", who.Addr["orders"].Name, "psql", "-X", "-q")
	in, _ := leave.StdinPipe()
	if err := leave.Start(); err != nil {
		t.Fatal(err)
	}
	in.Write([]byte("begin; update stock set n = 4 where id = 1; select 'gizli';\n"))
	wait := exec.Command("docker", "exec", who.Addr["reports"].Name, "psql", "-Xqc", "update stock set n = 987654 where id = 1")
	time.Sleep(time.Second)
	if err := wait.Start(); err != nil {
		t.Fatal(err)
	}
	var a Activity
	var v View
	for until := time.Now().Add(30 * time.Second); v.Alert == nil; time.Sleep(500 * time.Millisecond) {
		var err error
		if a, err = Read(ctx, run, l); err != nil {
			t.Fatal(err)
		}
		if v = Look(a, who, false); time.Now().After(until) {
			t.Fatalf("no one is told to wait: %+v", v)
		}
	}
	if v.Alert.Kind != "blocked" || v.Alert.Who != "orders" || v.Alert.Other != "reports" {
		t.Errorf("%+v", v.Alert)
	}
	if v.Total != 2 || v.Max != 100 || !a.Super || a.Size != 1024 || a.Statistics() != "off" || !strings.HasPrefix(image[strings.LastIndex(image, ":")+1:], a.VersionName()) {
		t.Errorf("%d of %d, %+v", v.Total, v.Max, a)
	}
	for _, o := range v.Ops {
		if strings.Contains(o.Query, "gizli") || strings.Contains(o.Query, "987654") {
			t.Error("a value is shown:", o.Query)
		}
	}
	if open := Look(a, who, true).Ops[0]; open.Query != "select 'gizli';" || open.App != "psql" || open.DB != "shop" {
		t.Errorf("%+v", open)
	}
	in.Close()
	leave.Wait()
	if err := wait.Wait(); err != nil {
		t.Error("the one that waited did not go on:", err)
	}

	// The statistics, turned on beside a library the server has already.
	if err := Apply(ctx, run, l, []string{"alter system set shared_preload_libraries = 'auto_explain'"}); err != nil {
		t.Fatal(err)
	}
	restart := func() {
		t.Helper()
		cli(t, "restart", l.Container)
		wait, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := Ready(wait, run, l); err != nil {
			t.Fatal(err)
		}
	}
	restart()
	turn := func(way func(Setup) (Switch, error)) {
		t.Helper()
		s, err := ReadSetup(ctx, run, l)
		if err != nil {
			t.Fatal(err)
		}
		sw, err := way(s)
		if err != nil {
			t.Fatalf("%v of %+v", err, s)
		}
		if err := Apply(ctx, run, l, sw.Before); err != nil {
			t.Fatal(err)
		}
		if sw.Restart {
			restart()
		}
		if err := Apply(ctx, run, l, sw.After); err != nil {
			t.Fatal(err)
		}
		if a, err = Read(ctx, run, l); err != nil {
			t.Fatal(err)
		}
	}
	turn(Setup.On)
	if a.Statistics() != "on" || a.Lib != "auto_explain, pg_stat_statements" {
		t.Fatalf("%+v", a)
	}
	sql("orders", "create role own login password 'parola'")
	sql("orders", "grant all on stock to own")
	sql("reports", "select n from stock where id = 1")
	cli(t, "exec", "-e", "PGUSER=own", "-e", "PGPASSWORD=parola", "-e", "PGDATABASE=shop", who.Addr["reports"].Name, "psql", "-Xqc", "/* c */ update stock set n = 31337")
	top, err := ReadTop(ctx, run, l, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	var queries []string
	for _, r := range top.Rows {
		queries = append(queries, r.Query)
		if r.Calls < 1 || r.Total <= 0 || r.Mean <= 0 {
			t.Errorf("%+v", r)
		}
	}
	all := strings.Join(queries, "\n")
	if !strings.Contains(all, "update stock set n = $1") || !strings.Contains(all, "where id = $1") {
		t.Error("not there:", all)
	}
	for _, no := range []string{"parola", "31337", "pg_stat_activity", "role"} {
		if strings.Contains(all, no) {
			t.Errorf("%s is shown: %s", no, all)
		}
	}
	own, err := ReadTop(ctx, run, l, a, []Account{{"own", "shop"}})
	if err != nil || len(own.Rows) != 1 || own.Rows[0].User != "own" {
		t.Errorf("one account's: %+v %v", own, err)
	}
	if none, err := ReadTop(ctx, run, l, a, []Account{}); err != nil || len(none.Rows) != 0 {
		t.Errorf("no account's: %+v %v", none, err)
	}
	if err := ResetTop(ctx, run, l, a); err != nil {
		t.Error(err)
	}
	if again, err := ReadTop(ctx, run, l, a, []Account{{"own", "shop"}}); err != nil || len(again.Rows) != 0 {
		t.Errorf("after a reset: %+v %v", again, err)
	}

	// Off and on again: what was counted before is not taken up again.
	cli(t, "exec", "-e", "PGUSER=own", "-e", "PGPASSWORD=parola", "-e", "PGDATABASE=shop", who.Addr["reports"].Name, "psql", "-Xqc", "update stock set n = 31337")
	turn(Setup.Off)
	turn(Setup.On)
	if again, err := ReadTop(ctx, run, l, a, []Account{{"own", "shop"}}); err != nil || len(again.Rows) != 0 {
		t.Errorf("after off and on: %+v %v", again, err)
	}
	turn(Setup.Off)
	if a.Statistics() != "off" || a.Lib != "auto_explain" || a.Ext != "" {
		t.Errorf("not as before: %+v", a)
	}
	if n := cli(t, "exec", who.Addr["orders"].Name, "psql", "-XAtc", "select n from stock"); n != "31337" {
		t.Error("the data changed:", n)
	}
	// Nothing run beside it was taken for a crash.
	log := cli(t, "logs", l.Container)
	for _, bad := range []string{"terminated by signal", "terminating any other active", "not properly shut down"} {
		if strings.Contains(log, bad) {
			t.Error("the database crashed:", bad)
		}
	}
	if refused := slices.ContainsFunc(strings.Split(log, "\n"), func(s string) bool { return strings.Contains(s, "FATAL") && strings.Contains(s, "option") }); refused {
		t.Error("our options were refused:", log)
	}
}
