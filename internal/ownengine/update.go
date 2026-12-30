package ownengine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
)

// A newer Docker comes with a newer Rıhtım, and takes the place of the one before only when the person
// says so. Its files are put beside the old ones and looked at while the old engine still runs; then
// the engine is stopped, a link is turned over and the new one is tried. Where it does not run, or a
// container that ran does not start on it, the link is turned back. Between two major versions the
// data may change its form, so all of it is copied first and that copy is what is gone back to.

// The steps of an update beside StepComputer, StepDownload and StepTry.
const (
	StepPlace  = "place"  // the new files beside the old ones, and whether they take daemon.json
	StepKeep   = "keep"   // the copy of the data, before a major version
	StepSwitch = "switch" // stopped, turned over, started
	StepAgain  = "again"  // the containers that ran
	StepBack   = "back"   // something failed: the version before is back
)

// Kinds of a Setup that is not the first one.
const (
	KindUpdate = "update"
	KindBack   = "back"
)

const (
	// firstDocker is the version of an engine set up before its version was written down.
	firstDocker = "29.10.2"
	// updateFree is what an update needs on the disk beside a copy of the data.
	updateFree = 2 << 30
)

// Change is a change of the version under way; it is on disk so that one that was cut short is finished.
type Change struct {
	From string `json:"from"`
	To   string `json:"to"`
	// When the link was turned over; before that the old engine is what runs.
	Switched time.Time `json:"switched,omitzero"`
	// The data was copied first: what is gone back to. A copy without this is of another time.
	Copied bool `json:"copied,omitempty"`
	// The copy is being put back: what is there is neither the one nor the other.
	Restoring bool `json:"restoring,omitempty"`
	// The containers that ran.
	Containers []string `json:"containers,omitempty"`
}

// Refusal is a version that was gone back from.
type Refusal struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	// Why; nil when the person went back.
	Problem *Problem `json:"problem,omitempty"`
}

// Versions is what there is to say of the engine's version.
type Versions struct {
	Now string `json:"now"`
	// A newer one this Rıhtım has; "" when there is none.
	To string `json:"to,omitempty"`
	// Its data is copied first, which takes time and room.
	Major bool `json:"major,omitempty"`
	// The one before, which can be gone back to.
	Back string `json:"back,omitempty"`
	// To was tried already, and gone back from.
	Refused *Refusal `json:"refused,omitempty"`
	// Docker released a newer one than this Rıhtım has: it comes with a newer Rıhtım.
	Out string `json:"out,omitempty"`
	// An update, or the Job of this kind, was cut short: it is to be finished.
	Unfinished bool   `json:"unfinished,omitempty"`
	Job        string `json:"job,omitempty"`
}

func (m marker) version() string {
	if m.Docker == "" {
		return firstDocker
	}
	return m.Docker
}

// VersionsHere tells them of the engine on this computer.
func VersionsHere() Versions { return versionsIn(Dir()) }

func versionsIn(dir string) Versions {
	m := readMarker(filepath.Join(dir, "setup.json"))
	v := Versions{Now: m.version(), Back: m.Before, Unfinished: m.Change != nil || m.Job != nil, Out: readNews(dir).out()}
	if m.Job != nil {
		v.Job = m.Job.Kind
	}
	if older(v.Now, DockerVersion) {
		v.To, v.Major = DockerVersion, major(v.Now) != major(DockerVersion)
		if m.Refused != nil && m.Refused.Version == v.To {
			v.Refused = m.Refused
		}
	}
	return v
}

func major(v string) string { m, _, _ := strings.Cut(v, "."); return m }

// kept is the copy of Docker's data; it has this name only when it is whole.
// It is beside the disk: whoever moved that did so because the other drive has little room.
func (i *Installer) kept() string {
	return filepath.Join(filepath.Dir(i.Computer.Disk()), "before", "docker.tar")
}
func (i *Installer) part() string { return i.kept() + ".part" }

type step struct {
	id string
	do func(context.Context, *Step) error
}

