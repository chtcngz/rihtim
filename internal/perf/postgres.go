// Package perf tells what a workspace's services do in its PostgreSQL servers: whose connections are
// open, what runs, who waits for whom, and which queries took the most time. It only reads, keeps
// nothing, and gives a query without its values unless they are asked for.
package perf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Exec runs a command in a container and returns what it printed (docker.Client.ExecOutputAPI).
type Exec func(ctx context.Context, id string, cmd, env []string) (string, error)

// Login is a PostgreSQL server as reached from inside its own container, by the server's own user: an
// ordinary one sees neither the addresses nor the queries of others, and is refused when all
// connections are taken.
type Login struct {
	Container, Port, User, Password, Database string
}

func (l Login) String() string   { return l.Container + " [login]" }
func (l Login) GoString() string { return l.String() }

// psql becomes the client itself, so nothing is left behind in the container: PostgreSQL would take the
// end of an orphan for a crash. The settings it would take from the container's environment are taken away.
const psql = `unset PGHOST PGHOSTADDR PGSERVICE PGSERVICEFILE; exec psql -XqAt -v ON_ERROR_STOP=1 "$@"`

const (
	readLimit  = 2 * time.Second
	writeLimit = 30 * time.Second
	// ours marks our own queries, which the statistics leave out.
	ours = "/* rihtim */"
)

func (l Login) run(ctx context.Context, exec Exec, write bool, limit time.Duration, sql ...string) (string, error) {
	options := fmt.Sprintf("-c statement_timeout=%d -c lock_timeout=%d", limit.Milliseconds(), limit.Milliseconds())
	if !write {
		options += " -c default_transaction_read_only=on"
	}
	cmd := []string{"sh", "-c", psql, "sh"}
	for _, s := range sql {
		cmd = append(cmd, "-c", s)
	}
	ctx, cancel := context.WithTimeout(ctx, limit+3*time.Second)
	defer cancel()
	out, err := exec(ctx, l.Container, cmd, []string{"PGUSER=" + l.User, "PGPASSWORD=" + l.Password, "PGPORT=" + l.Port, "PGDATABASE=" + l.Database,
		"PGCONNECT_TIMEOUT=2", "PGAPPNAME=rihtim", "PGCLIENTENCODING=UTF8", "PGOPTIONS=" + options})
	return strings.TrimSpace(out), err
}

// ask reads the one JSON object a query answers with.
func (l Login) ask(ctx context.Context, exec Exec, sql string, into any) error {
	out, err := l.run(ctx, exec, false, readLimit, sql)
	if err != nil {
		return err
	}
	// A warning may come before it.
	if i := strings.Index("\n"+out, "\n{"); i >= 0 {
		return json.NewDecoder(strings.NewReader(out[i:])).Decode(into)
	}
	return refusal(out)
}

// ErrNoServer: no server runs in the container; its image is used for a client alone.
var ErrNoServer = errors.New("no PostgreSQL server runs there")

func refusal(out string) error {
	switch {
	case strings.Contains(out, ".s.PGSQL.") && strings.Contains(out, "No such file or directory"):
		return ErrNoServer
	case strings.Contains(out, "backend_type"):
		return errors.New("PostgreSQL 10 or newer is needed")
	case strings.Contains(out, "psql: not found"), strings.Contains(out, "psql: No such file"):
		return errors.New("its container has no psql")
	case out == "":
		return errors.New("PostgreSQL gave no answer")
	}
	line, _, _ := strings.Cut(out, "\n")
	return errors.New(strings.TrimSpace(line))
}

// The times come as milliseconds, so the two clocks need not agree. pg_blocking_pids takes the lock
// table's own locks for a moment: it is asked only for those that wait for a lock.
const activitySQL = `with a as (select * from pg_stat_activity where backend_type = 'client backend' and pid <> pg_backend_pid())
select ` + ours + ` json_build_object(
 'version', current_setting('server_version_num')::int,
 'max', current_setting('max_connections')::int,
 'size', pg_size_bytes(current_setting('track_activity_query_size')),
 'super', current_setting('is_superuser') = 'on',
 'lib', (select setting from pg_settings where name = 'shared_preload_libraries'),
 'ext', (select extversion from pg_extension where extname = 'pg_stat_statements'),
 'schema', (select quote_ident(nspname) from pg_extension e join pg_namespace n on n.oid = extnamespace where extname = 'pg_stat_statements'),
 'rows', (select coalesce(json_agg(json_build_object(
  'pid', pid, 'db', datname, 'user', usename, 'app', application_name, 'addr', host(client_addr), 'state', state,
  'tx', (extract(epoch from clock_timestamp() - xact_start) * 1000)::bigint,
  'query', (extract(epoch from clock_timestamp() - query_start) * 1000)::bigint,
  'since', (extract(epoch from clock_timestamp() - state_change) * 1000)::bigint,
  'by', case when wait_event_type = 'Lock' and state = 'active' then pg_blocking_pids(pid) end,
  'waits', coalesce(wait_event_type = 'Lock' and state = 'active', false),
  'text', case when state <> 'idle' then query end)), '[]'::json) from a))`

type row struct {
	PID   int
	DB    string
	User  string
	App   string
	Addr  string
	State string
	Tx    int64
	Query int64
	Since int64
	By    []int
	Waits bool
	Text  string
}

