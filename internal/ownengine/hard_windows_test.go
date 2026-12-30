package ownengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// What goes wrong only with much data, a full disk, a computer that goes off or hours of nobody using
// it. Each takes long and most fill the disk, so only on GitHub's machine: ui-test with the category own-hard.

const hardAlpine = "mirror.gcr.io/library/alpine:3"

// updateFlag has this program do an update, a backup or a restore, for a test that ends it half way.
const updateFlag = "--test-update"

type updateTo struct {
	Version string
	File    File
	// A job instead, with the file at Path.
	Job, Path string
}

func updateChild(what string) error {
	var u updateTo
	if err := json.Unmarshal([]byte(what), &u); err != nil {
		return err
	}
	i := hardInstaller(os.Stderr, func(Setup) {})
	switch u.Job {
	case KindBackup:
		return i.Backup(context.Background(), u.Path)
	case KindRestore:
		return i.Restore(context.Background(), u.Path)
	case KindMove:
		return i.Move(context.Background(), u.Path)
	}
	DockerVersion, engineFile = u.Version, u.File
	return i.Update(context.Background())
}

func hardInstaller(log io.Writer, show func(Setup)) *Installer {
	home, _ := os.UserHomeDir()
	return &Installer{Dir: Dir(), Plugins: filepath.Join(home, ".docker", "cli-plugins"), Computer: NewComputer("t1"), Log: log, Show: show,
		Docker: func(ctx context.Context, in io.Reader, args ...string) (string, error) {
			c := exec.CommandContext(ctx, "docker", append([]string{"-H", Host}, args...)...)
			c.Stdin = in
			out, err := c.CombinedOutput()
			if err != nil {
				return string(out), fmt.Errorf("docker %v: %w: %s", args, err, out)
			}
			return string(out), nil
		}}
}

func static(v string, size int64, sum string) File {
	return File{Name: "docker-" + v + ".tgz", URL: "https://download.docker.com/linux/static/stable/x86_64/docker-" + v + ".tgz", Size: size, Sum: sum}
}

var docker28 = static("28.5.2", 81477327, "ea90cfd12e1eeb12aa1c971741adb8bd4ed88e2a574eaac13f5029a1dbc6300d")

// hard is an engine under test, with data whose every file is known.
type hard struct {
	*testing.T
	*Installer
	begun time.Time
}

func newHard(t *testing.T, version string, file File) *hard {
	t.Helper()
	if os.Getenv("RIHTIM_TEST_OWN_ENGINE") == "" {
		t.Skip("sets up a WSL distribution on this computer: RIHTIM_TEST_OWN_ENGINE=1")
	}
	last, was := DockerVersion, engineFile
	t.Cleanup(func() { DockerVersion, engineFile = last, was })
	appVersion(t, "t1")
	h := &hard{T: t, begun: time.Now()}
	step := ""
	h.Installer = hardInstaller(t.Output(), func(s Setup) {
		for _, x := range s.Steps {
			if x.State == "doing" && x.ID != step {
				step = x.ID
				h.note("step %s", step)
			}
		}
	})
	t.Cleanup(func() {
		if t.Failed() {
			for _, e := range History(30) {
				t.Logf("event %s %s %+v", e.At.Format(time.TimeOnly), e.Kind, e.Problem)
			}
			out, _ := runWSL(context.Background(), nil, "-d", Distro, "-u", "root", "-e", "sh", "-c", "grep -v level=info /var/log/dockerd.log | tail -n 20; cat /var/log/rihtim-agent.log; dmesg | grep -vE 'veth|docker0' | tail -n 25; df -h /; mount | grep ' / '")
			t.Log(out)
		}
		if err := Remove(context.Background()); err != nil {
			t.Error(err)
		}
	})
	DockerVersion, engineFile = version, file
	if err := h.Installer.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.note("Docker %s is set up", version)
	return h
}

func (h *hard) free() int64 {
	_, _, free, err := h.Computer.Check()
	if err != nil {
		h.Fatal(err)
	}
	return free
}