// steps does them one after the other and shows how far they are.
func (i *Installer) steps(ctx context.Context, list []step) error {
	first := len(i.setup.Steps)
	for _, s := range list {
		i.setup.Steps = append(i.setup.Steps, Step{ID: s.id, State: "todo"})
	}
	for n, s := range list {
		x := &i.setup.Steps[first+n]
		x.State = "doing"
		i.show()
		_ = i.Computer.Ask(ctx, http.MethodPost, "/stay", nil) // where it runs already
		if err := s.do(ctx, x); err != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			x.State = "failed"
			i.show()
			return err
		}
		x.State = "done"
		i.show()
	}
	return nil
}

func problemOf(err error) *Problem {
	var p *Problem
	if errors.As(err, &p) {
		return p
	}
	return diagnose(err.Error(), nil)
}

func (i *Installer) failed(err error) error {
	p := problemOf(err)
	i.setup.Problem = p
	i.show()
	return p
}

// Update takes the engine to this Rıhtım's Docker. What it returns is told after the engine before is
// back, if it came that far.
func (i *Installer) Update(ctx context.Context) error {
	v := versionsIn(i.Dir)
	if v.Unfinished {
		return i.Resume(ctx)
	}
	if v.To == "" {
		return errors.New("Rıhtım's Docker engine is up to date")
	}
	i.setup = Setup{Kind: KindUpdate, To: v.To}
	room := step{StepComputer, func(ctx context.Context, _ *Step) error { return i.room(ctx, v.Major) }}
	list := []step{room, {StepDownload, func(ctx context.Context, s *Step) error { return i.bring(ctx, s, i.newer()) }}}
	if i.Package != "" { // first: the copy of the data may need a program that is in it
		list = []step{i.fromPackage(func(context.Context) []File { return i.newer() }), room}
	}
	if err := i.steps(ctx, append(list, []step{
		{StepPlace, func(ctx context.Context, _ *Step) error { return i.place(ctx, v.To) }},
	}...)); err != nil {
		return i.failed(err)
	}
	return i.change(ctx, v.Now, v.To, v.Major)
}

// Back takes the engine to the version before, whose files are still there.
func (i *Installer) Back(ctx context.Context) error {
	v := versionsIn(i.Dir)
	if v.Unfinished {
		return i.Resume(ctx)
	}
	if v.Back == "" {
		return errors.New("there is no earlier version of Rıhtım's Docker engine to go back to")
	}
	i.setup = Setup{Kind: KindBack, To: v.Back}
	return i.change(ctx, v.Now, v.Back, false)
}

// newer are the files of an update. The docker command and its plugins are replaced only where they are
// Rıhtım's own.
func (i *Installer) newer() []File {
	list := []File{rootFile, engineFile}
	if i.Computer.Command() == "" {
		list = append(list, cliFile)
	}
	for _, f := range []File{composeFile, buildxFile} {
		if i.ours(f) {
			list = append(list, f)
		}
	}
	return list
}

// earlier are the sums of the plugins earlier versions of Rıhtım put there.
var earlier = map[string][]string{}

func (i *Installer) ours(f File) bool {
	sum, err := sumOf(filepath.Join(i.Plugins, f.Name))
	return err == nil && slices.Contains(earlier[f.Name], sum)
}

func (i *Installer) room(ctx context.Context, major bool) error {
	if !i.runs(ctx) {
		return errors.New("Rıhtım's Docker engine has to run to be updated: start it first")
	}
	_, _, free, err := i.Computer.Check()
	if err != nil {
		return err
	}
	needs := int64(updateFree)
	if major {
		if err := i.measure(ctx); err != nil {
			return err
		}
		needs += i.data
	}
	if free < needs {
		return &Problem{Code: DiskFull, Text: fmt.Sprintf("%.1f GB is free on the disk, and the update needs %.1f GB", float64(free)/(1<<30), float64(needs)/(1<<30))}
	}
	return nil
}

// runs tells whether the engine does; one that sleeps is woken.
func (i *Installer) runs(ctx context.Context) bool {
	var st Status
	err := i.Computer.Ask(ctx, http.MethodGet, "/status", &st)
	if err == nil && st.State == Asleep {
		if err = WaitRunning(ctx, i.Computer.Ask); err == nil {
			st.State = agent.Running
		}
	}
	return err == nil && st.State == agent.Running
}

