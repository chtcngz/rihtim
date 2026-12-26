package explorer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// storeEngine is a fake engine that keeps images: by name, each with its version and digest. An
// archive of one is its "name version digest". online: what a registry holds, by reference.
type storeEngine struct {
	*fakeEngine
	named      map[string]docker.ImageInfo
	online     map[string]docker.ImageInfo
	noDigests  bool // an engine that keeps none of an image loaded from a file
	brokenSave bool
	onPull     func(ref string) // while a pull runs
	loadsDone  []string
}

func dataccOf(version string) docker.ImageInfo {
	return docker.ImageInfo{ID: "sha256:" + version, Version: version, Digests: []string{"getccapps/datacc@sha256:" + version}}
}

func (e *storeEngine) ImageInfoAPI(_ context.Context, ref string) (docker.ImageInfo, error) {
	info, ok := e.named[ref]
	for _, i := range e.named {
		if i.ID == ref {
			info, ok = i, true
		}
	}
	if !ok {
		return info, errors.New("no such image")
	}
	info.Tags = nil
	for name, i := range e.named {
		if i.ID == info.ID && !strings.HasPrefix(name, "sha256:") {
			info.Tags = append(info.Tags, name)
		}
	}
	return info, nil
}
func (e *storeEngine) ImageExists(ctx context.Context, ref string) bool {
	_, err := e.ImageInfoAPI(ctx, ref)
	return err == nil
}
func (e *storeEngine) ImageSize(ctx context.Context, ref string) (int64, bool) {
	return 7, e.ImageExists(ctx, ref)
}

// name puts an image under a name; the one it had stays under its id, as in Docker.
func (e *storeEngine) name(ref string, info docker.ImageInfo) {
	if old, ok := e.named[ref]; ok {
		e.named[old.ID] = old
	}
	e.named[ref] = info
}
func (e *storeEngine) ImageTag(ctx context.Context, src, ref string) error {
	info, err := e.ImageInfoAPI(ctx, src)
	if err == nil {
		e.name(ref, info)
	}
	return err
}
func (e *storeEngine) RemoveImageAPI(_ context.Context, ref string, _ bool) error {
	delete(e.named, ref)
	return nil
}
func (e *storeEngine) ImagePull(_ context.Context, ref string, _ func(docker.PullProgress)) error {
	e.pulls = append(e.pulls, ref)
	if e.onPull != nil {
		e.onPull(ref)
	}
	info, ok := e.online[ref]
	if !ok {
		return errors.New("offline")
	}
	e.name(ref, info)
	return nil
}
func (e *storeEngine) SaveImages(_ context.Context, refs []string, to string, _ docker.Compression, _ func(int64)) error {
	if e.brokenSave {
		return errors.New("disk full")
	}
	i := e.named[refs[0]]
	return os.WriteFile(to, archiveOf(refs[0], i.Version), 0o600)
}
func (e *storeEngine) ImageLoad(_ context.Context, r io.Reader) ([]string, error) {
	b, _ := io.ReadAll(r)
	name, version, ok := strings.Cut(string(b), " ")
	if !ok {
		return nil, errors.New("invalid tar header")
	}
	version = strings.TrimSpace(version)
	info := dataccOf(version)
	if e.noDigests {
		info.Digests = nil
	}
	if version == "-" {
		info = docker.ImageInfo{ID: "sha256:unnamed"}
	}
	e.name(name, info)
	e.loadsDone = append(e.loadsDone, version)
	return []string{name}, nil
}

func archiveOf(name, version string) []byte { return []byte(name + " " + version) }

func embeddedFS(version string) fstest.MapFS {
	return fstest.MapFS{
		dataccEmbedded:     {Data: archiveOf(dataccImage, version)},
		dataccEmbeddedMeta: {Data: fmt.Appendf(nil, `{"version":%q,"digest":"sha256:%s"}`, version, version)},
	}
}