func (h *hard) note(format string, args ...any) {
	vhdx := int64(0)
	if st, err := os.Stat(filepath.Join(h.Computer.Disk(), diskFile)); err == nil {
		vhdx = st.Size()
	}
	h.Logf("%7.1f s  %s  [free %.1f GB, the engine's disk %.1f GB]", time.Since(h.begun).Seconds(), fmt.Sprintf(format, args...), float64(h.free())/(1<<30), float64(vhdx)/(1<<30))
}

func (h *hard) docker(limit time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	out, err := h.Docker(ctx, nil, args...)
	return strings.TrimSpace(out), err
}

func (h *hard) ok(args ...string) string {
	h.Helper()
	out, err := h.docker(20*time.Minute, args...)
	if err != nil {
		h.Fatal(err)
	}
	return out
}

// Names, owners, rights, links and sizes of every file, and what is in them.
// A folder's own size is how it grew, not what is in it.
const listing = `cd /data && { find . ! -type d -exec stat -c '%n %u:%g %a %h %s %F' {} + | sort; find . -type d -exec stat -c '%n %u:%g %a %h %F' {} + | sort; find . -type f -print0 | sort -z | xargs -0 -n 200 sha256sum; } >/list/now; cp -n /list/now /list/first; diff /list/first /list/now | head -20`

// fill makes a volume with gb of what does not compress and files small ones, and two containers.
func (h *hard) fill(gb, files int) {
	h.Helper()
	h.ok("run", "--rm", "-v", "hard-data:/data", hardAlpine, "sh", "-ec", fmt.Sprintf(`
		dd if=/dev/urandom of=/data/big bs=1M count=%d 2>/dev/null; dd if=/dev/zero of=/data/sparse bs=1M count=0 seek=5000 2>/dev/null
		mkdir /data/many; cd /data/many
		awk 'BEGIN{for(i=0;i<%d;i++){d=int(i/1000); if(i%%1000==0) system("mkdir " d); f=d "/" i; print "file " i >f; close(f)}}'
		ln 0/1 linked; ln -s /nowhere dangling; mkfifo pipe; chown -R 999:998 0; chmod 600 0/2; touch "müşteri dosyası"; sync`, gb<<10, files))
	h.ok("run", "-d", "--name", "hard-web", "--restart", "unless-stopped", hardAlpine, "sleep", "1000000")
	h.ok("run", "-d", "--name", "hard-plain", hardAlpine, "sleep", "1000000")
	h.ok("exec", "hard-plain", "sh", "-c", "echo mine >/written")
	h.data()
	h.note("%d GB and %d files are there", gb, files)
}

// data compares it with what it was the first time.
func (h *hard) data() {
	h.Helper()
	if got := h.ok("run", "--rm", "-v", "hard-data:/data", "-v", "hard-list:/list", hardAlpine, "sh", "-c", listing); got != "" {
		h.Errorf("the data is another: %s", got)
	}
}

// as is what has to be so after everything.
func (h *hard) as(version string) {
	h.Helper()
	if got := h.ok("version", "--format", "{{.Server.Version}}"); got != version {
		h.Errorf("Docker %s runs, want %s", got, version)
	}
	for _, c := range []string{"hard-web", "hard-plain"} {
		if got, err := h.docker(time.Minute, "inspect", "-f", "{{.State.Running}}", c); got != "true" {
			h.Errorf("%s runs: %s %v", c, got, err)
		}
	}
	if got, err := h.docker(time.Minute, "exec", "hard-plain", "cat", "/written"); got != "mine" {
		h.Errorf("what a container wrote: %q %v", got, err)
	}
	h.data()
	if v := VersionsHere(); v.Now != version || v.Unfinished {
		h.Errorf("%+v", v)
	}
	if list, _ := os.ReadDir(filepath.Join(h.Dir, "before")); len(list) != 0 {
		h.Error("a copy was left:", list)
	}
	h.note("as it was, with Docker %s", version)
}

