package explorer

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/pull"
)

// datacc comes inside Rıhtım (tools/dataccimage) and updates itself, apart from Rıhtım (AutoUpdate).
// Three places hold a version of it: the executable, the engine, and Rıhtım's own folder, where the
// version last updated to or chosen is kept, as the engine's goes with a prune. The newest of them
// is the one opened; an older one the developer chose is, until they update.

//go:embed dataccimage
var dataccFiles embed.FS

const (
	dataccEmbedded     = "dataccimage/datacc.tar"
	dataccEmbeddedMeta = "dataccimage/datacc.json"
	dataccRecordFile   = "datacc.json"
	// dataccOldest is the oldest version that works with this Rıhtım (AUTH_TOKEN, relative paths).
	dataccOldest = "0.5.0"
	// dataccStartsWith is the first version that opens with the service's own screen (DEFAULT_ENGINE).
	dataccStartsWith = "0.13.0"
	// dataccOpensAll is the first version with a Kafka's and a NATS' screens.
	dataccOpensAll = "0.15.0"
	// dataccTakesRequests is the first version that makes a collection of a service's requests (http-open).
	dataccTakesRequests = "0.27.0"
)

// knowsKind tells of a datacc that has no screen for this kind of service: an older one was chosen, or
// loaded from a file. One that names no version is taken to be new.
func knowsKind(ctx context.Context, eng Engine, image, kind string) error {
	first := map[string]string{"kafka": dataccOpensAll, "nats": dataccOpensAll, "http": dataccTakesRequests}[kind]
	if first == "" {
		return nil
	}
	info, err := eng.ImageInfoAPI(ctx, image)
	if err != nil || info.Version == "" || !newerVersion(first, info.Version) {
		return nil
	}
	if kind == "http" {
		return fmt.Errorf("datacc %s cannot take a service's requests, %s or newer can: update it under Tools → Service UI Images", info.Version, first)
	}
	return fmt.Errorf("datacc %s has no screen for this service, %s or newer does: update it under Tools → Service UI Images", info.Version, first)
}

// DefaultKeepDir is the folder the kept version is in, next to Rıhtım's settings ("": none).
func DefaultKeepDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "tools")
}

// dataccCopy is a version of datacc Rıhtım holds a copy of.
type dataccCopy struct {
	Version string   `json:"version"`           // "" where its image names none
	ID      string   `json:"id,omitempty"`      // the engine's id of it, when it was kept
	Digests []string `json:"digests,omitempty"` // the digests it was pulled by
	File    string   `json:"file,omitempty"`    // in KeepDir
	// Chosen: the developer went to this version though a newer one was there. It stays until they
	// update.
	Chosen bool `json:"chosen,omitempty"`

	embedded bool
}

// is tells whether the engine's image is this version.
func (c *dataccCopy) is(info docker.ImageInfo) bool {
	return c.ID != "" && c.ID == info.ID || c.Version != "" && c.Version == info.Version
}

// embeddedDatacc is the version inside this build of Rıhtım (nil: built without it).
func (m *Manager) embeddedDatacc() *dataccCopy {
	b, err := fs.ReadFile(m.datacc, dataccEmbeddedMeta)
	if err != nil {
		return nil
	}
	var meta struct{ Version, Digest string }
	if json.Unmarshal(b, &meta) != nil || meta.Version == "" {
		return nil
	}
	if _, err := fs.Stat(m.datacc, dataccEmbedded); err != nil {
		return nil
	}
	c := &dataccCopy{Version: meta.Version, embedded: true}
	if meta.Digest != "" {
		c.Digests = []string{repoOf(dataccImage) + "@" + meta.Digest}
	}
	return c
}

// keptDatacc is the version in Rıhtım's folder (nil: none).
func (m *Manager) keptDatacc() *dataccCopy {
	if m.KeepDir == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(m.KeepDir, dataccRecordFile))
	if err != nil {
		return nil
	}
	var c dataccCopy
	if json.Unmarshal(b, &c) != nil || c.File == "" || c.File != filepath.Base(c.File) || !fileExists(filepath.Join(m.KeepDir, c.File)) {
		return nil
	}
	return &c
}

