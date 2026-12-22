package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

// ImageMeta is what the Containers screen shows of a container's image: when it was built, and the
// digests it was pulled by (none: built here, it has no registry to compare with).
type ImageMeta struct {
	Ref         string   `json:"ref"`
	ID          string   `json:"id"`
	Created     string   `json:"created"`
	RepoDigests []string `json:"repoDigests"`
	Error       string   `json:"error,omitempty"`
}

// ImageMetas inspects each image reference (as containers name it: nginx:1.27, a bare id, …).
func ImageMetas(ctx context.Context, refs []string) map[string]ImageMeta {
	out := map[string]ImageMeta{}
	var mu sync.Mutex
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, ref := range uniq(refs) {
		wg.Add(1)
		sem <- struct{}{}
		go func(ref string) {
			defer wg.Done()
			defer func() { <-sem }()
			m := ImageMeta{Ref: ref}
			text, err := Inspect(ctx, "image", ref)
			if err == nil {
				m, err = parseImageMeta(ref, text)
			}
			if err != nil {
				m.Error = err.Error()
			}
			mu.Lock()
			out[ref] = m
			mu.Unlock()
		}(ref)
	}
	wg.Wait()
	return out
}

// parseImageMeta reads docker image inspect's JSON: an object (the API's) or an array of one (the CLI's).
func parseImageMeta(ref, text string) (ImageMeta, error) {
	var one struct {
		ID          string   `json:"Id"`
		Created     string   `json:"Created"`
		RepoDigests []string `json:"RepoDigests"`
	}
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "[") {
		var arr []json.RawMessage
		if err := json.Unmarshal([]byte(text), &arr); err != nil {
			return ImageMeta{Ref: ref}, err
		}
		if len(arr) == 0 {
			return ImageMeta{Ref: ref}, fmt.Errorf("no such image: %s", ref)
		}
		text = string(arr[0])
	}
	if err := json.Unmarshal([]byte(text), &one); err != nil {
		return ImageMeta{Ref: ref}, err
	}
	return ImageMeta{Ref: ref, ID: one.ID, Created: one.Created, RepoDigests: one.RepoDigests}, nil
}

// ImageUpdate tells whether the registry has another image under the reference's tag than the one
// here.
type ImageUpdate struct {
	Ref     string `json:"ref"`
	Local   string `json:"local,omitempty"`  // the digest it was pulled by
	Remote  string `json:"remote,omitempty"` // the tag's digest in the registry now
	Newer   bool   `json:"newer"`
	Built   bool   `json:"built,omitempty"` // built here: no registry to compare with
	Checked string `json:"checked"`
	Error   string `json:"error,omitempty"`
	// Registry is where the digest was asked, where the app routes it (Nexus for a Docker Hub
	// image; "docker.io": Docker Hub).
	Registry string `json:"registry,omitempty"`
}

// remoteDigest asks the registry for the tag's digest (the manifest list's, as a pull records it).
// buildx's imagetools reads it with docker's own credentials, without pulling anything.
var remoteDigest = func(ctx context.Context, ref string) (string, error) {
	out, err := run.Output(ctx, "", "docker", "buildx", "imagetools", "inspect", ref)
	if err != nil {
		return "", err
	}
	return parseImagetoolsDigest(out)
}

// digestAsker, where it is set (SetDigestAsker), asks the registries Rıhtım pulls from, through the
// engine, rather than buildx.
var digestAsker func(ctx context.Context, ref string) (registry, digest string, err error)

// SetDigestAsker has update checks ask f (internal/pull's Digest): the registry a pull would go to,
// with its login, and no buildx needed.
func SetDigestAsker(f func(ctx context.Context, ref string) (registry, digest string, err error)) {
	digestAsker = f
}

func parseImagetoolsDigest(out string) (string, error) {
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "Digest") {
			if d := strings.TrimSpace(v); strings.HasPrefix(d, "sha256:") {
				return d, nil
			}
		}
	}
	return "", fmt.Errorf("the registry did not name a digest")
}

// CheckImageUpdate compares the image's digests here with the registry's for its tag.
func CheckImageUpdate(ctx context.Context, ref string, meta ImageMeta) ImageUpdate {
	u := ImageUpdate{Ref: ref, Checked: time.Now().UTC().Format(time.RFC3339)}
	if meta.Error != "" {
		u.Error = meta.Error
		return u
	}
	if strings.HasPrefix(ref, "sha256:") || len(meta.RepoDigests) == 0 {
		u.Built = true
		return u
	}
	repo := repoOf(ref)
	for _, d := range meta.RepoDigests {
		name, digest, ok := strings.Cut(d, "@")
		if ok && (u.Local == "" || sameRepo(name, repo)) {
			u.Local = digest
		}
	}
	var remote string
	var err error
	if ask := digestAsker; ask != nil {
		u.Registry, remote, err = ask(ctx, ref)
	} else {
		remote, err = remoteDigest(ctx, ref)
	}
	if err != nil {
		u.Error = firstLineOf(err.Error())
		return u
	}
	u.Remote = remote
	u.Newer = true
	for _, d := range meta.RepoDigests {
		if strings.HasSuffix(d, "@"+remote) {
			u.Newer = false
		}
	}
	return u
}

// repoOf is a reference without its tag or digest: nginx:1.27 → nginx, host:5000/a/b:t → host:5000/a/b.
func repoOf(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	return ref
}

// sameRepo compares names as docker spells them: nginx is docker.io/library/nginx.
func sameRepo(a, b string) bool {
	norm := func(s string) string {
		s = strings.TrimPrefix(s, "docker.io/")
		s = strings.TrimPrefix(s, "index.docker.io/")
		return strings.TrimPrefix(s, "library/")
	}
	return norm(a) == norm(b)
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func uniq(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
