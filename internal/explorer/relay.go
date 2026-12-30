package explorer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

// The image of the chaos tests' relay (cmd/relay) is Rıhtım's own: it comes inside the executable
// (tools/relayimage), never from a registry, so it is always of the app's version.
const (
	relayRepo    = "rihtim.local/relay"
	relayImage   = relayRepo
	relayArchive = "relayimage/relay.tar.gz"
	// The same for the other processor than this computer's: a server's may be that.
	relayOther = "relayimage/relay-other.tar.gz"
)

//go:embed relayimage
var relayFiles embed.FS

var relayRef = regexp.MustCompile(`^rihtim\.local/relay:[a-f0-9]{64}$`)

// RelayImage makes sure the engine has the relay's image, and names it (internal/lab).
func (m *Manager) RelayImage(ctx context.Context) (string, error) {
	eng, err := m.Engine()
	if err != nil {
		return "", err
	}
	lock := m.loadLock(relayImage)
	lock.Lock()
	defer lock.Unlock()
	return m.ensureRelay(ctx, eng)
}

// ensureRelay makes sure the engine has this version's relay, and drops the ones earlier versions
// of Rıhtım left (one still running, another Rıhtım's, is kept by the engine).
func (m *Manager) ensureRelay(ctx context.Context, eng Engine) (string, error) {
	archive := relayArchive
	if e, ok := eng.(interface{ OtherProcessor(context.Context) bool }); ok && e.OtherProcessor(ctx) {
		archive = relayOther
	}
	ref, err := relayVersion(m.relay, archive)
	if err != nil {
		return "", err
	}
	if eng.ImageExists(ctx, ref) {
		return ref, nil
	}
	f, err := m.relay.Open(archive)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	if _, err := eng.ImageLoad(ctx, gz); err != nil {
		return "", fmt.Errorf("load the relay: %w", err)
	}
	if !eng.ImageExists(ctx, ref) {
		return "", errors.New("the engine did not keep the relay's image")
	}
	dropImages(ctx, eng, relayRepo, ref)
	return ref, nil
}

// kafkaRepo held Rıhtım's own Kafka screen up to 0.43: datacc shows a Kafka now.
const kafkaRepo = "rihtim.local/kafka-agent"

var builtTag = regexp.MustCompile(`:[a-f0-9]{64}$`)

// dropImages removes the images Rıhtım loaded under a name of its own, but the one to keep. One a
// container still has (another Rıhtım's) is kept by the engine.
func dropImages(ctx context.Context, eng Engine, repo, keep string) {
	tags, err := eng.ImageTags(ctx, repo)
	if err != nil {
		return
	}
	for _, old := range tags {
		if old != keep && strings.HasPrefix(old, repo+":") && builtTag.MatchString(old) {
			_ = eng.RemoveImageAPI(ctx, old, false)
		}
	}
}

// relayVersion is the image the archive holds. The packager writes the manifest first, so this
// reads only its start.
func relayVersion(files fs.FS, archive string) (string, error) {
	f, err := files.Open(archive)
	if err != nil {
		return "", errors.New("this build of Rıhtım has no relay in it: run go run ./tools/relayimage and build the app again")
	}
	defer f.Close()
	invalid := errors.New("the relay's image is damaged: run go run ./tools/relayimage and build the app again")
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", invalid
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	var manifest []struct{ RepoTags []string }
	if err != nil || h.Name != "manifest.json" || h.Size > 8192 || json.NewDecoder(tr).Decode(&manifest) != nil || len(manifest) != 1 || len(manifest[0].RepoTags) != 1 || !relayRef.MatchString(manifest[0].RepoTags[0]) {
		return "", invalid
	}
	return manifest[0].RepoTags[0], nil
}