// keepDatacc keeps the engine's datacc in Rıhtım's folder, in place of the one kept before. The
// record is written last and names its file: one cut short leaves the earlier version whole.
func (m *Manager) keepDatacc(ctx context.Context, eng Engine, ref string, chosen bool) error {
	if m.KeepDir == "" {
		return nil
	}
	info, err := eng.ImageInfoAPI(ctx, ref)
	if err != nil {
		return err
	}
	digests, err := m.knownDigests(ctx, eng, ref)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.KeepDir, 0o700); err != nil {
		return err
	}
	c := dataccCopy{Version: info.Version, ID: info.ID, Digests: digests, Chosen: chosen, File: "datacc-" + randomHex(6) + ".tar.gz"}
	path := filepath.Join(m.KeepDir, c.File)
	if err := eng.SaveImages(ctx, []string{ref}, path, docker.Gzip, nil); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err == nil {
		err = writeWhole(filepath.Join(m.KeepDir, dataccRecordFile), b)
	}
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	old, _ := filepath.Glob(filepath.Join(m.KeepDir, "datacc-*.tar.gz"))
	for _, f := range old {
		if f != path {
			_ = os.Remove(f)
		}
	}
	return nil
}

func writeWhole(path string, b []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// forgetDatacc drops the kept version: it is not to come back over the one just installed.
func (m *Manager) forgetDatacc() {
	if m.KeepDir != "" {
		_ = os.Remove(filepath.Join(m.KeepDir, dataccRecordFile))
	}
}

// loadCopy loads a copy into the engine under datacc's name, and drops the version it replaces.
func (m *Manager) loadCopy(ctx context.Context, eng Engine, c *dataccCopy) (string, error) {
	var loaded []string
	return m.replaceDatacc(ctx, eng, func() (string, error) {
		var err error
		path := dataccEmbedded
		if c.embedded {
			f, oerr := m.datacc.Open(dataccEmbedded)
			if oerr != nil {
				return "", oerr
			}
			defer f.Close()
			loaded, err = eng.ImageLoad(ctx, f)
		} else {
			path = filepath.Join(m.KeepDir, c.File)
			loaded, err = loadArchive(ctx, eng, path)
		}
		if err != nil {
			return "", fmt.Errorf("load datacc %s: %w", c.Version, err)
		}
		return m.resolveLoadedOn(eng, dataccImage, path, loaded)
	})
}

// replaceDatacc runs what puts another image under datacc's name, then removes the one it took the
// name from, where nothing names it any more (a container that runs it keeps it).
func (m *Manager) replaceDatacc(ctx context.Context, eng Engine, put func() (string, error)) (string, error) {
	before, berr := eng.ImageInfoAPI(ctx, dataccImage)
	ref, err := put()
	if err != nil || berr != nil {
		return ref, err
	}
	now, err := eng.ImageInfoAPI(ctx, ref)
	if err != nil || now.ID == before.ID {
		return ref, nil
	}
	if left, err := eng.ImageInfoAPI(ctx, before.ID); err == nil && len(left.Tags) == 0 {
		_ = eng.RemoveImageAPI(ctx, before.ID, false)
	}
	return ref, nil
}

// installedDatacc is the engine's datacc and what it says of itself.
func (m *Manager) installedDatacc(ctx context.Context, eng Engine) (string, docker.ImageInfo, bool) {
	m.mu.Lock()
	other := m.resolved[dataccImage]
	m.mu.Unlock()
	for _, ref := range []string{dataccImage, other} {
		if ref == "" {
			continue
		}
		if info, err := eng.ImageInfoAPI(ctx, ref); err == nil {
			return ref, info, true
		}
	}
	return "", docker.ImageInfo{}, false
}

// wantedDatacc are Rıhtım's own copies to open, the first that loads: the version chosen, else the
// newest.
func (m *Manager) wantedDatacc() []*dataccCopy {
	kept, embedded := m.keptDatacc(), m.embeddedDatacc()
	switch {
	case kept == nil && embedded == nil:
		return nil
	case kept == nil:
		return []*dataccCopy{embedded}
	case embedded == nil:
		return []*dataccCopy{kept}
	case !kept.Chosen && newerVersion(embedded.Version, kept.Version):
		return []*dataccCopy{embedded, kept}
	}
	return []*dataccCopy{kept, embedded}
}

// ensureDatacc makes sure the engine has the datacc to open. say tells what is being done, pulling
// how a pull goes. The image's lock is held.
func (m *Manager) ensureDatacc(ctx context.Context, eng Engine, say func(string), pulling func(PullStatus)) (string, error) {
	ref, info, have := m.installedDatacc(ctx, eng)
	copies := m.wantedDatacc()
	if have && len(copies) > 0 {
		c := copies[0]
		if c.is(info) {
			return ref, nil
		}
		if !c.Chosen && !newerVersion(c.Version, info.Version) {
			// Pulled or loaded without Rıhtım, and newer (or it names no version): it is opened, and
			// kept as an update is.
			if newerVersion(info.Version, c.Version) {
				_ = m.keepDatacc(ctx, eng, ref, false)
			}
			return ref, nil
		}
	}
	if have && len(copies) == 0 {
		return ref, nil
	}
	archive := m.archive(dataccArchive)
	// An archive next to Rıhtım comes before the embedded version, not before one updated to.
	if archive != "" && (len(copies) == 0 || !have && copies[0].embedded && len(copies) == 1) {
		say("Loading " + dataccImage + " from " + filepath.Base(archive) + "…")
		loaded, err := loadArchive(ctx, eng, archive)
		if err == nil {
			ref, err = m.resolveLoadedOn(eng, dataccImage, archive, loaded)
		}
		if err == nil {
			return ref, nil
		}
		if len(copies) == 0 {
			return "", fmt.Errorf("load %s: %w", archive, err)
		}
	}
	var failed error
	for _, c := range copies {
		say(strings.TrimSpace("Loading datacc "+c.Version) + "…")
		got, err := m.loadCopy(ctx, eng, c)
		if err == nil {
			return got, nil
		}
		failed = errors.Join(failed, err)
		if have {
			return ref, nil // the engine's own still opens
		}
	}
	say("No image archive found, pulling " + dataccImage + "…")
	if err := m.pull(ctx, eng, dataccImage, pulling); err != nil {
		return "", errors.Join(fmt.Errorf("the engine has no %s and %s was not found next to Rıhtım (offline install: put it there): %w", dataccImage, dataccArchive, err), failed)
	}
	_ = m.keepDatacc(ctx, eng, dataccImage, false)
	return dataccImage, nil
}

// updateDatacc gets the newest version from the registry, to be opened from now on.
func (m *Manager) updateDatacc(ctx context.Context, eng Engine) error {
	lock := m.loadLock(dataccImage)
	lock.Lock()
	defer lock.Unlock()
	return m.install(ctx, eng, false, func() (string, error) {
		if err := m.pull(ctx, eng, dataccImage, nil); err != nil {
			return "", err
		}
		// A registry's mirror (Docker's registry-mirrors, a Nexus proxy) can serve an older "latest"
		// for hours: the newest version is then pulled by its number.
		info, err := eng.ImageInfoAPI(ctx, dataccImage)
		if err != nil {
			return "", err
		}
		if versions, err := m.publishedVersions(ctx); err == nil && newerVersion(versions[0], info.Version) {
			if err := m.pullVersion(ctx, eng, versions[0]); err != nil {
				return "", fmt.Errorf("the registry gave datacc %s, and %s could not be pulled: %w", info.Version, versions[0], err)
			}
		}
		return dataccImage, nil
	})
}

// pullVersion pulls a version by its number and puts it under datacc's name.
func (m *Manager) pullVersion(ctx context.Context, eng Engine, version string) error {
	ref := repoOf(dataccImage) + ":" + version
	had := eng.ImageExists(ctx, ref)
	if err := m.pull(ctx, eng, ref, nil); err != nil {
		return err
	}
	if err := eng.ImageTag(ctx, ref, dataccImage); err != nil {
		return err
	}
	if !had {
		_ = eng.RemoveImageAPI(ctx, ref, false) // the name alone: datacc's own is on it
	}
	return nil
}

// install puts a version in the engine and keeps it in Rıhtım's folder.
func (m *Manager) install(ctx context.Context, eng Engine, chosen bool, put func() (string, error)) error {
	ref, err := m.replaceDatacc(ctx, eng, put)
	if err != nil {
		return err
	}
	if err := m.keepDatacc(ctx, eng, ref, chosen); err != nil {
		m.forgetDatacc()
		return fmt.Errorf("datacc is installed, but Rıhtım could not keep a copy of it: %w", err)
	}
	return nil
}

// UseVersion makes a version of datacc the one opened: the embedded one from inside Rıhtım, another
// from the registry. An older one stays until the developer updates.
func (m *Manager) UseVersion(ctx context.Context, version string) error {
	if _, ok := versionOf(version); !ok {
		return fmt.Errorf("%q is not a version", version)
	}
	if newerVersion(dataccOldest, version) {
		return fmt.Errorf("datacc %s does not work with this Rıhtım: it needs %s or later", version, dataccOldest)
	}
	eng, err := m.Engine()
	if err != nil {
		return err
	}
	lock := m.loadLock(dataccImage)
	lock.Lock()
	defer lock.Unlock()
	kept, embedded := m.keptDatacc(), m.embeddedDatacc()
	_, info, have := m.installedDatacc(ctx, eng)
	if embedded != nil && embedded.Version == version {
		// A step back only where a newer one is here: otherwise the next Rıhtım's may take its place.
		back := have && newerVersion(info.Version, version) || kept != nil && newerVersion(kept.Version, version)
		return m.install(ctx, eng, back, func() (string, error) { return m.loadCopy(ctx, eng, embedded) })
	}
	if kept != nil && kept.Version == version {
		return m.install(ctx, eng, true, func() (string, error) { return m.loadCopy(ctx, eng, kept) })
	}
	return m.install(ctx, eng, true, func() (string, error) {
		return dataccImage, m.pullVersion(ctx, eng, version)
	})
}

// DataccVersion is a version the developer can choose.
type DataccVersion struct {
	Version  string `json:"version"`
	Current  bool   `json:"current,omitempty"`  // the one opened
	Embedded bool   `json:"embedded,omitempty"` // inside this Rıhtım: needs no internet
	Kept     bool   `json:"kept,omitempty"`     // in Rıhtım's folder: neither
	Newest   bool   `json:"newest,omitempty"`   // the registry's newest: choosing it is an update
	// Unsupported: this Rıhtım cannot open it. PostgresFirst: it opens with PostgreSQL's screen,
	// whichever service was opened.
	Unsupported   bool `json:"unsupported,omitempty"`
	PostgresFirst bool `json:"postgresFirst,omitempty"`
}

// DataccVersions are the versions there are, newest first.
type DataccVersions struct {
	Versions []DataccVersion `json:"versions"`
	// Error: the registry could not be asked (offline): only the versions at hand are listed.
	Error string `json:"error,omitempty"`
}

// Versions lists the published versions of datacc, and those at hand.
func (m *Manager) Versions(ctx context.Context) (DataccVersions, error) {
	eng, err := m.Engine()
	if err != nil {
		return DataccVersions{}, err
	}
	byName := map[string]*DataccVersion{}
	at := func(v string) *DataccVersion {
		if byName[v] == nil {
			byName[v] = &DataccVersion{Version: v, Unsupported: newerVersion(dataccOldest, v), PostgresFirst: newerVersion(dataccStartsWith, v)}
		}
		return byName[v]
	}
	var out DataccVersions
	published, err := m.publishedVersions(ctx)
	if err != nil {
		out.Error = firstLine(err.Error())
	}
	for _, v := range published {
		at(v)
	}
	if len(published) > 0 {
		at(published[0]).Newest = true
	}
	if c := m.embeddedDatacc(); c != nil {
		at(c.Version).Embedded = true
	}
	if c := m.keptDatacc(); c != nil && c.Version != "" {
		at(c.Version).Kept = true
	}
	if v := m.currentVersion(ctx, eng); v != "" {
		at(v).Current = true
	}
	out.Versions = make([]DataccVersion, 0, len(byName))
	for _, v := range byName {
		out.Versions = append(out.Versions, *v)
	}
	sort.Slice(out.Versions, func(i, j int) bool { return newerVersion(out.Versions[i].Version, out.Versions[j].Version) })
	return out, nil
}

// currentVersion is the version that opens now ("": it names none, or none is at hand).
func (m *Manager) currentVersion(ctx context.Context, eng Engine) string {
	copies := m.wantedDatacc()
	_, info, have := m.installedDatacc(ctx, eng)
	if len(copies) > 0 && (!have || copies[0].Chosen || newerVersion(copies[0].Version, info.Version)) {
		return copies[0].Version
	}
	return info.Version
}

// publishedVersions are the registry's versions, newest first, from the first of the pulls'
// registries that lists them.
func (m *Manager) publishedVersions(ctx context.Context) ([]string, error) {
	var errs []error
	for _, c := range m.Pulls.Plan(dataccImage).Candidates {
		tags, err := m.tags(ctx, repoOf(c.Ref))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", pull.RegistryLabel(c.Registry), err))
			continue
		}
		var out []string
		for _, t := range tags.Tags {
			if _, ok := versionOf(t.Name); ok {
				out = append(out, t.Name)
			}
		}
		if len(out) > 0 {
			slices.SortFunc(out, func(a, b string) int {
				if newerVersion(a, b) {
					return -1
				}
				return 1
			})
			return out, nil
		}
		errs = append(errs, fmt.Errorf("%s lists no version of it", pull.RegistryLabel(c.Registry)))
	}
	return nil, errors.Join(errs...)
}

