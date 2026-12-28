package docker

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/run"
)

var log = applog.For("docker")

// An answer that takes longer is worth a line in the log.
const slowAnswer = 10 * time.Second

// watched has the requests that never got an answer, or a late one, written to the log.
type watched struct{ http.RoundTripper }

func (w watched) RoundTrip(r *http.Request) (*http.Response, error) {
	if run.Looks(r.Context()) {
		r = r.Clone(r.Context())
		r.Header.Set(run.LookHeader, "1")
	}
	began := time.Now()
	resp, err := w.RoundTripper.RoundTrip(r)
	took := time.Since(began)
	request := r.Method + " " + r.URL.Path // a build's query has its arguments, passwords among them
	switch {
	case err != nil && errors.Is(r.Context().Err(), context.Canceled):
	case err != nil:
		log.Warn("no answer from the engine", "request", request, "ms", took.Milliseconds(), "err", err)
	case took > slowAnswer && !strings.HasSuffix(r.URL.Path, "/wait"):
		log.Info("the engine answered late", "request", request, "status", resp.StatusCode, "ms", took.Milliseconds())
	}
	return resp, err
}

func withoutQuery(path string) string {
	path, _, _ = strings.Cut(path, "?")
	return path
}