// measure has GNU's tar there and i.data tell how much Docker's data is.
func (i *Installer) measure(ctx context.Context) error {
	// By Windows, as the setup does.
	if err := i.add(ctx, "tar --version 2>/dev/null | grep -q GNU"); err != nil {
		return err
	}
	out, err := i.inside(ctx, nil, "du -skx "+dockerData)
	if err != nil {
		return err
	}
	size, _, _ := strings.Cut(strings.TrimSpace(out), "\t")
	kb, err := strconv.ParseInt(size, 10, 64)
	if err != nil {
		return err
	}
	i.data = kb << 10
	return nil
}

// inside runs a script in the distribution.
func (i *Installer) inside(ctx context.Context, stdin io.Reader, script string) (string, error) {
	return i.Computer.WSL(ctx, stdin, "-d", Distro, "-u", "root", "-e", "sh", "-c", script)
}

func engineDir(version string) string { return agent.Engines + "/docker-" + version }

// place puts the new files beside those that run, and has them say whether they would start.
func (i *Installer) place(ctx context.Context, version string) error {
	in, err := os.Open(filepath.Join(i.cache(), engineFile.Name))
	if err != nil {
		return err
	}
	defer in.Close()
	d := engineDir(version)
	i.say("%s", d)
	out, err := i.inside(ctx, in, "set -e; rm -rf "+d+".new; mkdir -p "+d+".new; tar -xzf - -C "+d+".new --strip-components=1; "+
		"rm -rf "+d+"; mv "+d+".new "+d+"; sync; "+d+"/dockerd --version")
	if err != nil {
		return err
	}
	i.say("%s", strings.TrimSpace(out))
	if !strings.Contains(out, version) {
		return fmt.Errorf("the new Docker says it is another version than %s: %s", version, strings.TrimSpace(out))
	}
	if out, err := i.inside(ctx, nil, "[ ! -e /etc/docker/daemon.json ] || "+d+"/dockerd --validate --config-file /etc/docker/daemon.json 2>&1"); err != nil {
		text := strings.TrimSpace(out)
		if text == "" {
			text = err.Error()
		}
		return &Problem{Code: BadConfig, Text: text}
	}
	return nil
}

// turn has version be what the agent starts. The very first engine is in Alpine's own folders, without
// a link.
func (i *Installer) turn(ctx context.Context, version string) error {
	d, link := engineDir(version), agent.EngineLink
	_, err := i.inside(ctx, nil, "set -e; if [ -x "+d+"/dockerd ]; then ln -sfn "+d+" "+link+".new; mv -T "+link+".new "+link+"; else rm -f "+link+"; fi; sync")
	return err
}

// turned tells whether the link leads to version.
func (i *Installer) turned(ctx context.Context, version string) (bool, error) {
	d, link := engineDir(version), agent.EngineLink
	out, err := i.inside(ctx, nil, "if [ -x "+d+"/dockerd ]; then [ \"$(readlink "+link+")\" = "+d+" ]; else [ ! -e "+link+" ]; fi && echo yes || echo no")
	return strings.TrimSpace(out) == "yes", err
}

// change stops the engine, turns it over to another version whose files are there, and tries it.
func (i *Installer) change(ctx context.Context, from, to string, copy bool) error {
	out, err := i.Docker(ctx, nil, "ps", "-q", "--no-trunc")
	if err != nil {
		return i.failed(fmt.Errorf("the running containers could not be listed, nothing was changed: %w", err))
	}
	c := &Change{From: from, To: to, Containers: strings.Fields(out)}
	if err := i.mark(func(m *marker) { m.Change = c }); err != nil {
		return i.failed(fmt.Errorf("the update could not be written down, nothing was changed: %w", err))
	}
	// Once it is asked to stop it is seen through, even when the task is cancelled; only the copy, which
	// may take long, can be.
	asked, ctx := ctx, context.WithoutCancel(ctx)
	if copy {
		if err := i.steps(asked, []step{{StepKeep, func(ctx context.Context, s *Step) error {
			if err := i.keep(ctx, s); err != nil {
				return err
			}
			c.Copied = true
			return i.mark(func(m *marker) { m.Change = c })
		}}}); err != nil {
			i.say("%v", err)
			_ = os.Remove(i.kept())
			err = errors.Join(err, i.start(ctx), i.again(ctx, c.Containers))
			_ = i.mark(func(m *marker) { m.Change = nil })
			return i.failed(err)
		}
	}
	return i.finish(ctx, c, []step{
		{StepSwitch, func(ctx context.Context, _ *Step) error {
			if err := i.stop(ctx); err != nil {
				return err
			}
			c.Switched = time.Now()
			if err := i.mark(func(m *marker) { m.Change = c }); err != nil {
				return err
			}
			if err := i.turn(ctx, to); err != nil {
				return err
			}
			if err := i.start(ctx); err != nil {
				return err
			}
			return i.is(ctx, to)
		}},
		{StepTry, i.tryChange},
		{StepAgain, func(ctx context.Context, _ *Step) error { return i.again(ctx, c.Containers) }},
	}, true)
}

