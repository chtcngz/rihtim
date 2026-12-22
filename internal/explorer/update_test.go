package explorer

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestSourcesOrder(t *testing.T) {
	m, _ := newTestManager(t)
	if got := m.Sources().From; len(got) != 1 || got[0] != "docker.io" {
		t.Fatalf("no login: %v", got)
	}
	m.LoggedIn = func() []string { return []string{"harbor.corp", "nexus.corp:8082"} }
	if got := strings.Join(m.Sources().From, ","); got != "harbor.corp,nexus.corp:8082" {
		t.Fatalf("logged in: %s", got)
	}
	m.SetRegistry(" https://nexus.corp:8082/dockerhub/ ")
	s := m.Sources()
	if s.Chosen != "nexus.corp:8082/dockerhub" || strings.Join(s.From, ",") != "nexus.corp:8082/dockerhub" || len(s.LoggedIn) != 2 {
		t.Fatalf("chosen: %+v", s)
	}
	m.SetRegistry("")
	if got := strings.Join(m.Sources().From, ","); got != "harbor.corp,nexus.corp:8082" {
		t.Fatalf("cleared: %s", got)
	}
}

// Logged in to a registry: the image is pulled through it, named as the tool's image, never from
// Docker Hub; the progress says where from and how far.
func TestPullThroughLoggedInRegistry(t *testing.T) {
	m, eng := newTestManager(t)
	m.LoggedIn = func() []string { return []string{"harbor.corp", "nexus.corp:8082"} }
	eng.pullErr = map[string]error{
		"harbor.corp/getccapps/datacc:latest":     errors.New("manifest unknown"),
		"nexus.corp:8082/getccapps/datacc:latest": nil,
	}
	var mu sync.Mutex
	var seen []PullStatus
	m.OnPull = func(p PullStatus) { mu.Lock(); seen = append(seen, p); mu.Unlock() }
	if err := m.PullImage(context.Background(), dataccImage); err != nil {
		t.Fatal(err)
	}
	if strings.Join(eng.pulls, ",") != "harbor.corp/getccapps/datacc:latest,nexus.corp:8082/getccapps/datacc:latest" {
		t.Fatalf("pulled %v", eng.pulls)
	}
	if eng.tags["nexus.corp:8082/getccapps/datacc:latest"] != dataccImage {
		t.Fatalf("tags %v", eng.tags)
	}
	var phases []string
	var progress PullStatus
	for _, p := range seen {
		phases = append(phases, p.Registry+":"+p.Phase)
		if p.Phase == "pulling" && p.Total > 0 && progress.Total == 0 {
			progress = p
		}
	}
	if got := strings.Join(compact(phases), " "); got != "harbor.corp:pulling harbor.corp:error nexus.corp:8082:pulling nexus.corp:8082:done" {
		t.Fatalf("phases %s", got)
	}
	if !progress.LoggedIn || progress.Source != "nexus.corp:8082/getccapps/datacc:latest" || !strings.Contains(progress.Text, "1/2 layers · 1.0 MB / 4.0 MB") {
		t.Fatalf("progress %+v", progress)
	}

	// None has it: the error says each, and Docker Hub is not tried.
	eng.pulls = nil
	eng.pullErr = map[string]error{}
	err := m.PullImage(context.Background(), dataccImage)
	if err == nil || strings.Join(eng.pulls, ",") != "harbor.corp/getccapps/datacc:latest,nexus.corp:8082/getccapps/datacc:latest" {
		t.Fatalf("err %v, pulled %v", err, eng.pulls)
	}
}

