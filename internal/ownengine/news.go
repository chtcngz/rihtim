package ownengine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/chtcngz/rihtim/internal/files"
)

// Docker's releases are looked for once a day where the engine is set up. A newer one is only told of:
// it is put in with a Rıhtım that carries it, tried and with its sums.

// dockerList is the page Docker's own files are listed on, where Rıhtım's come from.
var dockerList = "https://download.docker.com/linux/static/stable/x86_64/"

const lookEvery = 24 * time.Hour

var listed = regexp.MustCompile(`"docker-(\d+\.\d+\.\d+)\.tgz"`)

// news is what was found, on disk.
type news struct {
	At     time.Time `json:"at"`
	Latest string    `json:"latest"`
	// The version the person was told of: once each.
	Told string `json:"told,omitempty"`
}

func newsFile(dir string) string { return filepath.Join(dir, "news.json") }

func readNews(dir string) (n news) {
	if data, err := os.ReadFile(newsFile(dir)); err == nil {
		_ = json.Unmarshal(data, &n)
	}
	return n
}

// out is a version newer than the one this Rıhtım carries; "" when there is none.
func (n news) out() string {
	if n.Latest != "" && older(DockerVersion, n.Latest) {
		return n.Latest
	}
	return ""
}

// LookForNews asks Docker's site for its newest version, at most once a day, and gives one that is newer
// than this Rıhtım's and was not told of yet. Without an answer it may be asked again at once.
func LookForNews(ctx context.Context) (string, error) {
	if !Installed() {
		return "", nil
	}
	return lookForNews(ctx, Dir(), time.Now())
}

func lookForNews(ctx context.Context, dir string, now time.Time) (string, error) {
	n := readNews(dir)
	if since := now.Sub(n.At); since >= 0 && since < lookEvery {
		return "", nil
	}
	latest, err := newestDocker(ctx)
	if err != nil {
		return "", err
	}
	n.At, n.Latest = now, latest
	tell := n.out()
	if tell == n.Told {
		tell = ""
	}
	if tell != "" {
		n.Told = tell
	}
	data, err := json.Marshal(n)
	if err == nil {
		err = files.Replace(newsFile(dir), data, 0o600)
	}
	if err != nil { // it would be told every time
		return "", err
	}
	return tell, nil
}

func newestDocker(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dockerList, nil)
	if err != nil {
		return "", err
	}
	client := webClient()
	defer client.CloseIdleConnections()
	r, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %s", dockerList, r.Status)
	}
	page, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return "", err
	}
	newest := ""
	for _, m := range listed.FindAllSubmatch(page, -1) {
		if v := string(m[1]); newest == "" || older(newest, v) {
			newest = v
		}
	}
	if newest == "" { // a page of a network's own, or another form
		return "", fmt.Errorf("%s lists no version of it", dockerList)
	}
	return newest, nil
}