// finish does the steps and writes the new version down, or goes back. mayRestore false: the new
// engine was used meanwhile, and the copy of the data would take what was done since away.
func (i *Installer) finish(ctx context.Context, c *Change, list []step, mayRestore bool) error {
	why := i.steps(ctx, list)
	if why == nil {
		i.done(ctx, c)
		return nil
	}
	if c.Copied && !mayRestore {
		_ = i.mark(func(m *marker) { m.Docker, m.Before, m.Change = c.To, "", nil })
		p := problemOf(why)
		return i.failed(&Problem{Code: p.Code, Text: p.Text + "\nDocker's data as it was before the update: " + i.kept(), Rows: p.Rows})
	}
	return i.back(ctx, c, why)
}

func (i *Installer) done(ctx context.Context, c *Change) {
	i.plugins()
	err := i.mark(func(m *marker) {
		if i.setup.Kind == KindBack {
			m.Refused, m.Before = &Refusal{Version: c.From, At: time.Now()}, ""
		} else if m.Refused = nil; major(c.From) == major(c.To) {
			m.Before = c.From
		} else {
			m.Before = "" // its data may have taken a form the one before does not read
		}
		m.Docker, m.Change = c.To, nil
	})
	if err != nil { // it runs; what is left to do is done when Rıhtım is opened next
		i.say("%v", err)
		return
	}
	if c.Copied {
		_ = os.Remove(i.kept())
	}
	i.events().Add("updated", &Problem{Text: c.From + " → " + c.To})
	keep := engineDir(c.From) + "|" + engineDir(c.To)
	_, _ = i.inside(ctx, nil, "for d in "+agent.Engines+"/docker-*; do case $d in "+keep+") ;; *) rm -rf $d ;; esac; done")
	_ = os.RemoveAll(i.cache())
}

// plugins brings the docker command and its plugins up to date. The old ones speak to the new engine
// too, so a file that is in use is no reason to go back.
func (i *Installer) plugins() {
	if i.setup.Kind != KindUpdate {
		return
	}
	if zip := filepath.Join(i.cache(), cliFile.Name); i.Computer.Command() == "" && cliFile.whole(zip) {
		if err := unzip(zip, "docker.exe", filepath.Join(i.bin(), "docker.exe")); err != nil {
			i.say("the docker command: %v", err)
		}
	}
	for _, f := range []File{composeFile, buildxFile} {
		if from := filepath.Join(i.cache(), f.Name); i.ours(f) && f.whole(from) {
			if err := copyFile(from, filepath.Join(i.Plugins, f.Name)); err != nil {
				i.say("%s: %v", f.Name, err)
			}
		}
	}
}

func (i *Installer) events() *Events { return &Events{Path: filepath.Join(i.Dir, "events.jsonl")} }

