package snapshot

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/gzip"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// HelperImage is the image whose containers read and write the volumes. It must be on the engine.
const HelperImage = "alpine:3.22"

// An engine that says nothing for this long is stuck.
const patience = 30 * time.Minute

const (
	projectLabel = "com.docker.compose.project"
	volumeLabel  = "com.docker.compose.volume"
	// ownerLabel marks a helper container with the store it works for, so those a crash left behind
	// are found; copyLabel marks the volumes of a workspace made from a snapshot.
	ownerLabel = "rihtim.snapshot"
	copyLabel  = "rihtim.snapshot.copy"
)

// engine drives docker for one store. The commands go to the engine pinned in their context.
type engine struct{ owner string }

var volumeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]+$`)

func query(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	out, err := run.Output(ctx, "", "docker", args...)
	return strings.TrimSpace(out), err
}

func engineID(ctx context.Context) (string, error) {
	id, err := query(ctx, "info", "--format", "{{.ID}}")
	if err == nil && id == "" {
		err = errors.New("Docker does not tell which engine it is")
	}
	return id, err
}

// helpers are the names of the containers this process started for its own work.
var helpers sync.Map

func helperName() string {
	name := "rihtim-snapshot-" + strings.ToLower(rand.Text())
	helpers.Store(name, nil)
	return name
}

type tool struct {
	mounts []string // for --mount
	in     io.Reader
	out    io.Writer
	script string
}

func volumeAt(name, path string, writable bool) string {
	m := "type=volume,src=" + name + ",dst=" + path + ",volume-nocopy"
	if !writable {
		m += ",readonly"
	}
	return m
}

// run does a script in a container of its own. When its docker client fails or is killed the
// container could go on without it: it is gone before run returns.
func (e engine) run(ctx context.Context, t tool) error {
	name := helperName()
	args := []string{"run", "--rm", "--name", name, "--label", ownerLabel + "=" + e.owner, "--network=none", "--read-only", "--log-driver=none"}
	if t.in != nil {
		args = append(args, "-i")
	}
	for _, m := range t.mounts {
		args = append(args, "--mount", m)
	}
	cmd := run.Command(ctx, "docker", append(args, HelperImage, "sh", "-ec", t.script)...)
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = t.in, t.out, &stderr
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Run(); err != nil {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		} else if text := strings.TrimSpace(stderr.String()); text != "" {
			lines := strings.Split(text, "\n")
			err = fmt.Errorf("%w: %s", err, lines[len(lines)-1])
			if strings.Contains(text, "No space left on device") {
				err = errors.New(i18n.T("Docker's disk is full"))
			}
		}
		return errors.Join(err, discard(ctx, name))
	}
	return nil
}

func (e engine) read(ctx context.Context, t tool) (string, error) {
	var out bytes.Buffer
	t.out = &out
	err := e.run(ctx, t)
	return strings.TrimSpace(out.String()), err
}

func discard(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	for {
		_, _ = query(ctx, "rm", "-f", name)
		left, err := query(ctx, "ps", "-aq", "--filter", "name=^/"+name+"$")
		if err == nil && left == "" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the helper container %s may still be running", name)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// clear removes the helpers of a process that is gone. The store's lock is held: none is at work.
func (e engine) clear(ctx context.Context) error {
	ids, err := query(ctx, "ps", "-aq", "--filter", "label="+ownerLabel+"="+e.owner)
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(ids) {
		_, _ = query(ctx, "rm", "-f", id)
	}
	if ids, err = query(ctx, "ps", "-aq", "--filter", "label="+ownerLabel+"="+e.owner); err == nil && ids != "" {
		err = errors.New("a helper container of an earlier run cannot be removed")
	}
	return err
}

// --- what the project has --------------------------------------------------------------------------

// Outside is data the project uses that a snapshot does not hold: a folder of this machine, a volume
// of another project, an anonymous volume, a settings file outside the workspace.
type Outside struct {
	Service, Type, Source, Path string
	Writable                    bool
}

// RunningError: containers of the project run (Services), or one outside it (Other) uses Volume.
type RunningError struct {
	Services      []string
	Other, Volume string
}

func (e *RunningError) Error() string {
	if e.Other != "" {
		return i18n.F("The container %s uses the volume %s. Stop it first", e.Other, e.Volume)
	}
	return i18n.F("Stop the workspace's containers first. Running: %s", strings.Join(e.Services, ", "))
}

// project is what Docker has of a workspace's project, all of it at rest.
type project struct {
	volumes map[string]string // the name of each of its own local volumes, and its key in the compose file
	outside []Outside
	// mark differs once a container was started, made or removed, or a volume made anew.
	mark string
}

func (p project) names() []string {
	var out []string
	for n := range p.volumes {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

func within(root, dir string) bool {
	if runtime.GOOS == "windows" {
		root, dir = strings.ToLower(root), strings.ToLower(dir)
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(dir))
	return err == nil && filepath.IsLocal(rel)
}

type mount struct {
	Type, Name, Source, Destination string
	RW                              bool
}

type containerState struct {
	status, dir, service     string
	mounts                   []mount
	started, finished, image string
}

// readContainer reads what atRest asks docker inspect for. Docker lists a container's mounts in
// another order each time: they are sorted, so that the same container reads the same.
func readContainer(raw string) (c containerState, err error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	for _, v := range []any{&c.status, &c.dir, &c.service, &c.mounts, &c.started, &c.finished, &c.image} {
		if err = dec.Decode(v); err != nil {
			return c, err
		}
	}
	slices.SortFunc(c.mounts, func(a, b mount) int { return strings.Compare(a.Destination, b.Destination) })
	return c, nil
}

// atRest reads the project, and refuses while anything runs that can write to its volumes.
func atRest(ctx context.Context, c *config.Config) (project, error) {
	p := project{volumes: map[string]string{}}
	label := "label=" + projectLabel + "=" + c.Project
	ids, err := query(ctx, "ps", "-aq", "--no-trunc", "--filter", label)
	if err != nil {
		return p, err
	}
	own := strings.Fields(ids)
	slices.Sort(own)
	list, err := query(ctx, "volume", "ls", "-q", "--filter", label)
	if err != nil {
		return p, err
	}
	var mark strings.Builder
	names := strings.Fields(list)
	slices.Sort(names)
	for _, n := range names {
		raw, err := query(ctx, "volume", "inspect", "--format", `{{json .Driver}} {{json .Options}} {{json .CreatedAt}} {{json (index .Labels "`+volumeLabel+`")}}`, n)
		if err != nil {
			return p, err
		}
		var driver, created, key string
		var options map[string]string
		dec := json.NewDecoder(strings.NewReader(raw))
		if err = errors.Join(dec.Decode(&driver), dec.Decode(&options), dec.Decode(&created), dec.Decode(&key)); err != nil || !volumeName.MatchString(n) {
			return p, fmt.Errorf("the volume %s cannot be read: %w", n, err)
		}
		if driver != "local" || len(options) > 0 || key == "" {
			p.outside = append(p.outside, Outside{Type: "volume", Source: n, Writable: true})
			continue
		}
		p.volumes[n] = key
		fmt.Fprintln(&mark, n, raw)
	}
	var running []string
	for _, id := range own {
		raw, err := query(ctx, "inspect", "--format", `{{json .State.Status}} {{json (index .Config.Labels "com.docker.compose.project.working_dir")}} {{json (index .Config.Labels "com.docker.compose.service")}} {{json .Mounts}} {{json .State.StartedAt}} {{json .State.FinishedAt}} {{json .Image}}`, id)
		if err != nil {
			return p, err
		}
		ct, err := readContainer(raw)
		if err != nil {
			return p, err
		}
		fmt.Fprintf(&mark, "%s %+v\n", id, ct)
		status, dir, service := ct.status, ct.dir, ct.service
		if dir != "" && !within(c.Root, dir) {
			return p, errors.New(i18n.F("The Docker project %s also has containers of another folder: %s", c.Project, dir))
		}
		if status != "exited" && status != "created" && status != "dead" {
			running = append(running, service)
		}
		for _, m := range ct.mounts {
			// Nor Docker's socket and the files Rıhtım writes anew at each start.
			if p.volumes[m.Name] != "" || m.Type == "tmpfs" || strings.HasSuffix(m.Source, "/docker.sock") || within(filepath.Join(c.HomeDir(), state.Dir), m.Source) {
				continue
			}
			if m.Type == "volume" {
				m.Source = m.Name
			}
			p.outside = append(p.outside, Outside{service, m.Type, m.Source, m.Destination, m.RW})
		}
	}
	if len(running) > 0 {
		slices.Sort(running)
		return p, &RunningError{Services: slices.Compact(running)}
	}
	for _, n := range p.names() {
		users, err := query(ctx, "ps", "--no-trunc", "--filter", "volume="+n, "--format", "{{.ID}} {{.Names}}")
		if err != nil {
			return p, err
		}
		for line := range strings.Lines(users) {
			id, name, _ := strings.Cut(strings.TrimSpace(line), " ")
			if _, mine := helpers.Load(name); !mine && id != "" {
				return p, &RunningError{Other: name, Volume: n}
			}
		}
	}
	p.mark = mark.String()
	slices.SortFunc(p.outside, func(a, b Outside) int {
		return cmp.Or(strings.Compare(a.Service, b.Service), strings.Compare(a.Path, b.Path), strings.Compare(a.Source, b.Source))
	})
	p.outside = slices.Compact(p.outside)
	return p, nil
}

// --- reading and writing volumes -------------------------------------------------------------------

// The folder in a volume a restore works in: new is what comes, old what was there, moving and
// placing say how far the exchange is.
const stage = ".rihtim-restore"

const (
	stampScript = `set -o pipefail; cd /data; find . -mindepth 1 -name ` + stage + ` -prune -o -exec stat -c '%n|%i|%s|%Z|%z' {} + | sort | sha256sum`
	// What stays the same when a file is only moved out of its folder and back.
	restScript = `set -o pipefail; cd /data; { stat -c '%a|%u|%g' .; find . -mindepth 1 -name ` + stage + ` -prune -o -exec stat -c '%n|%i|%s|%y|%a|%u|%g' {} +; } | sort | sha256sum`
)

// stamp is the same as long as nothing was written to a volume: the kernel keeps the change times and
// no program can set them back.
func (e engine) stamp(ctx context.Context, volume string) (string, error) {
	return e.read(ctx, tool{mounts: []string{volumeAt(volume, "/data", false)}, script: stampScript})
}

func (e engine) rest(ctx context.Context, volume string) (string, error) {
	return e.read(ctx, tool{mounts: []string{volumeAt(volume, "/data", false)}, script: restScript})
}

// size is the room the volumes take.
func (e engine) size(ctx context.Context, volumes []string) (int64, error) {
	if len(volumes) == 0 {
		return 0, nil
	}
	var mounts []string
	for i, n := range volumes {
		mounts = append(mounts, volumeAt(n, "/v/"+strconv.Itoa(i), false))
	}
	out, err := e.read(ctx, tool{mounts: mounts, script: "du -sk /v | cut -f1"})
	if err != nil {
		return 0, err
	}
	kib, err := strconv.ParseInt(out, 10, 64)
	return kib << 10, err
}

// free is the room left on the engine's disk.
func (e engine) free(ctx context.Context) (int64, error) {
	out, err := e.read(ctx, tool{script: "df -Pk / | tail -1"})
	if err != nil {
		return 0, err
	}
	f := strings.Fields(out)
	if len(f) < 4 {
		return 0, errors.New("the free space of Docker's disk cannot be read")
	}
	kib, err := strconv.ParseInt(f[3], 10, 64)
	return kib << 10, err
}

// moving ends a stream that has stood still for too long, and counts what passed.
type moving struct {
	cancel context.CancelCauseFunc
	timer  *time.Timer
	count  func(int64)
}

func watchStream(ctx context.Context, count func(int64)) (context.Context, *moving) {
	ctx, cancel := context.WithCancelCause(ctx)
	m := &moving{cancel: cancel, count: count}
	m.timer = time.AfterFunc(patience, func() { cancel(errors.New("Docker has stopped answering")) })
	return ctx, m
}

func (m *moving) Write(p []byte) (int, error) {
	m.timer.Reset(patience)
	if m.count != nil {
		m.count(int64(len(p)))
	}
	return len(p), nil
}

func (m *moving) stop() {
	m.timer.Stop()
	m.cancel(nil)
}

// tree reads what a folder of a volume holds.
func (e engine) tree(ctx context.Context, volume, folder string, copyTo io.Writer, count func(int64)) (Tree, error) {
	ctx, m := watchStream(ctx, count)
	defer m.stop()
	pr, pw := io.Pipe()
	type result struct {
		Tree
		error
	}
	done := make(chan result, 1)
	go func() {
		in := io.TeeReader(bufio.NewReaderSize(pr, 1<<20), m)
		if copyTo != nil {
			in = io.TeeReader(in, copyTo)
		}
		t, err := readTree(in)
		pr.CloseWithError(cmp.Or(err, io.ErrClosedPipe))
		done <- result{t, err}
	}()
	err := e.run(ctx, tool{mounts: []string{volumeAt(volume, "/data", false)}, out: pw, script: "tar cf - -C '/data/" + folder + "' ."})
	pw.CloseWithError(cmp.Or(err, io.EOF))
	r := <-done
	// The reader's own error (a full disk) is why the container failed.
	if r.error != nil && err != nil && ctx.Err() == nil && !errors.Is(r.error, err) {
		return Tree{}, r.error
	}
	return r.Tree, cmp.Or(err, r.error)
}

// archive writes a volume to a new .tar.gz.
func (e engine) archive(ctx context.Context, volume, file string, count func(int64)) (Volume, error) {
	v := Volume{Name: volume}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return v, err
	}
	defer f.Close()
	hash := sha256.New()
	disk := &roomWriter{file: f}
	buf := bufio.NewWriterSize(io.MultiWriter(disk, hash), 1<<20)
	gz, err := gzip.NewWriterLevel(buf, gzip.BestSpeed)
	if err != nil {
		return v, err
	}
	if v.Tree, err = e.tree(ctx, volume, ".", gz, count); err != nil {
		return v, err
	}
	if err = cmp.Or(gz.Close(), buf.Flush(), f.Sync(), f.Close()); err != nil {
		return v, err
	}
	v.Packed, v.Sum = disk.n, fmt.Sprintf("%x", hash.Sum(nil))
	return v, nil
}

// unpack puts an archive into a folder of a volume, on its disk when it returns.
func (e engine) unpack(ctx context.Context, file, volume, script string, count func(int64)) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return err
	}
	defer gz.Close()
	ctx, m := watchStream(ctx, count)
	defer m.stop()
	return e.run(ctx, tool{mounts: []string{volumeAt(volume, "/data", true)}, in: io.TeeReader(gz, m), script: script})
}

const (
	// Unpacks beside the data in use, which is not touched.
	stageScript = `cd /data; rm -rf ` + stage + `; mkdir ` + stage + ` ` + stage + `/old ` + stage + `/new
