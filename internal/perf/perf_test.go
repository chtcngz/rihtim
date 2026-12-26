package perf

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/shirou/gopsutil/v4/net"
)

func TestMask(t *testing.T) {
	cases := map[string]string{
		"select * from users where email = 'a@b.c' and id = 42":  "select * from users where email = ? and id = ?",
		"select 'it''s', E'it\\'s' , b'01', x'ff', n'a' from t1": "select ?, ? , ?, ?, ? from t1",
		"update t set a=$1, b = $22 where c2=1.5e-3-4":           "update t set a=$1, b = $22 where c2=?-?",
		`select "Pass 1" from s.t`:                               `select "Pass 1" from s.t`,
		"select $$secret$$, $a$it's $$ in$a$, 1":                 "select ?, ?, ?",
		"/* user='x' /* in */ */ select 1 -- 'secret'\n from t":  "select ? \n from t",
		"alter role x password 'secr":                            "alter role x password ?",
		"select 'a\\' , 'b'":                                     "select ? , ?",
		"insert into t values (-.5, 0xff, 1_000)":                "insert into t values (-?, ?, ?)",
		"select $x$never closed 12":                              "select ?",
		"select e, x from ex where e='1'":                        "select e, x from ex where e=?",
		"select şehir from t where ad='İzmir'":                   "select şehir from t where ad=?",
		"":                                                       "",
	}
	for in, want := range cases {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}

var people = Who{
	Addr: map[string]Peer{
		"172.18.0.4": {Name: "orders", Kind: Service}, "172.19.0.4": {Name: "orders", Kind: Service},
		"172.18.0.5": {Name: "payments", Kind: Service}, "172.18.0.6": {Name: "reports", Kind: Service},
		"172.18.0.7": {Name: "pgbouncer", Kind: Pool, Uses: []string{"mail", "sms"}},
		"172.18.0.8": {Name: "mail", Kind: Service, Via: "pooler"},
		"172.18.0.9": {Name: "datacc", Kind: Tool},
	},
	Self: Peer{Name: "postgres", Kind: Tool},
	Host: Peer{Name: "", Kind: Host},
}

func TestLook(t *testing.T) {
	a := Activity{Max: 100, Size: 1024, Rows: []row{
		{PID: 1, Addr: "172.18.0.4", State: "idle", Text: ""},
		{PID: 2, Addr: "::ffff:172.19.0.4", State: "active", Tx: 11, Query: 11, Text: "select 1"},
		{PID: 3, Addr: "172.18.0.4", State: "idle in transaction", Tx: 20, Since: 1, Text: "select 2"},
		{PID: 4, Addr: "172.18.0.5", State: "idle in transaction", Tx: 700_000, Since: 690_000, Text: "select pg_sleep(5)"},
		{PID: 5, Addr: "172.18.0.6", State: "active", Tx: 600_000, Query: 600_000, Waits: true, By: []int{6}, Text: "update t set p='x'"},
		{PID: 6, Addr: "172.18.0.6", State: "active", Tx: 610_000, Query: 610_000, Waits: true, By: []int{4}, Text: strings.Repeat("a", 1023)},
		{PID: 7, Addr: "172.18.0.7", State: "idle"},
		{PID: 8, Addr: "172.18.0.8", State: "idle"},
		{PID: 9, Addr: "", State: "active", Query: 3, Text: "select 3"},
		{PID: 10, Addr: "192.168.65.1", State: "idle"},
	}}
	v := Look(a, people, false)
	if v.Total != 10 || v.Max != 100 {
		t.Error(v.Total, v.Max)
	}
	got := map[string]Group{}
	for _, g := range v.Groups {
		got[g.Kind+" "+g.Name+" "+g.Via] = g
	}
	// The same service over two networks is one.
	if g := got["service orders "]; g.Total != 3 || g.Active != 1 || g.Idle != 1 || g.Tx != 1 || g.Left != 0 || g.Longest != 3 {
		t.Errorf("orders: %+v", g)
	}
	if g := got["service payments "]; g.Left != 1 || g.Longest != 4 {
		t.Errorf("payments: %+v", g)
	}
	for _, k := range []string{"pool pgbouncer ", "service mail pooler", "tool postgres ", "host  "} {
		if got[k].Total != 1 {
			t.Errorf("%q: %+v of %v", k, got[k], got)
		}
	}
	if v.Groups[0].Name != "orders" {
		t.Error("the largest does not come first:", v.Groups[0].Name)
	}
	var pids []int
	states := map[int]string{}
	for _, o := range v.Ops {
		pids = append(pids, o.PID)
		states[o.PID] = o.State
	}
	if !slices.Equal(pids, []int{4, 6, 5, 3, 2, 9}) {
		t.Error(pids)
	}
	if want := map[int]string{4: Left, 6: Waiting, 5: Waiting, 3: Open, 2: Running, 9: Running}; !reflect.DeepEqual(states, want) {
		t.Error(states)
	}
	if o := v.Ops[2]; o.Query != "update t set p=?" || o.Cut {
		t.Errorf("%+v", o)
	}
	if !v.Ops[1].Cut {
		t.Error("a query as long as the server keeps is not told as cut")
	}
	// The one it waits for waits itself: the one at the end is told.
	if v.Alert == nil || v.Alert.Kind != "blocked" || v.Alert.Who != "payments" || v.Alert.Other != "reports" || v.Alert.PID != 4 || v.Alert.State != Left {
		t.Errorf("%+v", v.Alert)
	}
	if got := Look(a, people, true).Ops[0].Query; got != "select pg_sleep(5)" {
		t.Error(got)
	}
}

func TestAlert(t *testing.T) {
	idle := func(n int) (rows []row) {
		for i := range n {
			rows = append(rows, row{PID: i + 100, Addr: "172.18.0.4", State: "idle"})
		}
		return rows
	}
	left := row{PID: 1, Addr: "172.18.0.5", State: "idle in transaction", Tx: 61_000, Since: 60_000}
	wait := func(ms int64, by ...int) row {
		return row{PID: 2, Addr: "172.18.0.6", State: "active", Waits: true, Tx: ms, Query: ms, By: by}
	}
	cases := []struct {
		name string
		rows []row
		want *Alert
	}{
		{"nothing", idle(79), nil},
		{"80 of 100", idle(80), &Alert{Kind: "full", Who: "orders", Count: 80}},
		{"left open", []row{left}, &Alert{Kind: "left", Who: "payments", PID: 1, MS: 61_000, State: Left}},
		{"left for a short while", []row{{PID: 1, State: "idle in transaction", Tx: 59_000, Since: 58_000}}, nil},
		{"a long query is no fault", []row{{PID: 1, State: "active", Tx: 900_000, Query: 900_000}}, nil},
		{"waits for a moment", []row{wait(100, 1), {PID: 1, State: "active"}}, nil},
		{"blocked comes before full", append(idle(90), left, wait(4_000, 1)), &Alert{Kind: "blocked", Who: "payments", Other: "reports", PID: 1, MS: 61_000, State: Left}},
		{"by one not seen", []row{wait(4_000, 77)}, nil},
		{"two wait for each other", []row{wait(4_000, 3), {PID: 3, Addr: "172.18.0.5", State: "active", Waits: true, Tx: 5_000, Query: 3_500, By: []int{2}}},
			&Alert{Kind: "blocked", Who: "payments", Other: "reports", PID: 3, MS: 5_000, State: Waiting}},
	}
	for _, c := range cases {
		if got := Look(Activity{Max: 100, Rows: c.rows}, people, false).Alert; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestLookKeepsTheLongest(t *testing.T) {
	a := Activity{Max: 1000}
	for i := range 600 {
		a.Rows = append(a.Rows, row{PID: i + 1, State: "active", Query: int64(i), Text: "select 1"})
	}
	if v := Look(a, people, false); len(v.Ops) != shownOps || v.Ops[0].PID != 600 || v.Groups[0].Total != 600 {
		t.Error(len(v.Ops), v.Ops[0], v.Groups[0])
	}
}

func TestOwners(t *testing.T) {
	o := Owners{}
	o.See(Activity{Rows: []row{
		{Addr: "172.18.0.4", User: "orders", DB: "shop"}, {Addr: "172.18.0.9", User: "orders", DB: "shop"},
		{Addr: "172.18.0.5", User: "shop", DB: "shop"}, {Addr: "172.18.0.6", User: "shop", DB: "shop"},
		{Addr: "172.18.0.7", User: "mail", DB: "shop"},
		{Addr: "10.0.0.1", User: "ide", DB: "shop"}, {Addr: "172.18.0.4", User: "", DB: ""},
	}}, people)
	if s := o.Of("orders"); !s.Exact || s.By != "user" || !slices.Equal(s.Also, []string{"datacc"}) || len(s.Accounts) != 1 {
		t.Errorf("%+v", s)
	}
	if s := o.Of("payments"); s.Exact || !slices.Equal(s.With, []string{"reports"}) {
		t.Errorf("%+v", s)
	}
	if s := o.Of("mail"); s.Exact || !slices.Equal(s.With, []string{"sms"}) {
		t.Errorf("behind a pooler: %+v", s)
	}
	if s := o.Of("nobody"); s.Exact || len(s.With) != 0 {
		t.Errorf("%+v", s)
	}
	for user, want := range map[string]string{"orders": "orders", "shop": "", "mail": "", "ide": "", "other": ""} {
		if got := o.Name(Account{user, "shop"}); got != want {
			t.Errorf("Name(%s) = %q, want %q", user, got, want)
		}
	}
	// The same user in a database of its own.
	c := o.Clone()
	c.Add(Account{"shop", "stock"}, "stock", Service)
	if s := c.Of("stock"); !s.Exact || s.By != "database" {
		t.Errorf("%+v", s)
	}
	if len(o.Of("stock").Accounts) != 0 {
		t.Error("the copy changed its original")
	}
}

func TestUserIn(t *testing.T) {
	cases := map[[2]string]string{
		{"DB", "postgres://shop:p@w@db:5432/stock"}: "shop", {"DB", "postgresql://a%40b@db/x"}: "a@b", {"DB", "postgres://db/shop"}: "",
		{"SPRING_DATASOURCE_URL", "jdbc:postgresql://db/shop?ssl=no&user=own"}: "own",
		{"DSN", "host=db user='shop' dbname=stock"}:                            "shop", {"ConnectionStrings__Db", "Host=db;User=net;Password=x"}: "net",
		{"PGUSER", "shop"}: "shop", {"db_username", "shop"}: "shop", {"DB_NAME", "shop"}: "", {"MODE", ""}: "",
	}
	for in, want := range cases {
		if got := UserIn(in[0], in[1]); got != want {
			t.Errorf("UserIn(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

// line is a row of /proc/net/tcp.
func line(local, remote, state string) string {
	end := func(s string) string {
		p := netip.MustParseAddrPort(s)
		b := p.Addr().AsSlice()
		for i := 0; i < len(b); i += 4 {
			binary.NativeEndian.PutUint32(b[i:], binary.BigEndian.Uint32(b[i:]))
		}
		return strings.ToUpper(hex.EncodeToString(b)) + fmt.Sprintf(":%04X", p.Port())
	}
	return "   0: " + end(local) + " " + end(remote) + " " + state + " 00000000:00000000 00:00000000 00000000 70 0 1\n"
}

func TestClients(t *testing.T) {
	table := "  sl  local_address rem_address   st\n" +
		line("0.0.0.0:6432", "0.0.0.0:0", "0A") +
		line("172.18.0.7:6432", "172.18.0.4:41000", "01") + line("172.18.0.7:6432", "172.18.0.4:41001", "01") +
		line("172.18.0.7:6432", "172.18.0.5:41000", "06") + // closing
		line("127.0.0.1:6432", "127.0.0.1:41000", "01") +
		line("172.18.0.7:51000", "172.18.0.2:5432", "01") + // its own, to the server
		line("[::ffff:172.18.0.7]:6432", "[::ffff:172.18.0.6]:9", "01") + "broken line x y z\n"
	if got := Clients(table); !slices.Equal(got, []string{"172.18.0.4", "172.18.0.6"}) {
		t.Error(got)
	}
}

func TestHostUsers(t *testing.T) {
	c := func(pid int32, status string, local, remote uint32) net.ConnectionStat {
		return net.ConnectionStat{Pid: pid, Status: status, Laddr: net.Addr{Port: local}, Raddr: net.Addr{Port: remote}}
	}
	listens := map[int]string{8081: "orders", 8082: "payments"}
	proxy := []net.ConnectionStat{c(1, "LISTEN", 15432, 0), c(1, "ESTABLISHED", 15432, 50000), c(10, "LISTEN", 8081, 0), c(20, "LISTEN", 8082, 0), c(30, "LISTEN", 9999, 0)}
	cases := []struct {
		name  string
		more  []net.ConnectionStat
		names []string
		known bool
	}{
		{"one service", []net.ConnectionStat{c(10, "ESTABLISHED", 50000, 15432), c(10, "ESTABLISHED", 50001, 15432)}, []string{"orders"}, true},
		{"two", []net.ConnectionStat{c(10, "ESTABLISHED", 50000, 15432), c(20, "ESTABLISHED", 50001, 15432)}, []string{"orders", "payments"}, true},
		{"and a program that is no service", []net.ConnectionStat{c(10, "ESTABLISHED", 50000, 15432), c(30, "ESTABLISHED", 50001, 15432)}, []string{"orders"}, false},
		{"one that cannot be seen", []net.ConnectionStat{c(0, "ESTABLISHED", 50000, 15432)}, nil, false},
		{"none", []net.ConnectionStat{c(10, "ESTABLISHED", 50000, 6379)}, nil, false},
	}
	for _, x := range cases {
		names, known := hostUsers(slices.Concat(proxy, x.more), []int{15432}, listens)
		if !slices.Equal(names, x.names) || known != x.known {
			t.Errorf("%s: %v %v", x.name, names, known)
		}
	}
}

func TestStatisticsState(t *testing.T) {
	cases := map[string]Activity{
		"off": {Lib: "timescaledb", Ext: "1.11"}, "ready": {Lib: "a, pg_stat_statements"}, "on": {Lib: `"$libdir/pg_stat_statements"`, Ext: "1.11"},
	}
	for want, a := range cases {
		if got := a.Statistics(); got != want {
			t.Errorf("%+v: %s, want %s", a, got, want)
		}
	}
}

func TestSwitch(t *testing.T) {
	s := func(v string) *string { return &v }
	good := Setup{Super: true, Available: true, Source: "default"}
	on, err := good.On()
	if err != nil || !on.Restart || !slices.Equal(on.Before, []string{"alter system set shared_preload_libraries = 'pg_stat_statements'"}) {
		t.Error(on, err)
	}
	// What the server loads already stays.
	kept := good
	kept.Lib, kept.Source = `timescaledb, "o'dd"`, "configuration file"
	if on, _ = kept.On(); on.Before[0] != "alter system set shared_preload_libraries = 'timescaledb', 'o''dd', 'pg_stat_statements'" {
		t.Error(on)
	}
	ready := good
	ready.Lib = "pg_stat_statements"
	if on, err = ready.On(); err != nil || on.Restart || len(on.Before) != 0 || len(on.After) != 1 {
		t.Error("only the extension is missing:", on, err)
	}
	for name, bad := range map[string]Setup{
		"not allowed":      {Available: true},
		"no library":       {Super: true},
		"from the command": {Super: true, Available: true, Source: "command line", Lib: "x"},
	} {
		if _, err := bad.On(); err == nil {
			t.Error(name, "is not refused")
		}
	}

	offs := []struct {
		name string
		s    Setup
		want []string
	}{
		{"ours", Setup{Super: true, Ours: true, Auto: s("pg_stat_statements")}, []string{clearSums, "drop extension if exists pg_stat_statements", "alter system reset shared_preload_libraries"}},
		{"the project's extension stays", Setup{Super: true, Auto: s("pg_stat_statements")}, []string{"alter system reset shared_preload_libraries"}},
		{"back to the file's", Setup{Super: true, File: s("timescaledb"), Auto: s("timescaledb, pg_stat_statements")}, []string{"alter system reset shared_preload_libraries"}},
		{"others set the same way stay", Setup{Super: true, Auto: s("auto_explain, pg_stat_statements")}, []string{"alter system set shared_preload_libraries = 'auto_explain'"}},
		{"the project's own", Setup{Super: true, File: s("pg_stat_statements"), Auto: s("pg_stat_statements")}, nil},
		{"by the command", Setup{Super: true, Source: "command line", Auto: s("pg_stat_statements")}, nil},
	}
	for _, c := range offs {
		off, err := c.s.Off()
		if (err != nil) != (c.want == nil) || !slices.Equal(off.Before, c.want) {
			t.Errorf("%s: %v %v", c.name, off, err)
		}
	}
}

func TestTopSQL(t *testing.T) {
	old := topSQL(Activity{Ext: "1.7", Schema: "public"}, nil)
	if !strings.Contains(old, "total_time") || strings.Contains(old, "total_exec_time") || strings.Contains(old, "_info") {
		t.Error(old)
	}
	now := topSQL(Activity{Ext: "1.10", Schema: `"My"`}, []Account{{`o'x\`, "shop"}})
	for _, want := range []string{"total_exec_time", `"My".pg_stat_statements_info`, `(E'o\'x\\', E'shop')`} {
		if !strings.Contains(now, want) {
			t.Errorf("no %s in %s", want, now)
		}
	}
	if none := topSQL(Activity{Ext: "1.10"}, []Account{}); !strings.Contains(none, "in ((null, null))") {
		t.Error("no account is not every account:", none)
	}
}

func TestAskRefusals(t *testing.T) {
	l := Login{Container: "c", User: "u", Password: "secret"}
	cases := map[string]string{
		"ERROR:  column \"backend_type\" does not exist\nLINE 1": "PostgreSQL 10 or newer is needed",
		"sh: exec: line 1: psql: not found":                      "its container has no psql",
		"":                                                       "PostgreSQL gave no answer",
		"psql: error: connection to server on socket \"/run/postgresql/.s.PGSQL.5432\" failed: No such file or directory\n\tIs the server running?": ErrNoServer.Error(),
		"psql: error: FATAL:  the database system is starting up\nmore":                                                                             "psql: error: FATAL:  the database system is starting up",
	}
	for out, want := range cases {
		_, err := Read(t.Context(), func(context.Context, string, []string, []string) (string, error) { return out, nil }, l)
		if err == nil || err.Error() != want {
			t.Errorf("%q: %v", out, err)
		}
	}
	broken := errors.New("no such container")
	if _, err := Read(t.Context(), func(context.Context, string, []string, []string) (string, error) { return "", broken }, l); err != broken {
		t.Error(err)
	}
	_, err := Read(t.Context(), func(_ context.Context, _ string, cmd, env []string) (string, error) {
		if strings.Contains(strings.Join(cmd, " "), "secret") || !slices.Contains(env, "PGPASSWORD=secret") {
			t.Error("the password is in the command line:", cmd)
		}
		if !strings.Contains(strings.Join(env, " "), "default_transaction_read_only=on") {
			t.Error("a read may write:", env)
		}
		// A warning may come first.
		return "WARNING: x\n{\"max\": 5}\n", nil
	}, l)
	if err != nil || strings.Contains(fmt.Sprintf("%v %+v %#v", l, l, l), "secret") {
		t.Error(err, l)
	}
}