// back has the version before run again, and tells why.
func (i *Installer) back(ctx context.Context, c *Change, why error) error {
	i.say("%v", why)
	p := problemOf(why)
	err := i.steps(ctx, []step{{StepBack, func(ctx context.Context, _ *Step) error {
		if err := i.stop(ctx); err != nil { // it may not have come up at all
			i.say("%v", err)
		}
		if c.Copied { // before the link is turned: Resume goes by it
			if _, err := os.Stat(i.kept()); err != nil {
				return err
			}
			c.Restoring = true
			if err := i.mark(func(m *marker) { m.Change = c }); err != nil {
				return err
			}
		}
		if err := i.turn(ctx, c.From); err != nil {
			return err
		}
		if c.Copied {
			if err := i.restore(ctx, c); err != nil {
				return err
			}
			if err := i.stop(ctx); err != nil { // so that it starts as after any stop
				i.say("%v", err)
			}
		}
		if err := i.start(ctx); err != nil {
			return err
		}
		return i.is(ctx, c.From)
	}}})
	if err != nil { // it is tried again when Rıhtım is opened next
		return i.failed(fmt.Errorf("Docker %s did not work, and Docker %s did not come back either: %w", c.To, c.From, err))
	}
	if err := i.again(ctx, c.Containers); err != nil {
		i.say("%v", err)
	}
	_ = i.mark(func(m *marker) {
		m.Change = nil
		if i.setup.Kind != KindBack {
			m.Refused = &Refusal{Version: c.To, At: time.Now(), Problem: p}
		}
	})
	i.events().Add("back", &Problem{Code: p.Code, Text: c.To + " → " + c.From + ": " + p.Text, Rows: p.Rows})
	_ = os.RemoveAll(i.cache())
	return i.failed(p)
}

// Resume finishes a change or a job that was cut short: Rıhtım was closed, or the computer went off.
func (i *Installer) Resume(ctx context.Context) error {
	m := readMarker(i.marker())
	if m.Job != nil {
		return i.resumeJob(ctx, m.Job)
	}
	c := m.Change
	if c == nil {
		return nil
	}
	i.setup = Setup{Kind: KindUpdate, To: c.To}
	if older(c.To, c.From) {
		i.setup.Kind = KindBack
	}
	ctx = context.WithoutCancel(ctx)
	_ = os.Remove(i.part())
	// The computer may have gone off between the note and the deed: then the one before ran on.
	if !c.Switched.IsZero() && !c.Restoring {
		turned, err := i.turned(ctx, c.To)
		if err != nil {
			return err
		}
		if !turned {
			c.Switched = time.Time{}
		}
	}
	if c.Switched.IsZero() {
		i.say("the update to Docker %s was cut short before anything was changed", c.To)
		err := errors.Join(i.start(ctx), i.again(ctx, c.Containers))
		if c.Copied {
			_ = os.Remove(i.kept())
		}
		_ = i.mark(func(m *marker) { m.Change = nil })
		return err
	}
	// Cut short while the copy was put back.
	if c.Restoring {
		return i.back(ctx, c, errors.New("the update was cut short"))
	}
	used := false
	for _, e := range i.events().Last(keepEvents) {
		used = used || e.Kind == "started" && e.At.After(c.Switched)
	}
	return i.finish(ctx, c, []step{
		{StepSwitch, func(ctx context.Context, _ *Step) error {
			if err := i.start(ctx); err != nil {
				return err
			}
			return i.is(ctx, c.To)
		}},
		{StepTry, i.tryChange},
		{StepAgain, func(ctx context.Context, _ *Step) error { return i.again(ctx, c.Containers) }},
	}, !used)
}

func (i *Installer) stop(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	return i.Computer.Ask(ctx, http.MethodPost, "/stop", nil)
}

func (i *Installer) start(ctx context.Context) error {
	if err := i.Computer.Launch(ctx); err != nil {
		return err
	}
	return WaitRunning(ctx, i.Computer.Ask)
}

// is asks the engine which version runs: an agent that knows of no other goes on with the one it has.
func (i *Installer) is(ctx context.Context, version string) error {
	out, err := i.Docker(ctx, nil, "version", "--format", "{{.Server.Version}}")
	if err != nil {
		return err
	}
	if out = strings.TrimSpace(out); out != version {
		return fmt.Errorf("Docker %s runs instead of %s", out, version)
	}
	return nil
}

// tryChange is try, without which the change goes on when its one small file cannot be had anymore.
func (i *Installer) tryChange(ctx context.Context, s *Step) error {
	if err := i.bring(ctx, &Step{}, []File{rootFile}); err != nil {
		i.say("not tried with a container: %v", err)
		return nil
	}
	return i.try(ctx, s)
}