// knownDigests are the digests of the engine's datacc: its own, and those of Rıhtım's copy of the
// same version, as an engine may keep none of an image loaded from a file.
func (m *Manager) knownDigests(ctx context.Context, eng Engine, ref string) ([]string, error) {
	info, err := eng.ImageInfoAPI(ctx, ref)
	if err != nil {
		return nil, err
	}
	digests := info.Digests
	for _, c := range []*dataccCopy{m.keptDatacc(), m.embeddedDatacc()} {
		if c != nil && c.is(info) {
			for _, d := range c.Digests {
				if !slices.Contains(digests, d) {
					digests = append(digests, d)
				}
			}
		}
	}
	return digests, nil
}

// --- the daily check: datacc updates itself ---------------------------------------------------------

const checkEvery = 24 * time.Hour

// checked is the last time the registry answered, and the version the developer was last told of.
type checked struct {
	At   time.Time `json:"at"`
	Told string    `json:"told,omitempty"` // its digest
}

// DataccNews is what the daily check has to tell the developer.
type DataccNews struct {
	Version string `json:"version"` // "" where it could not be read
	// Installed: it opens from now on. Otherwise it is only out: the developer chose the version that
	// opens, or it could not be installed.
	Installed bool `json:"installed"`
}

// AutoUpdate looks for a newer datacc, at most once a day, and installs it; false where there is
// nothing to tell. A version the developer chose stays: they are told of a newer one, once for each. A
// registry that does not answer is asked again at the next call, as is a download that failed.
func (m *Manager) AutoUpdate(ctx context.Context) (DataccNews, bool) {
	if m.KeepDir == "" {
		return DataccNews{}, false
	}
	path := filepath.Join(m.KeepDir, "check.json")
	var last checked
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &last)
	}
	now := m.now()
	if since := now.Sub(last.At); since >= 0 && since < checkEvery {
		return DataccNews{}, false
	}
	note := func() bool {
		b, _ := json.Marshal(last)
		return os.MkdirAll(m.KeepDir, 0o700) == nil && writeWhole(path, b) == nil
	}
	eng, err := m.Engine()
	if err != nil {
		return DataccNews{}, false
	}
	asking, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	u, ok := m.dataccUpdate(asking)
	if !ok {
		return DataccNews{}, false
	}
	news := DataccNews{}
	done := true // not to be looked at again today
	if u.Newer {
		if versions, err := m.publishedVersions(asking); err == nil {
			news.Version = versions[0]
		}
		switch m.updatable(asking, eng, news.Version) {
		case upToDate:
			u.Newer = false
		case installable:
			installed, err := m.installVersion(ctx, eng, news.Version)
			if installed {
				last.At, last.Told = now, u.Remote
				note()
				return DataccNews{Version: news.Version, Installed: true}, true
			}
			done = err == nil
			u.Newer = err != nil // no error: changed by the developer meanwhile
		}
	}
	tell := u.Newer && u.Remote != last.Told
	if done {
		last.At = now
	}
	if tell {
		last.Told = u.Remote
	}
	if !note() || !tell {
		return DataccNews{}, false // where it cannot be noted, it would be told every hour
	}
	return news, true
}