func compact(in []string) []string {
	var out []string
	for _, s := range in {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

// Opening a UI whose image is missing pulls it the same way, and the panel shows the progress.
func TestOpenPullsWithProgress(t *testing.T) {
	m, eng := newTestManager(t)
	eng.hasImg = false
	m.Dirs = []string{t.TempDir()}
	m.SetRegistry("nexus.corp:8082")
	eng.pullErr = map[string]error{"nexus.corp:8082/getccapps/datacc:latest": nil}
	var mu sync.Mutex
	var texts []string
	done := make(chan SessionInfo, 8)
	m.OnStatus = func(s SessionInfo) {
		mu.Lock()
		texts = append(texts, s.Text)
		mu.Unlock()
		if s.Phase == PhaseReady || s.Phase == PhaseError {
			done <- s
		}
	}
	if _, err := m.Open(context.Background(), "abc123", nil); err != nil {
		t.Fatal(err)
	}
	if s := <-done; s.Phase != PhaseReady {
		t.Fatalf("%+v", s)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(strings.Join(texts, "\n"), "Pulling nexus.corp:8082/getccapps/datacc:latest · 2/2 layers") {
		t.Fatalf("texts:\n%s", strings.Join(texts, "\n"))
	}
	if strings.Join(eng.pulls, ",") != "nexus.corp:8082/getccapps/datacc:latest" {
		t.Fatalf("pulled %v", eng.pulls)
	}
}

func TestCheckUpdates(t *testing.T) {
	m, eng := newTestManager(t)
	m.SetRegistry("nexus.corp:8082")
	eng.digests = []string{"nexus.corp:8082/getccapps/datacc@sha256:old"}
	eng.remote = map[string]string{"nexus.corp:8082/getccapps/datacc:latest": "sha256:new"}
	us, err := m.CheckUpdates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var u ToolUpdate
	for _, x := range us {
		if x.Image == dataccImage {
			u = x
		}
	}
	if !u.Newer || u.Local != "sha256:old" || u.Remote != "sha256:new" || u.Registry != "nexus.corp:8082" {
		t.Fatalf("update %+v", u)
	}
	// One image for both kinds it opens.
	n := 0
	for _, x := range us {
		if x.Image == dataccImage {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d entries for datacc", n)
	}
}

func TestCompareDigests(t *testing.T) {
	cases := []struct {
		name   string
		local  []string
		remote string
		err    error
		want   ToolUpdate
	}{
		{"same", []string{"getccapps/datacc@sha256:a"}, "sha256:a", nil, ToolUpdate{Local: "sha256:a", Remote: "sha256:a"}},
		{"newer", []string{"getccapps/datacc@sha256:a"}, "sha256:b", nil, ToolUpdate{Local: "sha256:a", Remote: "sha256:b", Newer: true}},
		{"through a mirror", []string{"getccapps/datacc@sha256:a", "nexus:8082/getccapps/datacc@sha256:b"}, "sha256:b", nil, ToolUpdate{Local: "sha256:a", Remote: "sha256:b"}},
		{"loaded from a file", nil, "sha256:b", nil, ToolUpdate{Remote: "sha256:b", Unknown: true}},
		{"offline", []string{"x@sha256:a"}, "", errors.New("dial tcp: no such host\nmore"), ToolUpdate{Local: "sha256:a", Error: "dial tcp: no such host"}},
	}
	for _, c := range cases {
		c.want.Image = dataccImage
		if got := compareDigests(dataccImage, c.local, c.remote, c.err); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// A newer version from a file (another tag of the image) becomes the image that is run.
func TestLoadedOtherTagIsNamedAsTheImage(t *testing.T) {
	m, eng := newTestManager(t)
	got, err := m.resolveLoadedOn(eng, dataccImage, "datacc-0.6.tar.gz", []string{"getccapps/datacc:0.6.0"})
	if err != nil || got != dataccImage || eng.tags["getccapps/datacc:0.6.0"] != dataccImage {
		t.Fatalf("%q %v tags %v", got, err, eng.tags)
	}
	if _, err := m.resolveLoadedOn(eng, dataccImage, "x.tar", []string{"redis:7"}); err == nil {
		t.Fatal("another image's archive was taken")
	}
}