// Activity is what a server does at one moment.
type Activity struct {
	Version int
	Max     int
	Size    int
	Super   bool
	Lib     string
	Ext     string
	Schema  string
	Rows    []row
}

// Read asks a server for its connections and what they run.
func Read(ctx context.Context, exec Exec, l Login) (Activity, error) {
	var a Activity
	err := l.ask(ctx, exec, activitySQL, &a)
	return a, err
}

// VersionName is 17 of 170004.
func (a Activity) VersionName() string { return strconv.Itoa(a.Version / 10000) }

const extension = "pg_stat_statements"

func libraries(setting string) []string {
	var out []string
	for part := range strings.SplitSeq(setting, ",") {
		if part = strings.Trim(strings.TrimSpace(part), `"'`); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func hasLibrary(setting string) bool {
	return slices.ContainsFunc(libraries(setting), func(l string) bool { return l == extension || strings.HasSuffix(l, "/"+extension) })
}

// Statistics tells whether the query statistics can be read: "on", "ready" (the server runs with the
// library, only the extension is missing: no restart is needed), or "off".
func (a Activity) Statistics() string {
	switch {
	case !hasLibrary(a.Lib):
		return "off"
	case a.Ext == "":
		return "ready"
	}
	return "on"
}

// Top is a query that took much time, over all the times it ran.
type Top struct {
	User     string  `json:"-"`
	Database string  `json:"-"`
	Query    string  `json:"query"`
	Calls    int64   `json:"calls"`
	Total    float64 `json:"total"` // milliseconds, as Mean
	Mean     float64 `json:"mean"`
	Service  string  `json:"service"` // whose it is, "" where that cannot be known
}

type TopList struct {
	Since string `json:"since"` // when the counting began, RFC 3339; "" where the server does not tell
	Rows  []Top  `json:"rows"`
}

const topRows = 50

// The library keeps a command such as "create role … password 'x'" as it was typed, so only these are read.
const readable = `^(\s|/\*([^*]|\*+[^*/])*\*+/|--[^\n]*\n)*(select|insert|update|delete|merge|with)\M`

func versionAtLeast(v string, major, minor int) bool {
	a, b, _ := strings.Cut(v, ".")
	x, _ := strconv.Atoi(a)
	y, _ := strconv.Atoi(b)
	return x > major || x == major && y >= minor
}

func literal(s string) string {
	return "E'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func topSQL(a Activity, only []Account) string {
	total, mean, since := "total_time", "mean_time", "null"
	if versionAtLeast(a.Ext, 1, 8) {
		total, mean = "total_exec_time", "mean_exec_time"
	}
	if versionAtLeast(a.Ext, 1, 9) {
		since = "(select to_char(stats_reset at time zone 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"') from " + a.Schema + ".pg_stat_statements_info)"
	}
	where := ""
	if only != nil {
		pairs := make([]string, 0, len(only))
		for _, o := range only {
			pairs = append(pairs, "("+literal(o.User)+", "+literal(o.Database)+")")
		}
		if len(pairs) == 0 {
			pairs = []string{"(null, null)"}
		}
		where = " and (rolname::text, datname::text) in (" + strings.Join(pairs, ", ") + ")"
	}
	return fmt.Sprintf(`select `+ours+` json_build_object('Since', %s, 'Rows', (select coalesce(json_agg(t), '[]'::json) from (
 select rolname as "User", datname as "Database", left(query, 4000) as "Query", calls as "Calls", %s as "Total", %s as "Mean"
 from %s.pg_stat_statements s join pg_roles r on r.oid = userid join pg_database d on d.oid = dbid
 where query ~* %s and query not like '%%%s%%'%s order by %s desc limit %d) t))`,
		since, total, mean, a.Schema, literal(readable), ours, where, total, topRows)
}

// ReadTop reads the queries that took the most time; only: those of these accounts (nil: of all).
func ReadTop(ctx context.Context, exec Exec, l Login, a Activity, only []Account) (TopList, error) {
	if a.Statistics() != "on" {
		return TopList{}, errors.New("the query statistics are off")
	}
	list := struct {
		Since string
		Rows  []struct {
			User, Database, Query string
			Calls                 int64
			Total, Mean           float64
		}
	}{}
	if err := l.ask(ctx, exec, topSQL(a, only), &list); err != nil {
		return TopList{}, err
	}
	out := TopList{Since: list.Since, Rows: []Top{}}
	for _, r := range list.Rows {
		// One the library had no room for is kept with its values.
		out.Rows = append(out.Rows, Top{User: r.User, Database: r.Database, Query: Mask(r.Query), Calls: r.Calls, Total: r.Total, Mean: r.Mean})
	}
	return out, nil
}

// ResetTop starts the counting again.
func ResetTop(ctx context.Context, exec Exec, l Login, a Activity) error {
	if a.Statistics() != "on" {
		return errors.New("the query statistics are off")
	}
	return l.change(ctx, exec, "select "+a.Schema+".pg_stat_statements_reset() is null")
}

func (l Login) change(ctx context.Context, exec Exec, sql ...string) error {
	out, err := l.run(ctx, exec, true, writeLimit, append(sql, "select 'rihtim: done'")...)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(out, "rihtim: done") {
		return refusal(out)
	}
	return nil
}