// again starts the containers that ran; those with a restart policy came with the engine.
func (i *Installer) again(ctx context.Context, ids []string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var bad []error
	for _, id := range ids {
		var err error
		for try := 0; try < 3; try++ {
			if try > 0 {
				time.Sleep(retryStart)
			}
			if _, err = i.Docker(ctx, nil, "start", id); err == nil {
				break
			}
			// One made with --rm went with the engine.
			if _, gone := i.Docker(ctx, nil, "inspect", "-f", "{{.Id}}", id); gone != nil && strings.Contains(strings.ToLower(gone.Error()), "no such") {
				err = nil
				break
			}
		}
		if err != nil {
			name, _ := i.Docker(ctx, nil, "inspect", "-f", "{{.Name}}", id)
			bad = append(bad, fmt.Errorf("the container %s ran before and does not start: %w", strings.Trim(strings.TrimSpace(name), "/"), err))
		}
	}
	return errors.Join(bad...)
}

var retryStart = 2 * time.Second

// dockerData is where Docker keeps everything of its own in the distribution.
const dockerData = "/var/lib/docker"

// pack writes a folder to stdout and unpack puts one back in the place of what is there. GNU's tar,
// since Docker's layers are made of attributes, device files and links that Alpine's leaves out.
func pack(dir string) string {
	return "exec tar -C " + dir + " --one-file-system --numeric-owner --acls --xattrs --xattrs-include='*' --sparse -cf - ."
}

// With --absolute-names a link to an absolute path is made at once, not as a file that is to be replaced
// at the end, which does not happen on every disk.
func unpack(dir string) string {
	return "set -e; mkdir -p " + dir + "; find " + dir + " -xdev -mindepth 1 -delete; " +
		"tar -C " + dir + " --numeric-owner --same-owner --acls --xattrs --xattrs-include='*' --absolute-names -xpf -; sync"
}

// keep stops the engine and copies its data to Windows. It is read from inside: WSL holds the disk
// itself for as long as any distribution runs, and lets nobody else read it.
func (i *Installer) keep(ctx context.Context, s *Step) error {
	if err := i.stop(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(i.part()), 0o755); err != nil {
		return err
	}
	i.say("%s (%d MB)", i.kept(), i.data>>20)
	out, err := os.Create(i.part())
	if err != nil {
		return err
	}
	defer os.Remove(i.part())
	err = i.copyData(ctx, s, out)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	return os.Rename(i.part(), i.kept())
}

// copyData writes all of Docker's data to out, as a tar; the engine is stopped. i.data is how much it is.
func (i *Installer) copyData(ctx context.Context, s *Step, out io.Writer) error {
	s.Total = i.data
	w := &counted{w: out, tell: func(n int64) { s.Done = min(n, s.Total); i.show() }}
	err := i.Computer.Read(ctx, w, "-d", Distro, "-u", "root", "-e", "sh", "-c", pack(dockerData))
	if w.err != nil { // else it is only said that tar could not go on
		return w.err
	}
	return err
}

// counted tells now and then how much was written.
type counted struct {
	w    io.Writer
	n    int64
	last time.Time
	tell func(int64)
	err  error
}

func (c *counted) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if c.n += int64(n); time.Since(c.last) > 200*time.Millisecond {
		c.last = time.Now()
		c.tell(c.n)
	}
	if err != nil {
		c.err = err
	}
	return n, err
}

// restore puts the copy of the data back, in the place of what the new version made of it. Cut short, it
// is done once more.
func (i *Installer) restore(ctx context.Context, c *Change) error {
	in, err := os.Open(i.kept())
	if err != nil {
		return err
	}
	defer in.Close()
	i.say("%s", i.kept())
	if _, err := i.inside(ctx, in, unpack(dockerData)); err != nil {
		return err
	}
	// From here on it is an engine that only has to be started.
	c.Copied, c.Restoring, c.Switched = false, false, time.Time{}
	if err := i.mark(func(m *marker) { m.Change = c }); err != nil {
		return err
	}
	in.Close()
	_ = os.Remove(i.kept())
	return nil
}