// dataccUpdate is what the registry says of the engine's datacc; false where there is none, or no answer.
func (m *Manager) dataccUpdate(ctx context.Context) (ToolUpdate, bool) {
	updates, err := m.CheckUpdates(ctx)
	if err != nil {
		return ToolUpdate{}, false
	}
	for _, u := range updates {
		if u.Image == dataccImage && u.Error == "" {
			return u, true
		}
	}
	return ToolUpdate{}, false
}

type updatability int

const (
	upToDate    updatability = iota // the one that opens is as new
	installable                     // may take its place without asking
	theirs                          // the developer's to decide: chosen, or not comparable
)

// updatable tells whether a published version may take the place of the one that opens now.
func (m *Manager) updatable(ctx context.Context, eng Engine, version string) updatability {
	if kept := m.keptDatacc(); kept != nil && kept.Chosen {
		return theirs
	}
	current := m.currentVersion(ctx, eng)
	_, known := versionOf(current)
	_, published := versionOf(version)
	switch {
	case !known || !published:
		return theirs
	case newerVersion(version, current):
		return installable
	}
	return upToDate
}

// installVersion downloads a version by its number, and only then takes datacc's lock and name: panels
// open meanwhile. It installs none where the developer changed the version meanwhile.
func (m *Manager) installVersion(ctx context.Context, eng Engine, version string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	ref := repoOf(dataccImage) + ":" + version
	had := eng.ImageExists(ctx, ref)
	if err := m.pull(ctx, eng, ref, nil); err != nil {
		return false, err
	}
	lock := m.loadLock(dataccImage)
	lock.Lock()
	defer lock.Unlock()
	if !had {
		defer func() { _ = eng.RemoveImageAPI(ctx, ref, false) }() // the name alone, where datacc's own is on it
	}
	if m.updatable(ctx, eng, version) != installable {
		return false, nil
	}
	err := m.install(ctx, eng, false, func() (string, error) { return dataccImage, eng.ImageTag(ctx, ref, dataccImage) })
	if err != nil && m.currentVersion(ctx, eng) == version {
		err = nil // it opens; only the copy could not be kept
	}
	return err == nil, err
}

// --- versions ---------------------------------------------------------------------------------------

var versionForm = regexp.MustCompile(`^(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

func versionOf(s string) ([3]int, bool) {
	var v [3]int
	p := versionForm.FindStringSubmatch(s)
	if p == nil {
		return v, false
	}
	for i := range v {
		v[i], _ = strconv.Atoi(p[i+1])
	}
	return v, true
}

// newerVersion tells whether a is a later version than b; false where either is no version.
func newerVersion(a, b string) bool {
	x, okx := versionOf(a)
	y, oky := versionOf(b)
	return okx && oky && slices.Compare(x[:], y[:]) > 0
}

// repoOf is an image's name without its tag.
func repoOf(image string) string { return image[:strings.LastIndex(image, ":")] }