// spoiled is a Docker 29 that takes the data away and does not start.
func (h *hard) spoiled() File {
	return brokenEngine(h.T, "29.99.0", "rm -rf /var/lib/docker/volumes /var/lib/docker/containers")
}

// Much data, a million-file kind of it too: gone back from a major version, then taken to it.
func TestHardBig(t *testing.T) {
	last, file := DockerVersion, engineFile
	h := newHard(t, "28.5.2", docker28)
	h.fill(20, 150000)
	DockerVersion, engineFile = "29.99.0", h.spoiled()
	err := h.Update(t.Context())
	h.note("the update that fails: %v", err)
	if err == nil {
		t.Fatal("it did not fail")
	}
	h.as("28.5.2")
	DockerVersion, engineFile = last, file
	if err := h.Update(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.as(last)
}

// fullDisk leaves only so much of the disk free, until what it returns is called.
func (h *hard) fullDisk(leave int64) (again func()) {
	h.Helper()
	path := filepath.Join(os.Getenv("LOCALAPPDATA"), "rihtim-test-filler")
	f, err := os.Create(path)
	if err != nil {
		h.Fatal(err)
	}
	if n := h.free() - leave; n > 0 {
		// Truncate takes the room on NTFS at once, without writing it. Something else may take some too.
		for ; n > 0 && f.Truncate(n) != nil; n = h.free() - leave - 8<<20 {
		}
	}
	f.Close()
	h.note("the disk is filled")
	return func() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			h.Error(err)
		}
		h.note("the disk has room again")
	}
}

func (h *hard) eventually(what string, limit time.Duration, is func() bool) {
	h.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(time.Second) {
		if is() {
			h.note("%s", what)
			return
		}
	}
	h.Errorf("not: %s; %+v", what, Now(context.Background()))
}

// when does something once a condition of an update under way holds.
func when(is func() bool, do func()) (did chan bool) {
	did = make(chan bool, 1)
	go func() {
		for end := time.Now().Add(20 * time.Minute); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if is() {
				do()
				did <- true
				return
			}
		}
		did <- false
	}()
	return did
}

func (h *hard) change() Change {
	if c := readMarker(h.marker()).Change; c != nil {
		return *c
	}
	return Change{}
}

func (h *hard) copying(mb int64) func() bool {
	return func() bool { st, err := os.Stat(h.part()); return err == nil && st.Size() > mb<<20 }
}