trap 'rm -rf ` + stage + `' EXIT
chown "$(stat -c %u:%g .)" ` + stage + `/old; chmod "$(stat -c %a .)" ` + stage + `/old
tar xpf - -C ` + stage + `/new; sync
trap - EXIT`
	// Exchanges the two, by renames alone.
	swapScript = `cd /data; s=` + stage + `
own() { chown "$(stat -c %u:%g "$1")" .; chmod "$(stat -c %a "$1")" .; }
: >$s/moving; sync
for f in .[!.]* ..?* *; do [ -e "$f" ] || [ -L "$f" ] || continue; [ "$f" = $s ] || mv -- "$f" $s/old/; done
: >$s/placing; sync
for f in $s/new/.[!.]* $s/new/..?* $s/new/*; do [ -e "$f" ] || [ -L "$f" ] || continue; mv -- "$f" .; done
own $s/new; sync`
	// Undoes any part of the exchange. Stopped halfway, it can be run again.
	undoScript = `cd /data; s=` + stage + `
[ -e $s ] || exit 0
own() { chown "$(stat -c %u:%g "$1")" .; chmod "$(stat -c %a "$1")" .; }
if [ -e $s/placing ]; then
  for f in .[!.]* ..?* *; do [ -e "$f" ] || [ -L "$f" ] || continue; [ "$f" = $s ] || rm -rf -- "$f"; done
  sync; rm $s/placing; sync
fi
if [ -e $s/moving ]; then
  for f in $s/old/.[!.]* $s/old/..?* $s/old/*; do [ -e "$f" ] || [ -L "$f" ] || continue; mv -- "$f" .; done
  own $s/old; sync; rm $s/moving; sync
fi
rm -rf $s; sync`
	dropScript = `rm -rf /data/` + stage + `; sync`
	fillScript = `tar xpf - -C /data; sync`
)

func (e engine) script(ctx context.Context, volume, script string) error {
	return e.run(ctx, tool{mounts: []string{volumeAt(volume, "/data", true)}, script: script})
}

func volumeExists(ctx context.Context, name string) (bool, error) {
	out, err := query(ctx, "volume", "ls", "-q", "--filter", "name="+name)
	return slices.Contains(strings.Fields(out), name), err
}

// makeVolume makes a volume as docker compose does for the project.
func makeVolume(ctx context.Context, name, project, key string, labels ...string) error {
	args := []string{"volume", "create", "--label", projectLabel + "=" + project, "--label", volumeLabel + "=" + key}
	for _, l := range labels {
		args = append(args, "--label", l)
	}
	_, err := query(ctx, append(args, name)...)
	return err
}