// versionsManager is a manager with the version embedded, on an engine with the one installed (each
// "": none), offline.
func versionsManager(t *testing.T, embedded, installed string) (*Manager, *storeEngine) {
	t.Helper()
	m, base := newTestManager(t)
	eng := &storeEngine{fakeEngine: base, named: map[string]docker.ImageInfo{}, online: map[string]docker.ImageInfo{}}
	m.Engine = func() (Engine, error) { return eng, nil }
	m.Dirs, m.KeepDir = []string{t.TempDir()}, filepath.Join(t.TempDir(), "tools")
	m.tags = func(context.Context, string) (docker.Tags, error) { return docker.Tags{}, errors.New("offline") }
	if embedded != "" {
		m.datacc = embeddedFS(embedded)
	}
	if installed != "" {
		eng.named[dataccImage] = dataccOf(installed)
	}
	return m, eng
}

// publish puts versions in the registry, the last as its newest.
func (e *storeEngine) publish(m *Manager, versions ...string) {
	tags := docker.Tags{Tags: []docker.Tag{{Name: "latest"}, {Name: "0"}, {Name: "0.14"}}}
	e.remote = map[string]string{}
	for _, v := range versions {
		tags.Tags = append(tags.Tags, docker.Tag{Name: v})
		e.online["getccapps/datacc:"+v] = dataccOf(v)
		e.online[dataccImage] = dataccOf(v)
		e.remote[dataccImage] = "sha256:" + v
	}
	m.tags = func(context.Context, string) (docker.Tags, error) { return tags, nil }
}

// opened is the version datacc opens with now.
func opened(t *testing.T, m *Manager, eng *storeEngine) string {
	t.Helper()
	eng.specs = nil
	openReady(t, m)
	info, err := eng.ImageInfoAPI(context.Background(), eng.specs[0].Image)
	if err != nil {
		t.Fatal(err)
	}
	return info.Version
}

func keptFiles(t *testing.T, m *Manager) int {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(m.KeepDir, "datacc-*.tar.gz"))
	return len(files)
}

func TestWhichDataccOpens(t *testing.T) {
	cases := []struct {
		name, embedded, installed, want string
		pulls                           int
	}{
		{"offline, nothing in the engine", "0.14.0", "", "0.14.0", 0},
		{"the engine's is newer", "0.14.0", "0.15.0", "0.15.0", 0},
		{"the same", "0.14.0", "0.14.0", "0.14.0", 0},
		{"a newer Rıhtım brings a newer one", "0.14.0", "0.9.0", "0.14.0", 0},
		{"the engine's names no version", "0.14.0", "dev", "dev", 0},
		{"built without it", "", "0.13.1", "0.13.1", 0},
	}
	for _, c := range cases {
		m, eng := versionsManager(t, c.embedded, c.installed)
		if got := opened(t, m, eng); got != c.want || len(eng.pulls) != c.pulls {
			t.Errorf("%s: opened %s, pulled %v", c.name, got, eng.pulls)
		}
	}
}

// Built without datacc, none next to Rıhtım either: it is downloaded, and kept.
func TestDataccIsDownloadedLast(t *testing.T) {
	m, eng := versionsManager(t, "", "")
	eng.publish(m, "0.14.0")
	if got := opened(t, m, eng); got != "0.14.0" || keptFiles(t, m) != 1 {
		t.Fatalf("opened %s, kept %d", got, keptFiles(t, m))
	}
}