// The disk gets full while the data is copied, while the copy is put back, and while containers write.
func TestHardDisk(t *testing.T) {
	h := newHard(t, "28.5.2", docker28)
	h.fill(4, 5000)
	DockerVersion, engineFile = "29.99.0", h.spoiled()

	var room func()
	did := when(h.copying(500), func() { room = h.fullDisk(0) })
	err := h.Update(t.Context())
	h.note("full while the data was copied: %v", err)
	if err == nil || !<-did {
		t.Fatal("it did not get full in time")
	}
	if problemOf(err).Code != DiskFull {
		t.Errorf("%+v", problemOf(err))
	}
	room()
	h.eventually("the engine knows it", 20*time.Second, func() bool { return !Now(t.Context()).Full })
	h.as("28.5.2")

	did = when(func() bool { return h.change().Restoring }, func() { time.Sleep(3 * time.Second); room = h.fullDisk(0) })
	err = h.Update(t.Context())
	h.note("full while the copy was put back: %v", err)
	if err == nil || !<-did {
		t.Fatal("it did not get full in time")
	}
	room()
	if h.change().Restoring {
		err = h.Resume(t.Context())
		h.note("opened again: %v", err)
	}
	h.as("28.5.2")

	// Three times what there is room for: it is refused as on any disk, and nothing else is hurt.
	fills := []string{"run", "--rm", "-v", "hard-more:/more", hardAlpine, "sh", "-c", "dd if=/dev/urandom of=/more/x bs=1M count=8000 conv=fsync"}
	room = h.fullDisk(3 << 30)
	time.Sleep(5 * time.Second)
	// Databases are not root in their containers, and have the same room.
	h.ok("run", "--rm", "--user", "70", hardAlpine, "sh", "-c", "uname -r; df -h /tmp; dd if=/dev/urandom of=/tmp/x bs=1M count=500 conv=fsync")
	out, err := h.docker(5*time.Minute, fills...)
	h.note("a container wrote more than there is room for: %v", err)
	if err == nil || !strings.Contains(out, "No space left on device") {
		t.Errorf("%s", out)
	}
	if out, err := h.docker(time.Minute, "exec", "hard-plain", "cat", "/written"); err != nil {
		t.Error("another container:", out, err)
	}
	h.eventually("it is said", 20*time.Second, func() bool { st := Now(t.Context()); return st.Full && st.State == "running" })
	h.note("%s", h.ok("exec", "hard-plain", "df", "-h", "/"))
	// The engine is stopped and started on a full disk: how else would it be cleaned up.
	if err := errors.Join(Stop(t.Context()), Start(t.Context(), "t1")); err != nil {
		t.Error(err)
	}
	// Cleaning up in Docker is enough, though Windows has as little as before.
	h.ok("volume", "rm", "-f", "hard-more")
	h.eventually("there is room after a clean-up", 30*time.Second, func() bool {
		_, err := h.docker(time.Minute, "run", "--rm", hardAlpine, "sh", "-c", "dd if=/dev/urandom of=/x bs=1M count=800 conv=fsync")
		return err == nil
	})
	room()
	h.eventually("it is not full anymore", 20*time.Second, func() bool { return !Now(t.Context()).Full })

	// Another program takes the rest of it all at once.
	go func() { _, _ = h.docker(3*time.Minute, fills...) }()
	time.Sleep(6 * time.Second)
	room = h.fullDisk(0)
	h.eventually("the disk is lost, and it is said", 3*time.Minute, func() bool { st := Now(t.Context()); return st.Problem != nil && st.Problem.Code == DiskFull })
	h.note("%+v %+v", Now(t.Context()), Now(t.Context()).Problem)
	room()
	h.eventually("it comes back by itself", 3*time.Minute, func() bool { return Now(t.Context()).State == "running" })
	if _, err := h.docker(time.Minute, "start", "hard-plain"); err != nil {
		t.Error(err)
	}
	h.as("28.5.2")
}

// The computer goes off half way through an update: Rıhtım, the helper and WSL are ended at once. Then
// Windows starts the helper, and later somebody opens Rıhtım.
func TestHardCut(t *testing.T) {
	last, file := DockerVersion, engineFile
	h := newHard(t, "28.5.2", docker28)
	h.fill(3, 5000)
	bad := h.spoiled()
	for _, c := range []struct {
		what string
		to   updateTo
		at   func() bool
		runs string // what does after it
	}{
		{"while the data was copied", updateTo{Version: "29.99.0", File: bad}, h.copying(300), "28.5.2"},
		{"when it was just turned over", updateTo{Version: "29.99.0", File: bad}, func() bool { return !h.change().Switched.IsZero() }, "28.5.2"},
		{"while the copy was put back", updateTo{Version: "29.99.0", File: bad}, func() bool {
			if !h.change().Restoring {
				return false
			}
			time.Sleep(4 * time.Second)
			return true
		}, "28.5.2"},
		{"between the note and the deed", updateTo{Version: last, File: file}, func() bool { return !h.change().Switched.IsZero() }, ""},
		{"when the new one had just started", updateTo{Version: last, File: file}, func() bool {
			at := h.change().Switched
			e := h.events().Last(1)
			return !at.IsZero() && len(e) == 1 && e[0].Kind == "started" && e[0].At.After(at)
		}, last},
	} {
		h.cut(c.what, c.to, c.at)
		DockerVersion, engineFile = c.to.Version, c.to.File
		err := h.Resume(t.Context())
		h.note("Rıhtım is opened: %v", err)
		if c.runs == "" { // either is right, if it is what is said
			c.runs = VersionsHere().Now
		}
		h.as(c.runs)
		if c.runs == last {
			break
		}
	}
}

