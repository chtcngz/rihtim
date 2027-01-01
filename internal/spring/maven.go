package spring

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// central is where Maven's public libraries are.
var central = "https://repo1.maven.org/maven2"

// localRepository is Maven's own store on this computer: what the developer built with is there.
var localRepository = func() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".m2", "repository")
}

type artifact struct{ group, name, version string }

func (a artifact) path(ext string) string {
	return strings.ReplaceAll(a.group, ".", "/") + "/" + a.name + "/" + a.version + "/" + a.name + "-" + a.version + ext
}

// Versions and names become parts of a path.
var plainName = regexp.MustCompile(`^[A-Za-z0-9][\w.+-]*$`)

func (a artifact) plain() bool {
	return plainName.MatchString(a.group) && plainName.MatchString(a.name) && plainName.MatchString(a.version)
}

const (
	jarLimit  = 32 << 20
	mostFiles = 60
)

// Fetch puts the Actuator of a Spring Boot version in dir, alone, with what it needs of the libraries the
// app does not have.
func Fetch(ctx context.Context, version string, have []string, dir string, out io.Writer) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	_, err := collect(ctx, actuatorParts(version), false, have, dir, out)
	return err
}

func actuatorParts(version string) []artifact {
	return []artifact{{"org.springframework.boot", "spring-boot-starter-actuator", version}}
}

// jarVersion is the version of a library in the name of its file: name-1.2.jar, not name-more-1.2.jar.
func jarVersion(file, name string) string {
	rest, ok := strings.CutPrefix(strings.TrimSuffix(file, ".jar"), name+"-")
	if !ok || rest == "" || rest[0] < '0' || rest[0] > '9' {
		return ""
	}
	return rest
}

func majorOf(version string) string {
	major, _, _ := strings.Cut(version, ".")
	return major
}

// collect puts libraries in dir and gives the names of their files. pinned: the list is whole, and another
// major version of one is another library; else what they need comes too. What the app has is left out, what
// is in dir already is used.
func collect(ctx context.Context, queue []artifact, pinned bool, have []string, dir string, out io.Writer) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	find := func(list []string, a artifact) (string, string) {
		for _, file := range list {
			if v := jarVersion(file, a.name); v != "" && (!pinned || majorOf(v) == majorOf(a.version)) {
				return file, v
			}
		}
		return "", ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var there, files []string
	for _, e := range entries {
		there = append(there, e.Name())
	}
	seen := map[string]bool{}
	for _, a := range queue {
		seen[a.name] = true
	}
	for i := 0; i < len(queue); i++ {
		a := queue[i]
		if !a.plain() || i > mostFiles {
			return nil, fmt.Errorf("unexpected library: %s:%s:%s", a.group, a.name, a.version)
		}
		if file, _ := find(have, a); pinned && file != "" {
			continue
		}
		file, version := find(there, a)
		if file != "" {
			a.version = version
		}
		var pom []byte
		if !pinned {
			if pom, err = get(ctx, a.path(".pom"), 4<<20); err != nil {
				return nil, err
			}
		}
		if file == "" {
			jar, err := get(ctx, a.path(".jar"), jarLimit)
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(out, "%s %s\n", a.name, a.version)
			file = a.name + "-" + a.version + ".jar"
			if err := os.WriteFile(filepath.Join(dir, file), jar, 0o644); err != nil {
				return nil, err
			}
		}
		files = append(files, file)
		if pinned {
			continue
		}
		needs, err := dependencies(pom)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", a.name, err)
		}
		for _, d := range needs {
			if file, _ := find(have, d); !seen[d.name] && file == "" {
				seen[d.name] = true
				queue = append(queue, d)
			}
		}
	}
	return files, nil
}

// dependencies are what a library needs to run. The ones used here write their versions out.
func dependencies(pom []byte) ([]artifact, error) {
	var p struct {
		Dependencies []struct {
			GroupID    string `xml:"groupId"`
			ArtifactID string `xml:"artifactId"`
			Version    string `xml:"version"`
			Scope      string `xml:"scope"`
			Optional   string `xml:"optional"`
		} `xml:"dependencies>dependency"`
	}
	if err := xml.Unmarshal(pom, &p); err != nil {
		return nil, err
	}
	var out []artifact
	for _, d := range p.Dependencies {
		if d.Optional == "true" || d.Scope != "" && d.Scope != "compile" && d.Scope != "runtime" {
			continue
		}
		out = append(out, artifact{strings.TrimSpace(d.GroupID), strings.TrimSpace(d.ArtifactID), strings.TrimSpace(d.Version)})
	}
	return out, nil
}

// get reads a library's file from this computer's Maven store, else from Maven Central.
func get(ctx context.Context, p string, limit int64) ([]byte, error) {
	if dir := localRepository(); dir != "" {
		if b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p))); err == nil && len(b) > 0 {
			return b, nil
		}
	}
	unreachable := func(why string) error {
		return errors.New(i18n.F("A library could not be downloaded from Maven Central: %s", why))
	}
	for try := 0; ; try++ {
		b, wait, err := download(ctx, p, limit)
		if err == nil {
			return b, nil
		}
		if !wait || try == 3 {
			return nil, unreachable(err.Error())
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(retryAfter << try):
		}
	}
}

var retryAfter = 2 * time.Second

// download; again: it may work a little later.
func download(ctx context.Context, p string, limit int64) (body []byte, again bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, central+"/"+p, nil)
	if err != nil {
		return nil, false, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500, errors.New(res.Status)
	}
	body, err = io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(body)) > limit {
		err = errors.New("too large")
	}
	return body, false, err
}
