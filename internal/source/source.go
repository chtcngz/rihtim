// Package source prepares what a service's image is built from: a ref's latest commit, fetched
// into the repository's checkout and exported clean under .rihtim/src/<service>, or the checkout's
// working tree as it is. The checkout's own branch and files are never touched.
package source

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/chtcngz/rihtim/internal/run"
)

// WorkingTree is the ref that builds the checkout's files as they are, uncommitted changes included.
const WorkingTree = "."

// Info is what an image was last prepared from; the build labels the image with Ref and Revision.
type Info struct {
	// The build context: the export, or the checkout for the working tree.
	Context  string `json:"context"`
	Ref      string `json:"ref"`
	Commit   string `json:"commit,omitempty"`
	Revision string `json:"revision"`
}

func srcDir(root string) string {
	return filepath.Join(root, ".rihtim", "src")
}

func infoPath(root, service string) string {
	return filepath.Join(srcDir(root), service+".json")
}

// ReadInfo is the last preparation of a service, if there was one.
func ReadInfo(root, service string) (Info, bool) {
	var info Info
	data, err := os.ReadFile(infoPath(root, service))
	if err != nil || json.Unmarshal(data, &info) != nil || info.Context == "" {
		return Info{}, false
	}
	if _, err := os.Stat(info.Context); err != nil {
		return Info{}, false
	}
	return info, true
}

// Request names what to prepare.
type Request struct {
	Root    string // the workspace (rihtim.yaml's directory)
	Service string
	RepoDir string // the checkout
	Ref     string
	// A directory inside the repository to build in, "" for its root.
	Context string
}

// Prepare fetches and exports req.Ref, or takes the working tree for ".", and records it.
func Prepare(ctx context.Context, req Request, log io.Writer) (Info, error) {
	git := func(args ...string) (string, error) {
		out, err := run.Output(ctx, req.RepoDir, "git", args...)
		return strings.TrimSpace(out), err
	}
	if _, err := git("rev-parse", "--git-dir"); err != nil {
		return Info{}, fmt.Errorf("%s: no git checkout at %s (repos.*.dir in rihtim.yaml, or its variable in .env)", req.Service, req.RepoDir)
	}

	var info Info
	if req.Ref == WorkingTree {
		head, err := git("rev-parse", "--short=12", "HEAD")
		if err != nil {
			return Info{}, err
		}
		if status, _ := git("status", "--porcelain"); status != "" {
			head += "+changes"
		}
		branch, _ := git("branch", "--show-current")
		info = Info{Context: req.RepoDir, Ref: "working tree (" + branch + ")", Revision: head}
		fmt.Fprintf(log, "%s: building the working tree of %s at %s\n", req.Service, req.RepoDir, head)
	} else {
		commit, err := fetch(ctx, git, req, log)
		if err != nil {
			return Info{}, err
		}
		dst := filepath.Join(srcDir(req.Root), req.Service)
		if last, ok := ReadInfo(req.Root, req.Service); !ok || last.Commit != commit || last.Context != filepath.Join(dst, filepath.FromSlash(req.Context)) {
			if err := export(ctx, req.RepoDir, commit, dst); err != nil {
				return Info{}, fmt.Errorf("%s: exporting %s: %w", req.Service, commit[:12], err)
			}
		}
		info = Info{Context: dst, Ref: req.Ref, Commit: commit, Revision: commit[:12]}
		fmt.Fprintf(log, "%s: building %s at %s\n", req.Service, req.Ref, info.Revision)
	}
	if req.Context != "" {
		info.Context = filepath.Join(info.Context, filepath.FromSlash(req.Context))
	}
	data, _ := json.MarshalIndent(info, "", "  ")
	if err := os.MkdirAll(srcDir(req.Root), 0o755); err != nil {
		return Info{}, err
	}
	return info, os.WriteFile(infoPath(req.Root, req.Service), data, 0o644)
}

// fetch brings the ref's latest commit from origin. Without origin (offline, say) a ref the checkout
// already has is built as it is there, with a warning.
func fetch(ctx context.Context, git func(...string) (string, error), req Request, log io.Writer) (string, error) {
	origin, _ := git("remote", "get-url", "origin")
	fmt.Fprintf(log, "%s: fetching %s from %s\n", req.Service, req.Ref, origin)
	if _, err := git("fetch", "--quiet", "--no-tags", "origin", req.Ref); err == nil {
		return git("rev-parse", "FETCH_HEAD")
	} else if commit, local := git("rev-parse", "--verify", "--quiet", req.Ref+"^{commit}"); local == nil {
		fmt.Fprintf(log, "%s: WARNING: cannot fetch %s (%v); building the checkout's own %s at %.12s\n", req.Service, req.Ref, err, req.Ref, commit)
		return commit, nil
	} else {
		return "", fmt.Errorf("%s: cannot fetch %s: %w", req.Service, req.Ref, err)
	}
}

// export writes a commit's files to dst, replacing what was there. git archive does what a checkout
// would do to line endings, so they are forced to the repository's own: a Windows checkout with
// core.autocrlf would otherwise hand CRLF scripts to a Linux build.
func export(ctx context.Context, repo, commit, dst string) error {
	tmp := dst + ".tmp"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	cmd := run.Command(ctx, "git", "-c", "core.autocrlf=false", "-c", "core.eol=lf", "archive", "--format=tar", commit)
	cmd.Dir = repo
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	extractErr := extract(stdout, tmp)
	// Drain whatever extract left, so git does not block on a full pipe.
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		return run.Error("git", []string{"archive", commit}, err, stderr.String())
	}
	if extractErr != nil {
		return extractErr
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func extract(r io.Reader, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.FromSlash(strings.TrimPrefix(h.Name, "./"))
		if name == "" || name == "." {
			continue
		}
		if !filepath.IsLocal(name) {
			return fmt.Errorf("unsafe path in archive: %s", h.Name)
		}
		target := filepath.Join(dst, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := writeEntry(target, tr, os.FileMode(h.Mode)&0o755|0o644); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			// Windows without developer mode cannot create links: the file is left out, which a
			// Maven build does not miss.
			_ = os.Symlink(h.Linkname, target)
		}
		// pax_global_header (the commit id) and anything else is skipped.
	}
}

func writeEntry(path string, r io.Reader, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Branches lists origin's branches, as origin has them now; a checkout without origin, its own.
func Branches(ctx context.Context, repoDir string) ([]string, error) {
	if remotes, err := run.Output(ctx, repoDir, "git", "remote"); err == nil && !hasLine(remotes, "origin") {
		out, err := run.Output(ctx, repoDir, "git", "for-each-ref", "--format=%(refname:short)", "refs/heads")
		if err != nil {
			return nil, err
		}
		return strings.Fields(out), nil
	}
	out, err := run.Output(ctx, repoDir, "git", "ls-remote", "--heads", "origin")
	if err != nil {
		return nil, err
	}
	var branches []string
	for _, line := range strings.Split(out, "\n") {
		if _, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			branches = append(branches, strings.TrimPrefix(ref, "refs/heads/"))
		}
	}
	return branches, nil
}

func hasLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}
