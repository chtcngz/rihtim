package ownengine

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLookForNews(t *testing.T) {
	page, status, asked := "", http.StatusOK, 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.WriteHeader(status)
		_, _ = io.WriteString(w, page)
	}))
	defer s.Close()
	list, version := dockerList, DockerVersion
	defer func() { dockerList, DockerVersion = list, version }()
	dockerList, DockerVersion = s.URL, "29.10.2"
	dir, now := t.TempDir(), time.Now()
	look := func(want string, wantAsked int, fails bool) {
		t.Helper()
		got, err := lookForNews(t.Context(), dir, now)
		if got != want || asked != wantAsked || (err != nil) != fails {
			t.Errorf("%q, asked %d times, %v; want %q, %d", got, asked, err, want, wantAsked)
		}
	}
	line := func(v string) string {
		return `<a href="docker-` + v + `.tgz">docker-` + v + `.tgz</a> <a href="docker-` + v + `.tgz.sha256">`
	}

	page = line("29.9.3") + line("29.10.2") + `<a href="docker-rootless-extras-30.0.0.tgz"> <a href="docker-30.0.0-rc.1.tgz">`
	look("", 1, false)
	if o := versionsIn(dir).Out; o != "" {
		t.Error(o)
	}
	look("", 1, false) // not twice a day
	now = now.Add(25 * time.Hour)
	page += line("29.10.10") + line("29.10.9")
	look("29.10.10", 2, false)
	if o := versionsIn(dir).Out; o != "29.10.10" {
		t.Error(o)
	}
	now = now.Add(25 * time.Hour)
	look("", 3, false) // told once
	now = now.Add(25 * time.Hour)
	status = http.StatusBadGateway
	look("", 4, true)
	status, page = http.StatusOK, "<html>Sign in to this network</html>"
	look("", 5, true) // asked again, as there was no answer
	if o := versionsIn(dir).Out; o != "29.10.10" {
		t.Error("what was known is forgotten:", o)
	}
	DockerVersion = "29.10.10" // a Rıhtım that has it
	if o := versionsIn(dir).Out; o != "" {
		t.Error(o)
	}
	page = line("29.12.0")
	dir = dir + "/gone/away"
	look("", 6, true) // what cannot be noted is not told, or it would be every hour
}

func TestNoNewsWithoutTheEngine(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	list := dockerList
	defer func() { dockerList = list }()
	dockerList = "http://127.0.0.1:1/"
	if v, err := LookForNews(t.Context()); v != "" || err != nil {
		t.Error("asked though the engine is not set up:", v, err)
	}
}
