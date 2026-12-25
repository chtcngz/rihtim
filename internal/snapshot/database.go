package snapshot

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// Backups of a running database, made by its own tools (pg_dump, redis-cli --rdb) while it goes on
// working. They are no snapshots: they hold the database's content alone, and nothing here puts them
// back. RestoreCommands are for the developer to run, and load one beside the data in use.

const databasesDir = "databases"

// Database is a running database, and how to reach it from inside its container.
type Database struct {
	Kind      string // "postgres" or "redis"
	Container string // its id
	Name      string // the container's name
	Service   string
	Image     string
	Port      string
	User      string
	Password  string
	Database  string // PostgreSQL: the one to connect to first
}

// Backup is what a database held at one moment; with several databases in a PostgreSQL, each at its
// own.
type Backup struct {
	ID        string `json:",omitempty"`
	Version   int
	Created   time.Time
	Project   string
	Service   string
	Container string
	Image     string
	Kind      string
	User      string `json:",omitempty"`
	Files     []BackupFile
	// Broken: its description does not read, or a file of it is gone or cut. ListBackups only.
	Broken bool `json:",omitempty"`
	// Restore are RestoreCommands. ListBackups only.
	Restore []string `json:",omitempty"`
}

// BackupFile is one database's file, with its SHA-256.
type BackupFile struct {
	Name     string
	Database string `json:",omitempty"`
	Bytes    int64
	Sum      string
}