// The archive next to Rıhtım, of another tag, is loaded where the engine has none.
func TestArchiveNextToRihtim(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "")
	dir := filepath.Join(m.Dirs[0], "tools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "datacc.tar.gz")
	if err := os.WriteFile(path, archiveOf("getccapps/datacc:0.15.0", "0.15.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := opened(t, m, eng); got != "0.15.0" {
		t.Fatalf("opened %s", got)
	}
	// A damaged one does not stop the embedded one.
	m, eng = versionsManager(t, "0.14.0", "")
	m.Dirs = []string{filepath.Dir(dir)}
	if err := os.WriteFile(path, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := opened(t, m, eng); got != "0.14.0" {
		t.Fatalf("opened %s", got)
	}
}

// An update stays: after a prune of the engine and offline, and under a later Rıhtım, whose embedded
// version takes its place only where it is newer.
func TestUpdateStays(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	eng.publish(m, "0.14.0", "0.15.0")
	if err := m.PullImage(t.Context(), dataccImage); err != nil {
		t.Fatal(err)
	}
	if _, ok := eng.named["sha256:0.14.0"]; ok {
		t.Error("the version it replaced was left in the engine")
	}
	eng.online, eng.pulls = nil, nil
	clear(eng.named)
	if got := opened(t, m, eng); got != "0.15.0" || len(eng.pulls) != 0 {
		t.Fatalf("after a prune: %s, pulled %v", got, eng.pulls)
	}
	m.datacc = embeddedFS("0.14.5")
	if got := opened(t, m, eng); got != "0.15.0" {
		t.Fatalf("a later Rıhtım: %s", got)
	}
	m.datacc = embeddedFS("0.16.0")
	if got := opened(t, m, eng); got != "0.16.0" {
		t.Fatalf("a Rıhtım with a newer one: %s", got)
	}
	if keptFiles(t, m) != 1 {
		t.Fatalf("%d archives kept", keptFiles(t, m))
	}
}

// A mirror that still serves an older "latest": the update gets the newest version all the same.
func TestUpdatePastAStaleMirror(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	eng.publish(m, "0.14.0", "0.15.0")
	eng.online[dataccImage] = dataccOf("0.14.0")
	if err := m.PullImage(t.Context(), dataccImage); err != nil {
		t.Fatal(err)
	}
	if got := opened(t, m, eng); got != "0.15.0" || eng.ImageExists(t.Context(), "getccapps/datacc:0.15.0") {
		t.Fatalf("opened %s, named %v", got, eng.named)
	}
	eng.publish(m, "0.15.0", "0.16.0")
	eng.online[dataccImage] = dataccOf("0.15.0")
	delete(eng.online, "getccapps/datacc:0.16.0")
	if err := m.PullImage(t.Context(), dataccImage); err == nil || !strings.Contains(err.Error(), "0.16.0 could not be pulled") {
		t.Fatalf("%v", err)
	}
}

// A newer version pulled outside Rıhtım is kept as well.
func TestDockerPullIsKept(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.15.0")
	opened(t, m, eng)
	clear(eng.named)
	if got := opened(t, m, eng); got != "0.15.0" {
		t.Fatalf("opened %s", got)
	}
}

// An older version, chosen, stays under a newer Rıhtım and a prune until the developer updates.
func TestChosenVersionStays(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.15.0")
	eng.publish(m, "0.12.0", "0.14.0", "0.15.0")
	var on []string
	m.OnPull = func(p PullStatus) { on = append(on, p.Image) }
	if err := m.UseVersion(t.Context(), "0.12.0"); err != nil {
		t.Fatal(err)
	}
	if len(on) == 0 || on[0] != dataccImage {
		t.Errorf("the pull's progress is of %v", on)
	}
	if eng.ImageExists(t.Context(), "getccapps/datacc:0.12.0") {
		t.Error("the version's own name was left in the engine")
	}
	m.datacc = embeddedFS("0.16.0")
	for _, step := range []string{"next", "pruned"} {
		if got := opened(t, m, eng); got != "0.12.0" {
			t.Fatalf("%s: opened %s", step, got)
		}
		clear(eng.named)
	}
	// Even where the engine was given another meanwhile.
	eng.named[dataccImage] = dataccOf("0.15.0")
	if got := opened(t, m, eng); got != "0.12.0" {
		t.Fatalf("opened %s", got)
	}
	images, err := m.ToolImages(t.Context())
	if err != nil || !images[0].Chosen || images[0].Version != "0.12.0" || images[0].Embedded != "0.16.0" || images[0].Kept != "0.12.0" {
		t.Fatalf("%+v %v", images, err)
	}
	m.datacc = embeddedFS("0.14.0")
	if err := m.PullImage(t.Context(), dataccImage); err != nil {
		t.Fatal(err)
	}
	if got := opened(t, m, eng); got != "0.15.0" {
		t.Fatalf("after the update: %s", got)
	}
}

// Back to the embedded version, offline: it stays under a later Rıhtım, as it was a step back.
func TestBackToTheEmbeddedVersion(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.15.0")
	if err := m.UseVersion(t.Context(), "0.14.0"); err != nil {
		t.Fatal(err)
	}
	m.datacc = embeddedFS("0.16.0")
	if got := opened(t, m, eng); got != "0.14.0" || len(eng.pulls) != 0 {
		t.Fatalf("opened %s, pulled %v", got, eng.pulls)
	}
}

func TestUseVersionRefuses(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	for _, v := range []string{"latest", "0.4.9", "0.14.0@sha256:x", "", "0.99.0"} {
		if err := m.UseVersion(t.Context(), v); err == nil {
			t.Errorf("%q was taken", v)
		}
	}
	if got := opened(t, m, eng); got != "0.14.0" {
		t.Fatalf("opened %s", got)
	}
}

// From a file: a newer version is an update, an older one (or one without a version) a choice.
func TestVersionFromAFile(t *testing.T) {
	for _, c := range []struct {
		version, opens string
		chosen         bool
	}{{"0.15.0", "0.17.0", false}, {"0.13.0", "0.13.0", true}, {"-", "", true}} {
		m, eng := versionsManager(t, "0.14.0", "")
		file := filepath.Join(t.TempDir(), "d.tar")
		if err := os.WriteFile(file, archiveOf("getccapps/datacc:"+strings.Trim(c.version, "-")+"x", c.version), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := m.LoadImageFile(t.Context(), dataccImage, file); err != nil {
			t.Fatal(err)
		}
		if k := m.keptDatacc(); k == nil || k.Chosen != c.chosen {
			t.Errorf("%s: kept %+v", c.version, k)
		}
		m.datacc = embeddedFS("0.17.0") // a later Rıhtım
		if got := opened(t, m, eng); got != c.opens {
			t.Errorf("%s: opened %q", c.version, got)
		}
	}
}

// Where the copy cannot be kept, the update says so, and the version kept before does not come back
// over it.
func TestUpdateThatCannotBeKept(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	eng.publish(m, "0.12.0", "0.15.0")
	if err := m.UseVersion(t.Context(), "0.12.0"); err != nil {
		t.Fatal(err)
	}
	eng.brokenSave = true
	if err := m.PullImage(t.Context(), dataccImage); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("%v", err)
	}
	if got := opened(t, m, eng); got != "0.15.0" {
		t.Fatalf("opened %s", got)
	}
}

// A damaged copy does not stop datacc from opening: the engine's, else the embedded one, does.
func TestDamagedCopy(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	eng.publish(m, "0.15.0")
	if err := m.PullImage(t.Context(), dataccImage); err != nil {
		t.Fatal(err)
	}
	k := m.keptDatacc()
	if err := os.WriteFile(filepath.Join(m.KeepDir, k.File), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	clear(eng.named)
	if got := opened(t, m, eng); got != "0.14.0" {
		t.Fatalf("opened %s", got)
	}
	if err := os.WriteFile(filepath.Join(m.KeepDir, dataccRecordFile), []byte(`{"file":"../x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if m.keptDatacc() != nil {
		t.Fatal("a record of a file elsewhere was taken")
	}
}

func TestVersions(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	eng.publish(m, "0.4.0", "0.12.0", "0.9.0", "0.14.0", "0.15.0")
	got, err := m.Versions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []DataccVersion{
		{Version: "0.15.0", Newest: true},
		{Version: "0.14.0", Current: true, Embedded: true},
		{Version: "0.12.0", PostgresFirst: true},
		{Version: "0.9.0", PostgresFirst: true},
		{Version: "0.4.0", PostgresFirst: true, Unsupported: true},
	}
	if got.Error != "" || !slices.Equal(got.Versions, want) {
		t.Fatalf("%+v", got)
	}
	// Offline: the ones at hand.
	if err := m.UseVersion(t.Context(), "0.12.0"); err != nil {
		t.Fatal(err)
	}
	m.tags = func(context.Context, string) (docker.Tags, error) { return docker.Tags{}, errors.New("no such host") }
	got, _ = m.Versions(t.Context())
	want = []DataccVersion{{Version: "0.14.0", Embedded: true}, {Version: "0.12.0", Current: true, Kept: true, PostgresFirst: true}}
	if !strings.Contains(got.Error, "no such host") || !slices.Equal(got.Versions, want) {
		t.Fatalf("%+v", got)
	}
}

// The embedded version is known by its digest, also where the engine keeps none of a loaded image.
func TestEmbeddedVersionIsUpToDate(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "")
	eng.noDigests = true
	opened(t, m, eng)
	for published, newer := range map[string]bool{"0.14.0": false, "0.15.0": true} {
		eng.publish(m, published)
		us, err := m.CheckUpdates(t.Context())
		if err != nil || len(us) != 1 || us[0].Newer != newer || us[0].Unknown || us[0].Error != "" {
			t.Errorf("%s published: %+v %v", published, us, err)
		}
	}
}

// newsAsker makes a manager's clock, and asks it for news of datacc.
func newsAsker(t *testing.T, m *Manager) (ask func(step string, want DataccNews), later func(time.Duration)) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	return func(step string, want DataccNews) {
		t.Helper()
		if got, ok := m.AutoUpdate(t.Context()); got != want || ok != (want != DataccNews{}) {
			t.Fatalf("%s: %+v %v, want %+v", step, got, ok, want)
		}
	}, func(d time.Duration) { now = now.Add(d) }
}

// A new version installs itself: it opens from then on, offline and after a prune too, and is told once.
func TestNewVersionInstallsItself(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	ask, later := newsAsker(t, m)
	ask("offline", DataccNews{})
	eng.publish(m, "0.14.0", "0.15.0")
	ask("online again", DataccNews{Version: "0.15.0", Installed: true})
	if eng.ImageExists(t.Context(), "getccapps/datacc:0.15.0") || eng.ImageExists(t.Context(), "sha256:0.14.0") {
		t.Fatalf("left in the engine: %v", eng.named)
	}
	if k := m.keptDatacc(); k == nil || k.Version != "0.15.0" || k.Chosen {
		t.Fatalf("kept %+v", k)
	}
	eng.publish(m, "0.15.0", "0.16.0")
	ask("the same day, another version", DataccNews{})
	later(25 * time.Hour)
	ask("the next day", DataccNews{Version: "0.16.0", Installed: true})
	later(25 * time.Hour)
	ask("nothing new", DataccNews{})
	eng.online = nil
	clear(eng.named)
	if got := opened(t, m, eng); got != "0.16.0" {
		t.Fatalf("after a prune, offline: %s", got)
	}
}

// One told of by a Rıhtım that installed none is installed all the same.
func TestToldVersionIsInstalled(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	ask, _ := newsAsker(t, m)
	eng.publish(m, "0.15.0")
	if err := os.MkdirAll(m.KeepDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.KeepDir, "check.json"), []byte(`{"at":"2026-12-22T09:00:00Z","told":"sha256:0.15.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ask("after the update of Rıhtım", DataccNews{Version: "0.15.0", Installed: true})
}

// A version the developer chose stays: a newer one is told of, once for each.
func TestChosenVersionIsNotUpdated(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	ask, later := newsAsker(t, m)
	eng.publish(m, "0.12.0", "0.14.0", "0.15.0")
	if err := m.UseVersion(t.Context(), "0.12.0"); err != nil {
		t.Fatal(err)
	}
	pulls := len(eng.pulls)
	ask("a newer one", DataccNews{Version: "0.15.0"})
	later(25 * time.Hour)
	ask("the next day, the same version", DataccNews{})
	eng.publish(m, "0.16.0")
	later(25 * time.Hour)
	ask("another one", DataccNews{Version: "0.16.0"})
	if got := opened(t, m, eng); got != "0.12.0" || len(eng.pulls) != pulls {
		t.Fatalf("opened %s, pulled %v", got, eng.pulls[pulls:])
	}
}

// The registry's is not put over a newer one, nor over one that names no version (built here).
func TestNoStepBackByItself(t *testing.T) {
	for _, c := range []struct {
		embedded, installed string
		want                DataccNews
	}{
		{"0.14.0", "0.16.0", DataccNews{}},               // the engine's is newer
		{"0.15.0", "0.14.0", DataccNews{}},               // Rıhtım holds the newest, not loaded yet
		{"0.14.0", "dev", DataccNews{Version: "0.15.0"}}, // told, as it cannot be compared
	} {
		m, eng := versionsManager(t, c.embedded, c.installed)
		ask, _ := newsAsker(t, m)
		eng.publish(m, "0.15.0")
		ask(c.installed, c.want)
		if len(eng.pulls) != 0 {
			t.Errorf("%s: pulled %v", c.installed, eng.pulls)
		}
	}
}

// A download that fails is told of once and tried again at the next call; the one there still opens.
func TestAutoUpdateThatFails(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	ask, _ := newsAsker(t, m)
	eng.publish(m, "0.15.0")
	eng.online = nil
	ask("no download", DataccNews{Version: "0.15.0"})
	ask("again", DataccNews{})
	if got := opened(t, m, eng); got != "0.14.0" {
		t.Fatalf("opened %s", got)
	}
	eng.online = map[string]docker.ImageInfo{}
	eng.publish(m, "0.15.0")
	ask("the network is back", DataccNews{Version: "0.15.0", Installed: true})

	// No copy could be kept: it is in the engine all the same.
	m, eng = versionsManager(t, "0.14.0", "0.14.0")
	ask, _ = newsAsker(t, m)
	eng.publish(m, "0.15.0")
	eng.brokenSave = true
	ask("no copy", DataccNews{Version: "0.15.0", Installed: true})

	m.KeepDir = ""
	ask("nowhere to note it", DataccNews{})
}

// While a new version downloads by itself, a panel opens at once with the one there, and a version chosen
// meanwhile is not replaced.
func TestAutoUpdateIsInNobodysWay(t *testing.T) {
	m, eng := versionsManager(t, "0.14.0", "0.14.0")
	ask, _ := newsAsker(t, m)
	eng.publish(m, "0.12.0", "0.15.0")
	eng.onPull = func(ref string) {
		if ref != "getccapps/datacc:0.15.0" {
			return
		}
		if got := opened(t, m, eng); got != "0.14.0" {
			t.Errorf("opened %s", got)
		}
		if err := m.UseVersion(t.Context(), "0.12.0"); err != nil {
			t.Error(err)
		}
	}
	ask("one chosen meanwhile", DataccNews{})
	if got := opened(t, m, eng); got != "0.12.0" || eng.ImageExists(t.Context(), "getccapps/datacc:0.15.0") {
		t.Fatalf("opened %s, named %v", got, eng.named)
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.10.0", "0.9.9", true}, {"0.9.9", "0.10.0", false}, {"1.0.0", "1.0.0", false}, {"1.0.0", "", false}, {"dev", "1.0.0", false}} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
