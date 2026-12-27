package applog

import (
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// plain cleans what the test calls a secret, and tells the keys it was asked with.
type plain struct{}

func (plain) Text(s string) string { return strings.ReplaceAll(s, "gizli", "[secret]") }
func (p plain) Value(key, v string) string {
	if key == "service" {
		return "service-1"
	}
	return p.Text(v)
}

func open(t *testing.T) (dir string, read func() string) {
	t.Helper()
	dir = t.TempDir()
	if err := Open(dir, "app", plain{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(Close)
	return dir, func() string {
		b, err := os.ReadFile(filepath.Join(dir, "app.log"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func TestLineSaysWhatAndIsClean(t *testing.T) {
	_, read := open(t)
	For("docker").Warn("start\nfailed gizli", "service", "orders", "ms", 12, "err", errors.New("port 80 = taken\r\nby gizli"), "none", nil)
	For("run").Info("command", "cmd", []string{"docker", "a b"})
	slog.Info("from a part that knows no applog", "path", `C:\x y`)
	For("x").Debug("not written")
	lines := strings.Split(strings.TrimSpace(read()), "\n")
	want := []string{
		`WARN  docker: start failed [secret] service=service-1 ms=12`, "    err:", "    | port 80 = taken", "    | by [secret]",
		`INFO  run: command cmd="docker 'a b'"`, `INFO  app: from a part that knows no applog path="C:\x y"`}
	if len(lines) != len(want) {
		t.Fatalf("got %q", lines)
	}
	for i := range want {
		if !strings.HasSuffix(lines[i], want[i]) {
			t.Errorf("line %d: %q, want %q", i, lines[i], want[i])
		}
	}
	if _, err := time.Parse(TimeForm, lines[0][:len(TimeForm)]); err != nil {
		t.Error(err)
	}
}

func TestNothingWithoutOpen(t *testing.T) {
	Close()
	For("x").Error("nobody hears it")
	if got := Hide("host", "vekil") + Clean("vekil"); got != "??" {
		t.Errorf("a name is told without a cleaner: %q", got)
	}
	if Open(t.TempDir(), "app", nil) == nil {
		t.Error("a log without a cleaner was opened")
	}
}

// Docker away for an hour is a few lines, not thousands; how often it was is told.
func TestRepeatedErrorIsCounted(t *testing.T) {
	_, read := open(t)
	now := time.Now()
	current.Load().now = func() time.Time { return now }
	fail := func(ms int) { For("docker").Warn("no answer", "ms", ms, "err", "refused") }
	for i := range 200 {
		fail(i)
	}
	For("docker").Warn("no answer", "err", "another")
	if got := strings.Count(read(), "err=refused"); got != 1 {
		t.Errorf("%d lines, want 1", got)
	}
	now = now.Add(quiet + time.Second)
	fail(1)
	if !strings.Contains(read(), "err=refused again=199") {
		t.Errorf("how often it came is not told:\n%s", read())
	}
	for range 5 {
		fail(1)
	}
	Flush()
	if !strings.Contains(read(), "WARN  docker: no answer ms=0 err=refused missed=5\n") {
		t.Errorf("Flush leaves the count out:\n%s", read())
	}
}

// The same error with another port, time or duration in it is the same one; another service's is not.
func TestSameErrorWithOtherNumbers(t *testing.T) {
	_, read := open(t)
	l := For("docker")
	l.Warn("lost", "task", "t1", "err", "read tcp 127.0.0.1:50311->127.0.0.1:2375: timeout after 1.52s at 13:44:01.123")
	l.Warn("lost", "task", "t2", "err", "read tcp 127.0.0.1:50399->127.0.0.1:2375: timeout after 30s at 13:45:09.001")
	l.Warn("lost", "err", "port 5432 is taken")
	l.Warn("lost", "err", "port 6379 is taken")
	if got := strings.Count(read(), "WARN"); got != 3 {
		t.Errorf("%d lines, want 3:\n%s", got, read())
	}
}

func TestFloodIsCut(t *testing.T) {
	_, read := open(t)
	now := time.Now()
	current.Load().now = func() time.Time { return now }
	for i := range 5000 {
		For("x").Error("each one differs", "n", i)
	}
	if got := strings.Count(read(), "\n"); got != perMinute {
		t.Errorf("%d lines in a minute, want %d", got, perMinute)
	}
	now = now.Add(time.Minute)
	For("x").Info("after")
	if got := read(); !strings.Contains(got, "too many in a minute lines=4400") || !strings.HasSuffix(got, "x: after\n") {
		t.Errorf("the end: %q", got[len(got)-200:])
	}
}

// However much is written, the files stay within their size, and the newest lines are there.
func TestDiskStaysBounded(t *testing.T) {
	dir, read := open(t)
	now := time.Now()
	current.Load().now = func() time.Time { return now }
	long := strings.Repeat("word ", 1500)
	for i := range 3000 { // some 22 MB
		if i%500 == 0 {
			now = now.Add(time.Minute)
		}
		For("x").Info("line", "n", i, "text", long)
	}
	var total int64
	list, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, p := range list {
		st, _ := os.Stat(p)
		total += st.Size()
	}
	if len(list) != keepFiles || total > keepFiles*fileLimit {
		t.Errorf("%d files, %d bytes", len(list), total)
	}
	if !strings.Contains(read(), " n=2999 ") {
		t.Error("the last line is missing")
	}
	if got := Files(dir, "app"); len(got) != keepFiles || got[keepFiles-1] != filepath.Join(dir, "app.log") {
		t.Errorf("Files: %v", got)
	}
}

func TestTailCutsNoWord(t *testing.T) {
	if got := tail("hunter2hunter2 end", 10); got != "… end" {
		t.Errorf("%q", got)
	}
	if got := tail(strings.Repeat("x", 50), 10); strings.Contains(got, "x") {
		t.Errorf("%q", got)
	}
}

// A crash of a program without a console is told at its next start.
func TestCrashIsKept(t *testing.T) {
	if dir := os.Getenv("APPLOG_CRASH"); dir != "" {
		Began(dir, "app")
		CatchCrashes(dir, "app", plain{})
		go func() { panic("gizli broke") }()
		time.Sleep(time.Minute)
	}
	dir := t.TempDir()
	if got := CatchCrashes(dir, "app", plain{}); got != "" {
		t.Errorf("a crash before any run: %q", got)
	}
	for range keepCrashes + 2 {
		cmd := exec.Command(os.Args[0], "-test.run=TestCrashIsKept")
		cmd.Env = append(os.Environ(), "APPLOG_CRASH="+dir)
		if cmd.Run() == nil {
			t.Fatal("it did not crash")
		}
		old := filepath.Join(dir, "app-crash-20200101-00000"+strconv.Itoa(len(Crashes(dir, "app")))+".log")
		_ = os.WriteFile(old, []byte("x"), 0o600)
	}
	last := CatchCrashes(dir, "app", plain{})
	if r := Reason(last); !strings.HasPrefix(r, "panic: [secret] broke") || !strings.Contains(r, "applog_test.go") {
		t.Errorf("the reason: %q", r)
	}
	if n := len(Crashes(dir, "app")); n != keepCrashes {
		t.Errorf("%d crashes are kept", n)
	}
	if !Began(dir, "app") {
		t.Error("the run that crashed is not told as cut short")
	}
	Ended(dir, "app")
	if Began(dir, "app") {
		t.Error("a run that ended is told as cut short")
	}
}