var (
	backupID   = regexp.MustCompile(`^\d{8}-\d{6}\.\d{3}-[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	backupFile = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	notInFile  = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)
)

// inContainer runs a command that ends when its standard input does: docker does not stop what it
// started in a container when its client is cancelled or killed, and a pg_dump left behind would keep
// its transaction and locks open. The settings a client would take from the container's environment
// instead of ours are taken away.
//
// It waits for all it started. One that outlived it would become a child of the container's first process,
// and a PostgreSQL that is it takes the end of a child it does not know for a crash: it ends every
// connection and recovers.
const inContainer = `unset PGHOST PGHOSTADDR PGSERVICE PGSERVICEFILE PGOPTIONS
exec 3<&0
"$@" </dev/null & p=$!
{ read -r _ <&3; kill $p; } >/dev/null 2>&1 & w=$!
wait $p; r=$?
kill $w 2>/dev/null; wait $w 2>/dev/null
exit $r`

// redisClient is redis-cli under the name the image has it by.
const redisClient = `for c in redis-cli valkey-cli keydb-cli; do command -v $c >/dev/null && exec $c "$@"; done
echo "redis-cli: not found" >&2; exit 127`

// do runs a command in the database's container, with in as its input where given. database is the
// PostgreSQL database it works on.
func (d Database) do(ctx context.Context, database string, in io.Reader, out io.Writer, command ...string) error {
	var env []string
	switch d.Kind {
	case "postgres":
		// The name is not given as an argument: one with a "=" would be read as connection settings.
		env = []string{"PGUSER=" + d.User, "PGPASSWORD=" + d.Password, "PGPORT=" + d.Port, "PGDATABASE=" + database,
			"PGCONNECT_TIMEOUT=10", "PGAPPNAME=rihtim backup"}
	case "redis":
		if d.Password != "" {
			env = []string{"REDISCLI_AUTH=" + d.Password}
		}
	}
	args := []string{"exec", "-i"}
	for _, kv := range env {
		// By name alone: a command line can be read by other programs.
		name, _, _ := strings.Cut(kv, "=")
		args = append(args, "-e", name)
	}
	args = append(args, d.Container)
	if in == nil {
		args = append(args, "sh", "-c", inContainer, "sh")
	}
	cmd := run.Command(ctx, "docker", append(args, command...)...)
	cmd.Env = append(run.DockerEnvOf(ctx), env...)
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, &stderr
	cmd.WaitDelay = 10 * time.Second
	if in == nil {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return err
		}
		cmd.Cancel = stdin.Close
	}
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	text := strings.TrimSpace(stderr.String())
	var exit *exec.ExitError
	if errors.As(err, &exit) && (exit.ExitCode() == 127 || exit.ExitCode() == 126) {
		return errors.New(i18n.F("The container %s has no tool to back its database up with: %s", d.Name, lastLine(text)))
	}
	if text != "" {
		err = errors.New(lastLine(text))
	}
	return err
}

func lastLine(text string) string { return text[strings.LastIndex(text, "\n")+1:] }

// BackUp saves a running database of the project, and checks what it saved. The database is not
// stopped; it is read whole, as any backup does.
func (s Store) BackUp(ctx context.Context, c *config.Config, d Database, progress Progress) (b Backup, err error) {
	if c.IsVariant() {
		return b, errVariant()
	}
	release, err := s.lock()
	if err != nil {
		return b, err
	}
	defer release()
	if err = Pending(c.HomeDir()); err != nil {
		return b, err
	}
	ctx = run.PinDocker(ctx)
	s.tidy(ctx)
	tmp, err := os.MkdirTemp(s.Base, ".pending-")
	if err != nil {
		return b, err
	}
	defer os.RemoveAll(tmp)
	b = Backup{Version: version, Created: time.Now().UTC().Truncate(time.Millisecond), Project: c.Project, Service: d.Service,
		Container: d.Name, Image: d.Image, Kind: d.Kind, User: d.User}
	switch d.Kind {
	case "postgres":
		b.Files, err = d.dumpPostgres(ctx, tmp, progress)
	case "redis":
		b.Files, err = d.dumpRedis(ctx, tmp, progress)
	default:
		err = errors.New("neither PostgreSQL nor Redis")
	}
	if err != nil {
		return b, err
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return b, err
	}
	if err = place(filepath.Join(tmp, manifestName), 0o600, func(w io.Writer) error { _, err := w.Write(data); return err }); err != nil {
		return b, err
	}
	if err = ctx.Err(); err != nil {
		return b, err
	}
	b.ID = b.Created.Format("20060102-150405.000") + "-" + cmp.Or(strings.Trim(notInFile.ReplaceAllString(d.Service, "_"), "_-"), d.Kind)
	if err = os.MkdirAll(filepath.Join(s.Base, databasesDir), 0o700); err != nil {
		return b, err
	}
	if err = os.Rename(tmp, s.BackupFolder(b.ID)); err != nil {
		return b, err
	}
	return b, syncDir(filepath.Join(s.Base, databasesDir))
}

// label is what the progress calls a database.
func (d Database) label(database string) string {
	if database == "" {
		return d.Service
	}
	return d.Service + " / " + database
}

// save writes what write gives to a new file, and has it on the disk. Everybody may read the file, as
// the user the database runs as in its container has to after a docker cp; its folder is private.
func save(path string, write func(io.Writer) error) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	return errors.Join(write(&roomWriter{file: f}), f.Sync(), f.Close())
}

const postgresDatabases = `SELECT coalesce(json_agg(datname::text ORDER BY datname), '[]') FROM pg_database
WHERE datallowconn AND NOT datistemplate AND has_database_privilege(oid, 'CONNECT')`

// dumpPostgres saves each database with pg_dump, then has pg_restore read each file through.
func (d Database) dumpPostgres(ctx context.Context, dir string, progress Progress) ([]BackupFile, error) {
	var out bytes.Buffer
	if err := d.do(ctx, d.Database, nil, &out, "psql", "-XAtqw", "-c", postgresDatabases); err != nil {
		return nil, err
	}
	var names []string
	if err := json.Unmarshal(out.Bytes(), &names); err != nil {
		return nil, fmt.Errorf("the list of databases: %w", err)
	}
	if len(names) == 0 {
		return nil, errors.New(i18n.F("%s lets this user into none of its databases", d.Name))
	}
	var files []BackupFile
	for i, name := range names {
		f := BackupFile{Name: strings.TrimRight(fmt.Sprintf("%d-%s", i+1, notInFile.ReplaceAllString(name, "_")), "-") + ".dump", Database: name}
		path, sum := filepath.Join(dir, f.Name), sha256.New()
		err := save(path, func(w io.Writer) error {
			ctx, m := watchStream(ctx, progress.at("dump", d.label(name), 0))
			defer m.stop()
			// It gives way to the database for the processor, and does not wait for long behind an ALTER TABLE.
			return d.do(ctx, name, nil, io.MultiWriter(w, sum, m), "nice", "-n", "19", "pg_dump", "-w", "-Fc", "-Z1", "--lock-wait-timeout=30s")
		})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		f.Sum = fmt.Sprintf("%x", sum.Sum(nil))
		if f.Bytes, err = d.readBack(ctx, path, f, progress); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		files = append(files, f)
	}
	return files, nil
}

// readBack has pg_restore read a dump to its end, without a database, and gives its size.
func (d Database) readBack(ctx context.Context, path string, f BackupFile, progress Progress) (int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	ctx, m := watchStream(ctx, progress.at("verify", d.label(f.Database), info.Size()))
	defer m.stop()
	sum := sha256.New()
	in := io.TeeReader(file, io.MultiWriter(sum, m))
	if err = d.do(ctx, "", in, io.Discard, "nice", "-n", "19", "pg_restore", "--exit-on-error", "-f", "/dev/null"); err != nil {
		return 0, err
	}
	// What pg_restore had no need of.
	if _, err = io.Copy(io.Discard, in); err != nil {
		return 0, err
	}
	if fmt.Sprintf("%x", sum.Sum(nil)) != f.Sum {
		return 0, errors.New(i18n.T("The file does not read back as it was written"))
	}
	return info.Size(), nil
}

// dumpRedis saves what the server sends a new replica: its content as an RDB file.
func (d Database) dumpRedis(ctx context.Context, dir string, progress Progress) ([]BackupFile, error) {
	command := []string{"sh", "-c", redisClient, "sh", "-h", "127.0.0.1", "-p", d.Port}
	if d.User != "" {
		command = append(command, "--user", d.User)
	}
	path, check := filepath.Join(dir, "dump.rdb"), rdbCheck{}
	err := save(path, func(w io.Writer) error {
		ctx, m := watchStream(ctx, progress.at("dump", d.label(""), 0))
		defer m.stop()
		return d.do(ctx, "", nil, io.MultiWriter(w, &check, m), append(command, "--rdb", "-")...)
	})
	if err != nil {
		return nil, err
	}
	size, ok := check.end()
	if !ok {
		return nil, errors.New(i18n.F("What %s sent is not a whole RDB file", d.Name))
	}
	if err = os.Truncate(path, size); err != nil {
		return nil, err
	}
	sum, err := hashFile(path)
	return []BackupFile{{Name: "dump.rdb", Bytes: size, Sum: sum}}, err
}

// rdbCheck tells whether what is written to it is an RDB file, whole and as the server made it: the
// file ends with its own checksum, a CRC-64 that brings that of the whole file to zero. A server that
// streams it puts a mark of 40 bytes after it, which redis-cli passes on.
type rdbCheck struct {
	n    int64
	crc  uint64 // of all but tail
	head []byte
	tail []byte // the last bytes, at most rdbTail
}

const (
	rdbMark = 40
	rdbTail = rdbMark + 9 // the end code and the checksum before it
)

var rdbTable = crc64.MakeTable(0x95ac9329ac4bc9b5)

// The package's CRC starts from and ends with all ones, Redis' with zeros.
func rdbCRC(crc uint64, p []byte) uint64 { return ^crc64.Update(^crc, rdbTable, p) }

func (r *rdbCheck) Write(p []byte) (int, error) {
	r.n += int64(len(p))
	if len(r.head) < 5 {
		r.head = append(r.head, p[:min(len(p), 5-len(r.head))]...)
	}
	// The tail is short: only it and as much of p are copied.
	if over := len(r.tail) + len(p) - rdbTail; over > 0 {
		old := min(over, len(r.tail))
		r.crc = rdbCRC(r.crc, r.tail[:old])
		r.tail = append(r.tail[:0], r.tail[old:]...)
		r.crc = rdbCRC(r.crc, p[:over-old])
		r.tail = append(r.tail, p[over-old:]...)
	} else {
		r.tail = append(r.tail, p...)
	}
	return len(p), nil
}

// end is the size of the file, without the mark.
func (r *rdbCheck) end() (size int64, ok bool) {
	if h := string(r.head); h != "REDIS" && h != "VALKE" {
		return 0, false
	}
	// "rdbchecksum no" writes a zero in its place.
	none := []byte{0xff, 0, 0, 0, 0, 0, 0, 0, 0}
	for _, mark := range []int{0, rdbMark} {
		if len(r.tail) < mark+9 {
			break
		}
		file := r.tail[:len(r.tail)-mark]
		if file[len(file)-9] == 0xff && (rdbCRC(r.crc, file) == 0 || bytes.HasSuffix(file, none)) {
			return r.n - int64(mark), true
		}
	}
	return 0, false
}

// --- what is there -----------------------------------------------------------------------------------

// BackupFolder is where a backup's files are.
func (s Store) BackupFolder(id string) string { return filepath.Join(s.Base, databasesDir, id) }

// Backup reads a backup's description, and looks that its files are there.
func (s Store) Backup(id string) (Backup, error) {
	var b Backup
	if !backupID.MatchString(id) {
		return b, errors.New("invalid backup")
	}
	data, err := os.ReadFile(filepath.Join(s.BackupFolder(id), manifestName))
	if err != nil {
		return b, err
	}
	damaged := errors.New(i18n.T("The backup is damaged"))
	if json.Unmarshal(data, &b) != nil || b.Version != version || len(b.Files) == 0 {
		return Backup{}, damaged
	}
	for _, f := range b.Files {
		if !backupFile.MatchString(f.Name) {
			return Backup{}, damaged
		}
		if info, err := os.Stat(filepath.Join(s.BackupFolder(id), f.Name)); err != nil || info.Size() != f.Bytes {
			return Backup{}, damaged
		}
	}
	b.ID = id
	return b, nil
}

// ListBackups gives the backups of databases, the latest first.
func (s Store) ListBackups() ([]Backup, error) {
	list := []Backup{}
	entries, err := os.ReadDir(filepath.Join(s.Base, databasesDir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range slices.Backward(entries) {
		if !e.IsDir() || !backupID.MatchString(e.Name()) {
			continue
		}
		b, err := s.Backup(e.Name())
		if err != nil {
			b = Backup{ID: e.Name(), Broken: true}
		} else {
			b.Restore = b.RestoreCommands(s.BackupFolder(b.ID))
		}
		list = append(list, b)
	}
	return list, nil
}

func (s Store) DeleteBackup(id string) error {
	if !backupID.MatchString(id) {
		return errors.New("invalid backup")
	}
	// Its description first: a half deleted one is not listed as whole.
	if err := os.Remove(filepath.Join(s.BackupFolder(id), manifestName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(s.BackupFolder(id))
}

var plainWord = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_./:@-]*$`)

// RestoreCommands load a backup, whose files are in dir, beside the data in use: a PostgreSQL's into
// new databases of the same server, a Redis' into a container of its own. They are the same in every
// shell, cmd and PowerShell too. A name that would need quoting is left for the developer to fill in.
func (b Backup) RestoreCommands(dir string) []string {
	word := func(s, instead string) string {
		if plainWord.MatchString(s) {
			return s
		}
		return instead
	}
	container := word(b.Container, "CONTAINER")
	var out []string
	add := func(s ...string) { out = append(out, strings.Join(s, " ")) }
	switch b.Kind {
	case "postgres":
		user := word(b.User, "USER")
		for _, f := range b.Files {
			database := strings.Trim(notInFile.ReplaceAllString(f.Database, "_"), "_-") + "_restored"
			add("docker cp", `"`+filepath.Join(dir, f.Name)+`"`, container+":/tmp/"+f.Name)
			add("docker exec -i", container, "createdb -U", user, "-T template0", database)
			add("docker exec -i", container, "pg_restore -U", user, "--exit-on-error -d", database, "/tmp/"+f.Name)
		}
	case "redis":
		name := container + "-restored"
		add("docker create --name", name, word(b.Image, "IMAGE"))
		add("docker cp", `"`+filepath.Join(dir, "dump.rdb")+`"`, name+":/data/dump.rdb")
		add("docker start", name)
	}
	return out
}
