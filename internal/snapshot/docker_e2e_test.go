package snapshot

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func needDocker(t *testing.T) {
	t.Helper()
	if _, err := engineID(t.Context()); err != nil {
		t.Skip("no Docker engine")
	}
	if _, err := query(t.Context(), "image", "inspect", HelperImage); err != nil {
		if out, err := exec.Command("docker", "pull", "-q", HelperImage).CombinedOutput(); err != nil {
			t.Skipf("no %s: %s", HelperImage, out)
		}
	}
}

func dockerDo(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := query(ctx, args...)
	if err != nil {
		t.Error(err)
	}
	return out
}

// stack is a workspace with volumes a and b, and a container of it that is at rest. What HOME holds
// for docker is not needed: the engine is the default one.
type stackFixture struct {
	Store
	t             *testing.T
	root, project string
	container     string
}

func (f stackFixture) vol(key string) string { return f.project + "_" + key }

func newStack(t *testing.T) stackFixture {
	t.Helper()
	needDocker(t)
	project := "rihtim-snap-" + strings.ToLower(rand.Text()[:10])
	s, root := workspace(t, project)
	f := stackFixture{Store: s, t: t, root: root, project: project}
	t.Cleanup(func() {
		if ids := dockerDo(t, "ps", "-aq", "--filter", "label="+projectLabel+"="+project); ids != "" {
			dockerDo(t, append([]string{"rm", "-f"}, strings.Fields(ids)...)...)
		}
		if ids := dockerDo(t, "ps", "-aq", "--filter", "label="+ownerLabel+"="+s.engine().owner); ids != "" {
			t.Error("helpers left:", ids)
			dockerDo(t, append([]string{"rm", "-f"}, strings.Fields(ids)...)...)
		}
		if names := dockerDo(t, "volume", "ls", "-q", "--filter", "label="+projectLabel+"="+project); names != "" {
			dockerDo(t, append([]string{"volume", "rm"}, strings.Fields(names)...)...)
		}
	})
	for _, k := range []string{"a", "b"} {
		if err := makeVolume(t.Context(), f.vol(k), project, k); err != nil {
			t.Fatal(err)
		}
	}
	f.container = dockerDo(t, "create", "--network=none", "--label", projectLabel+"="+project, "--label", projectLabel+".working_dir="+root,
		"--label", "com.docker.compose.service=db", "-v", f.vol("a")+":/a", "-v", f.vol("b")+":/b", "-v", root+":/host", HelperImage, "sleep", "600")
	return f
}

func (f stackFixture) sh(script string) string {
	f.t.Helper()
	return dockerDo(f.t, "run", "--rm", "--network=none", "-v", f.vol("a")+":/a", "-v", f.vol("b")+":/b", HelperImage, "sh", "-ec", script)
}

// fill writes a set of files that differs in everything with word.
func (f stackFixture) fill(word string) {
	f.t.Helper()
	f.sh("W=" + word + "; U=" + fmt.Sprint(len(word)) + "; M=75" + fmt.Sprint(len(word)%6) + `
for v in a b; do cd /$v; rm -rf .[!.]* ./*; mkdir -p "$W-dir/sub" .hid; echo "$W $v" >v; echo "$W" >"$W-dir/sub/f"; echo x >.hid/x
ln -s /run/none.sock s.sock; ln v hard; echo 1 >"./-odd: name"; chown -R 999:998 "$W-dir"; chmod 700 "$W-dir"; chown "$U:0" .; chmod "$M" .; done`)
}

const lookScript = `for v in a b; do cd /$v; stat -c '%a %u:%g' .; find . | sort | while read -r f; do stat -c '%N %a %u:%g %h' "$f"; [ -L "$f" ] || [ -d "$f" ] || cat "$f"; done; done`

func (f stackFixture) look() string { f.t.Helper(); return f.sh(lookScript) }