// cut has a program of its own do u, and the computer go off and on when at holds.
func (h *hard) cut(what string, u updateTo, at func() bool) {
	h.Helper()
	text, _ := json.Marshal(u)
	child := exec.Command(os.Args[0], updateFlag, string(text))
	child.Stdout, child.Stderr = h.Output(), h.Output()
	did := when(at, func() {
		_ = child.Process.Kill()
		if p, err := os.FindProcess(Now(context.Background()).PID); err == nil {
			_ = p.Kill()
		}
		if out, err := runWSL(context.Background(), nil, "--shutdown"); err != nil {
			h.Error(out, err)
		}
	})
	if err := child.Start(); err != nil {
		h.Fatal(err)
	}
	_ = child.Wait()
	if !<-did {
		h.Fatal("it was over before it could be cut short:", what)
	}
	h.note("cut short %s: %+v %+v", what, h.change(), readMarker(h.marker()).Job)
	if !VersionsHere().Unfinished {
		h.Errorf("it is not known to be unfinished: %+v", VersionsHere())
	}
	if err := Launch(h.Context(), "t1"); err != nil { // as Windows does when somebody signs in
		h.Fatal(err)
	}
	time.Sleep(15 * time.Second)
	h.note("the computer is on: %+v", Now(h.Context()))
}

// Nobody uses it for hours, with containers and without: it is there afterwards, at once, and did not
// stand still.
func TestHardIdle(t *testing.T) {
	h := newHard(t, DockerVersion, engineFile)
	idle, err := time.ParseDuration(os.Getenv("RIHTIM_TEST_IDLE"))
	if err != nil {
		idle = 30 * time.Second
	}
	h.ok("run", "-d", "--name", "clock", "-p", "18091:80", "-v", "clock:/data", "mirror.gcr.io/library/nginx:alpine")
	h.ok("exec", "-d", "clock", "sh", "-c", "while :; do date +%s >>/data/t; sleep 10; done")
	started := h.ok("inspect", "-f", "{{.State.StartedAt}}", "clock")
	size := func() int32 {
		p, err := process.NewProcess(int32(Now(context.Background()).PID))
		if err != nil {
			return 0
		}
		n, _ := p.NumFDs() // on Windows: its handles
		return n
	}
	handles, events := size(), len(History(200))
	time.Sleep(idle)
	at := time.Now()
	r, err := http.Get("http://127.0.0.1:18091/")
	if err != nil {
		t.Error("the port:", err)
	} else {
		r.Body.Close()
	}
	if got := h.ok("inspect", "-f", "{{.State.StartedAt}}", "clock"); got != started {
		t.Errorf("the container was started again: %s, was %s", got, started)
	}
	h.note("answered in %s; the helper's handles: %d, were %d", time.Since(at).Round(time.Millisecond), size(), handles)
	gap := h.ok("exec", "clock", "awk", "NR>1&&$1-p>m{m=$1-p}{p=$1}END{print m}", "/data/t")
	now := h.ok("exec", "clock", "date", "+%s")
	h.note("the longest between two writes that are 10 s apart: %s s; its clock %s, Windows' %d", gap, now, time.Now().Unix())
	var longest, clock int64
	fmt.Sscan(gap, &longest)
	fmt.Sscan(now, &clock)
	if longest > 30 {
		t.Errorf("it stood still for %d s", longest)
	}
	if d := time.Now().Unix() - clock; d > 5 || d < -5 {
		t.Errorf("its clock is %d s off", d)
	}
	h.ok("rm", "-f", "clock")
	time.Sleep(idle)
	at = time.Now()
	h.ok("run", "--rm", hardAlpine, "true")
	h.note("without a container: ran one in %s", time.Since(at).Round(time.Millisecond))
	if all := History(200); len(all) != events {
		t.Errorf("something happened meanwhile: %+v", all[:len(all)-events])
	}
}