func (f stackFixture) same(want, when string) {
	f.t.Helper()
	if got := f.look(); got != want {
		f.t.Errorf("%s: the volumes hold\n%s\nnot\n%s", when, got, want)
	}
}

func TestE2ERestore(t *testing.T) {
	f := newStack(t)
	f.fill("saved")
	saved := f.look()
	m := take(t, f.Store, f.root, true)
	if len(m.Volumes) != 2 || m.Volumes[0].Key != "a" || len(m.Outside) != 1 || m.Outside[0].Type != "bind" {
		t.Fatalf("%+v", m)
	}
	f.fill("newer")
	newer := f.look()
	put(t, filepath.Join(f.root, "rihtim.yaml"), yamlOf(f.project, "two"))
	// A volume the snapshot does not have, and one that is gone.
	if err := makeVolume(t.Context(), f.vol("c"), f.project, "c"); err != nil {
		t.Fatal(err)
	}
	var phases []string
	res, err := f.Restore(t.Context(), load(t, f.root), m.ID, RestoreOptions{Progress: func(s Step) { phases = append(phases, s.Phase) }})
	if err != nil {
		t.Fatal(err)
	}
	f.same(saved, "restored")
	if get(t, filepath.Join(f.root, "rihtim.yaml")) != yamlOf(f.project, "one") || len(res.Untouched) != 1 || res.Untouched[0] != f.vol("c") {
		t.Error(res)
	}
	for _, p := range []string{"archive", "check", "unpack", "verify", "swap", "files"} {
		if !strings.Contains(strings.Join(phases, " "), p) {
			t.Error("not told:", p)
		}
	}
	// Deleted with their volume, the data comes back; and the safety snapshot undoes it all.
	dockerDo(t, "rm", f.container)
	dockerDo(t, "volume", "rm", f.vol("a"))
	if res, err = f.Restore(t.Context(), load(t, f.root), res.Safety, RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	f.same(newer, "undone")
	if label := dockerDo(t, "volume", "inspect", "--format", `{{index .Labels "`+volumeLabel+`"}}`, f.vol("a")); label != "a" {
		t.Error("the volume made again is not the project's:", label)
	}
}

// Killed at any step, the workspace gets its data back: also when the recovery is killed too.
func TestE2ECrash(t *testing.T) {
	f := newStack(t)
	f.fill("saved")
	saved := f.look()
	m := take(t, f.Store, f.root, true)
	f.fill("newer")
	newer := f.look()
	for _, at := range []string{"unpacked a", "unpacked b", "swapped a", "swapped b", "file rihtim.yaml", "committed"} {
		t.Run(at, func(t *testing.T) {
			f.t = t
			f.fill("newer")
			put(t, filepath.Join(f.root, "rihtim.yaml"), yamlOf(f.project, "two"))
			dieAt(t, at, f.root, m.ID)
			if err := Pending(f.root); err == nil {
				t.Fatal("the interruption is not told")
			}
			if at != "committed" {
				dieAt(t, "undone a", f.root, "")
			}
			res, err := f.Recover(t.Context(), false, nil)
			if err != nil {
				t.Fatal(err)
			}
			want, file := newer, yamlOf(f.project, "two")
			if at == "committed" {
				want, file = saved, yamlOf(f.project, "one")
			}
			if res.Undone != (at != "committed") || get(t, filepath.Join(f.root, "rihtim.yaml")) != file {
				t.Error(res)
			}
			f.same(want, "recovered")
			if err := Pending(f.root); err != nil {
				t.Error(err)
			}
		})
	}
}

// After the crash the project was started all the same and wrote to its half replaced volume, or the
// volume was deleted: what it held comes from the safety snapshot.
func TestE2ERecoverFromSafety(t *testing.T) {
	f := newStack(t)
	f.fill("saved")
	m := take(t, f.Store, f.root, true)
	f.fill("newer")
	newer := f.look()
	for name, spoil := range map[string]func(){
		"written": func() { f.sh("echo spoiled >/a/v; echo more >/b/.rihtim-restore/old/v") },
		"deleted": func() {
			dockerDo(t, "rm", f.container)
			dockerDo(t, "volume", "rm", f.vol("a"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f.t = t
			f.fill("newer")
			put(t, filepath.Join(f.root, "rihtim.yaml"), yamlOf(f.project, "two"))
			dieAt(t, "swapped b", f.root, m.ID)
			spoil()
			if _, err := f.Recover(t.Context(), false, nil); err != nil {
				t.Fatal(err)
			}
			f.same(newer, "recovered")
		})
	}
}

// A restore that is cancelled, or finds the project or its volumes used, leaves all as it was.
func TestE2ERestoreGivesUp(t *testing.T) {
	f := newStack(t)
	f.fill("saved")
	m := take(t, f.Store, f.root, true)
	f.fill("newer")
	newer := f.look()
	put(t, filepath.Join(f.root, "rihtim.yaml"), yamlOf(f.project, "two"))
	defer func() { reached = func(string) {} }()
	for name, c := range map[string]struct {
		at string
		do func(cancel func())
	}{
		"cancelled while unpacking":  {"unpacked a", func(cancel func()) { cancel() }},
		"cancelled while exchanging": {"swapped a", func(cancel func()) { cancel() }},
		"cancelled at the end":       {"file rihtim.yaml", func(cancel func()) { cancel() }},
		"the project started":        {"unpacked b", func(func()) { dockerDo(t, "start", f.container) }},
		"another looked in": {"unpacked b", func(func()) {
			dockerDo(t, "run", "--rm", "--network=none", "-v", f.vol("b")+":/b", HelperImage, "true")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f.t = t
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reached = func(point string) {
				if point == c.at {
					c.do(cancel)
				}
			}
			res, err := f.Restore(ctx, load(t, f.root), m.ID, RestoreOptions{})
			if err == nil || !res.Undone {
				t.Fatal("not undone:", res, err)
			}
			if _, err := StopProject(t.Context(), f.project, nil); err != nil {
				t.Fatal(err)
			}
			f.same(newer, "undone")
			if err := Pending(f.root); err != nil {
				t.Error(err)
			}
			if get(t, filepath.Join(f.root, "rihtim.yaml")) != yamlOf(f.project, "two") {
				t.Error("the settings are not as they were")
			}
		})
	}
}

func TestE2ERunningIsRefused(t *testing.T) {
	f := newStack(t)
	dockerDo(t, "start", f.container)
	var running *RunningError
	if _, err := f.Take(t.Context(), load(t, f.root), Options{Data: true}); !errors.As(err, &running) || len(running.Services) != 1 || running.Services[0] != "db" {
		t.Fatal(err)
	}
	if got, err := StopProject(t.Context(), f.project, nil); err != nil || len(got) != 1 || got[0] != "db" {
		t.Fatal(got, err)
	}
	other := dockerDo(t, "run", "-d", "--network=none", "-v", f.vol("a")+":/a", HelperImage, "sleep", "600")
	defer dockerDo(t, "rm", "-f", other)
	if _, err := f.Take(t.Context(), load(t, f.root), Options{Data: true}); !errors.As(err, &running) || running.Volume != f.vol("a") {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(f.Base); len(left) != 1 {
		t.Error("left behind:", left)
	}
}

func TestE2ENoRoom(t *testing.T) {
	f := newStack(t)
	f.fill("saved")
	m := take(t, f.Store, f.root, true)
	f.fill("newer")
	newer := f.look()
	_, err := f.Restore(t.Context(), load(t, f.root), m.ID, RestoreOptions{Room: func(context.Context) (int64, bool) { return spare + 10, true }})
	if err == nil {
		t.Fatal("restored without room")
	}
	f.same(newer, "refused")
	if err := Pending(f.root); err != nil {
		t.Error(err)
	}
}

func TestE2ECopy(t *testing.T) {
	f := newStack(t)
	f.fill("saved")
	saved := f.look()
	m := take(t, f.Store, f.root, true)
	f.fill("newer")
	newer := f.look()
	next := f.project + "-copy"
	dest := filepath.Join(t.TempDir(), next)
	copied := f
	copied.project = next
	defer func() {
		if names := dockerDo(t, "volume", "ls", "-q", "--filter", "label="+projectLabel+"="+next); names != "" {
			dockerDo(t, append([]string{"volume", "rm"}, strings.Fields(names)...)...)
		}
	}()
	// One that crashed is cleared away by the next operation, one that fails by itself.
	dieAt(t, "filled a", f.root, m.ID, "RIHTIM_CRASH_COPY="+dest)
	if err := f.CopyTo(t.Context(), m.ID, dest, next, nil, func(string, []string) error { return errors.New("no") }); err == nil {
		t.Fatal("the check does not count")
	}
	if _, err := os.Stat(dest); err == nil || dockerDo(t, "volume", "ls", "-q", "--filter", "label="+projectLabel+"="+next) != "" {
		t.Error("left behind")
	}
	if err := f.CopyTo(t.Context(), m.ID, dest, next, nil, nil); err != nil {
		t.Fatal(err)
	}
	if c := load(t, dest); c.Project != next || c.Service("db").Image != "one" {
		t.Error(c.Project)
	}
	copied.same(saved, "the copy")
	f.same(newer, "the original")
	if err := f.CopyTo(t.Context(), m.ID, dest, next+"2", nil, nil); err == nil {
		t.Error("made over a folder that is there")
	}
}

// The scripts of the exchange, cut at every command and undone, themselves cut at every command too.
func TestE2EExchangeCutAnywhere(t *testing.T) {
	needDocker(t)
	const test = `
cut() { # cut N script: ends before its Nth command that changes something
  sh -c 'n=0; step() { n=$((n+1)); [ $n -lt '"$1"' ] || exit 9; }
mv() { step; command mv "$@"; }; rm() { step; command rm "$@"; }; chown() { step; command chown "$@"; }; chmod() { step; command chmod "$@"; }; sync() { step; }
set -e
'"$2"; }
look() { (cd /data; stat -c '%a %u' .; find . | sort | while read -r f; do echo "$f"; [ -d "$f" ] || cat "$f"; done); }
fill() { rm -rf /data; mkdir -p /data/dir /data/.hid /data/$S/old /data/$S/new/dir /data/$S/new/.new; cd /data
  echo old >v; echo old >dir/f; echo old >.hid/f; echo old >..odd; chmod 750 .; chown 7 .; chown 7 $S/old; chmod 750 $S/old
  echo new >$S/new/v; echo new >$S/new/dir/f; echo new >$S/new/.new/f; chmod 700 $S/new; cd /; }
fill; rm -rf /data/$S; look >/before; tried=0
i=1; while :; do
  fill; if cut $i "$SWAP"; then break; fi
  j=1; while :; do
    fill; cut $i "$SWAP" || :
    done=0; if cut $j "$UNDO"; then done=1; fi
    sh -ec "$UNDO"; look >/after; tried=$((tried+1))
    cmp -s /before /after || { echo "swap cut at $i, undo at $j:"; diff /before /after; exit 1; }
    [ $done = 0 ] || break; j=$((j+1))
  done
  i=$((i+1))
done
[ "$(cat /data/v /data/dir/f /data/.new/f)" = "$(printf 'new\nnew\nnew')" ] && [ ! -e /data/.hid ] && [ ! -e /data/..odd ] || { echo "not exchanged"; exit 1; }
echo $tried`
	out, err := query(t.Context(), "run", "--rm", "--network=none", "-e", "S="+stage, "-e", "SWAP="+swapScript, "-e", "UNDO="+undoScript, HelperImage, "sh", "-c", test)
	if err != nil {
		t.Fatal(out, err)
	}
	t.Log(out, "cuts")
}
