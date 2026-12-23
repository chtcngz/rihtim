package pull

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

func refs(p Plan) string {
	var out []string
	for _, c := range p.Candidates {
		out = append(out, c.Ref)
	}
	return strings.Join(out, ",")
}

func TestRoute(t *testing.T) {
	logged := []string{"harbor.corp", "nexus.corp:8082"}
	nexus := []Rule{{Source: "docker.io", Targets: []string{"nexus.corp:8082/dockerhub"}}}
	cases := []struct {
		name   string
		image  string
		s      Settings
		logged []string
		want   string
	}{
		{"no login, no rule: Docker Hub", "postgres:16", Settings{}, nil, "postgres:16"},
		{"logins first, then Docker Hub", "postgres:16", Settings{}, logged, "harbor.corp/postgres:16,nexus.corp:8082/postgres:16,postgres:16"},
		{"strict: logins only", "postgres:16", Settings{Strict: true}, logged, "harbor.corp/postgres:16,nexus.corp:8082/postgres:16"},
		{"strict with nothing to try: Docker Hub", "postgres:16", Settings{Strict: true}, nil, "postgres:16"},
		{"a rule wins over the logins", "getccapps/datacc:latest", Settings{Rules: nexus}, logged, "nexus.corp:8082/dockerhub/getccapps/datacc:latest,getccapps/datacc:latest"},
		{"docker.io/ spelled out", "docker.io/library/redis:7", Settings{Rules: nexus, Strict: true}, nil, "nexus.corp:8082/dockerhub/library/redis:7"},
		{"an image of a registry no rule is for", "nexus.corp:8082/team/api:1", Settings{Rules: nexus}, logged, "nexus.corp:8082/team/api:1"},
		{"logins are for Docker Hub's images only", "ghcr.io/org/app:2", Settings{}, logged, "ghcr.io/org/app:2"},
		{"a rule for ghcr.io", "ghcr.io/org/app:2", Settings{Rules: []Rule{{Source: "ghcr.io", Targets: []string{"nexus.corp:8082/ghcr"}}}}, nil, "nexus.corp:8082/ghcr/org/app:2,ghcr.io/org/app:2"},
		{"* for any registry", "quay.io/x/y", Settings{Rules: []Rule{{Source: "*", Targets: []string{"mirror.corp"}}}, Strict: true}, nil, "mirror.corp/x/y"},
		{"a target that is the source is skipped", "ghcr.io/a/b", Settings{Rules: []Rule{{Source: "ghcr.io", Targets: []string{"ghcr.io"}}}, Strict: true}, nil, "ghcr.io/a/b"},
		{"pinned by digest", "postgres@sha256:abc", Settings{Rules: nexus, Strict: true}, nil, "nexus.corp:8082/dockerhub/postgres@sha256:abc"},
	}
	for _, c := range cases {
		if got := refs(Route(c.image, c.s, c.logged)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestRouteSaysWhy(t *testing.T) {
	p := Route("postgres:16", Settings{}, []string{"nexus.corp:8082"})
	if !p.Logins || p.Rule != "" || p.Source != "docker.io" || p.Strict {
		t.Fatalf("%+v", p)
	}
	if c := p.Candidates; !c[0].LoggedIn || c[0].Own || !c[1].Own || c[1].Registry != "docker.io" {
		t.Fatalf("%+v", c)
	}
	p = Route("postgres:16", Settings{Rules: []Rule{{Source: "docker.io", Targets: []string{"harbor.corp"}}}}, []string{"nexus.corp:8082"})
	if p.Logins || p.Rule != "docker.io" || p.Candidates[0].LoggedIn {
		t.Fatalf("%+v", p)
	}
}

func TestNormalize(t *testing.T) {
	s, err := Settings{Strict: true, Rules: []Rule{
		{Source: " https://index.docker.io/v1/ ", Targets: []string{"https://Nexus.Corp:8082/dockerhub/", "nexus.corp:8082/dockerhub", ""}},
		{Source: "GHCR.io", Targets: []string{"harbor.corp/ghcr"}},
	}}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if !s.Strict || len(s.Rules) != 2 || s.Rules[0].Source != "docker.io" || strings.Join(s.Rules[0].Targets, ",") != "nexus.corp:8082/dockerhub" || s.Rules[1].Source != "ghcr.io" {
		t.Fatalf("%+v", s)
	}
	bad := map[string]Settings{
		"no source":    {Rules: []Rule{{Targets: []string{"x"}}}},
		"no target":    {Rules: []Rule{{Source: "docker.io", Targets: []string{" "}}}},
		"two rules":    {Rules: []Rule{{Source: "docker.io", Targets: []string{"a"}}, {Source: "registry-1.docker.io", Targets: []string{"b"}}}},
		"not a target": {Rules: []Rule{{Source: "docker.io", Targets: []string{"a b"}}}},
	}
	for name, s := range bad {
		if _, err := s.Normalize(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Strict mode is off until the developer turns it on; the settings are kept in the file.
func TestSettingsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rihtim", "registries.json")
	svc, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if s := svc.Settings(); s.Strict || len(s.Rules) != 0 {
		t.Fatalf("defaults %+v", s)
	}
	if _, err := svc.SetSettings(Settings{Rules: []Rule{{Source: "docker.io"}}}); err == nil {
		t.Fatal("a rule without a target was kept")
	}
	if _, err := svc.SetSettings(Settings{Strict: true, Rules: []Rule{{Source: "docker.io", Targets: []string{"nexus.corp:8082/"}}}}); err != nil {
		t.Fatal(err)
	}
	again, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if s := again.Settings(); !s.Strict || s.Rules[0].Targets[0] != "nexus.corp:8082" {
		t.Fatalf("read back %+v", s)
	}
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if broken, err := New(path); err == nil || broken.Settings().Strict {
		t.Fatalf("a broken file: %v %+v", err, broken.Settings())
	}
}

type fakeEngine struct {
	mu      sync.Mutex
	has     map[string]bool // refs the registries have
	pulls   []string
	tags    map[string]string
	digests map[string]string
	steps   int // progress events a pull sends
}

func (f *fakeEngine) ImagePull(_ context.Context, ref string, progress func(docker.PullProgress)) error {
	f.mu.Lock()
	f.pulls = append(f.pulls, ref)
	ok := f.has[ref]
	f.mu.Unlock()
	if !ok {
		return errors.New("manifest unknown")
	}
	for i := 1; i <= f.steps; i++ {
		progress(docker.PullProgress{Ref: ref, Layers: 2, Done: i * 2 / f.steps, Current: int64(i) << 20, Total: int64(f.steps) << 20})
	}
	return nil
}

func (f *fakeEngine) ImageTag(_ context.Context, src, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tags == nil {
		f.tags = map[string]string{}
	}
	f.tags[src] = ref
	return nil
}

func (f *fakeEngine) RegistryDigest(_ context.Context, ref string) (string, error) {
	if d, ok := f.digests[ref]; ok {
		return d, nil
	}
	return "", errors.New("unauthorized")
}

func newService(t *testing.T, logged ...string) *Service {
	t.Helper()
	svc, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	svc.LoggedIn = func() []string { return logged }
	return svc
}

func TestPullFallsBackAndTags(t *testing.T) {
	svc := newService(t, "harbor.corp", "nexus.corp:8082")
	eng := &fakeEngine{has: map[string]bool{"nexus.corp:8082/postgres:16": true}, steps: 1}
	var seen []string
	var events []Status
	svc.OnStatus = func(s Status) { events = append(events, s) }
	if err := svc.Pull(context.Background(), eng, "postgres:16", "workspace shop", func(s Status) { seen = append(seen, s.Registry+":"+s.Phase) }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(eng.pulls, ",") != "harbor.corp/postgres:16,nexus.corp:8082/postgres:16" {
		t.Fatalf("pulled %v", eng.pulls)
	}
	if eng.tags["nexus.corp:8082/postgres:16"] != "postgres:16" {
		t.Fatalf("tags %v", eng.tags)
	}
	if got := strings.Join(seen, " "); got != "harbor.corp:pulling harbor.corp:error nexus.corp:8082:pulling nexus.corp:8082:pulling nexus.corp:8082:done" {
		t.Fatalf("phases %s", got)
	}
	last := events[len(events)-1]
	if len(events) != len(seen) || last.Reason != "workspace shop" || last.Attempt != 2 || last.Of != 3 || !last.LoggedIn || last.Text != "Pulled nexus.corp:8082/postgres:16" {
		t.Fatalf("last %+v", last)
	}
	if !strings.HasPrefix(events[1].Text, "Could not pull from harbor.corp: manifest unknown") {
		t.Fatalf("error text %q", events[1].Text)
	}
}

// Off by default: an image no target has comes from Docker Hub. Strict: it does not, and the error
// says so.
func TestStrictMode(t *testing.T) {
	svc := newService(t, "nexus.corp:8082")
	eng := &fakeEngine{has: map[string]bool{"getccapps/datacc:latest": true}}
	if err := svc.Pull(context.Background(), eng, "getccapps/datacc:latest", "", nil); err != nil {
		t.Fatal(err)
	}
	if len(eng.tags) != 0 {
		t.Fatalf("Docker Hub's image was tagged: %v", eng.tags)
	}
	if _, err := svc.SetSettings(Settings{Strict: true}); err != nil {
		t.Fatal(err)
	}
	eng.pulls = nil
	err := svc.Pull(context.Background(), eng, "getccapps/datacc:latest", "", nil)
	if err == nil || strings.Join(eng.pulls, ",") != "nexus.corp:8082/getccapps/datacc:latest" {
		t.Fatalf("err %v pulled %v", err, eng.pulls)
	}
	if err.Error() != "nexus.corp:8082: manifest unknown; Docker Hub: not tried (strict mode)" {
		t.Fatalf("err %q", err)
	}
}

// Progress goes at most MaxEventsPerSecond times a second; a change of phase always goes.
func TestProgressIsThrottled(t *testing.T) {
	svc := newService(t)
	clock := time.Unix(0, 0)
	svc.now = func() time.Time { clock = clock.Add(20 * time.Millisecond); return clock }
	eng := &fakeEngine{has: map[string]bool{"redis:7": true}, steps: 100}
	var n, pulling int
	err := svc.Pull(context.Background(), eng, "redis:7", "", func(s Status) {
		n++
		if s.Phase == PhasePulling && s.Total > 0 {
			pulling++
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	// 100 events 20ms apart are 2 seconds: about 12 at 6 a second.
	if pulling < 10 || pulling > 14 || n != pulling+2 {
		t.Fatalf("%d progress events of %d", pulling, n)
	}
}

func TestPullStopsWhenCancelled(t *testing.T) {
	svc := newService(t, "nexus.corp:8082")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	eng := &fakeEngine{}
	if err := svc.Pull(ctx, eng, "postgres:16", "", nil); !errors.Is(err, context.Canceled) || len(eng.pulls) != 0 {
		t.Fatalf("err %v pulled %v", err, eng.pulls)
	}
}

func TestDigestAsksTheCandidates(t *testing.T) {
	svc := newService(t, "harbor.corp", "nexus.corp:8082")
	eng := &fakeEngine{digests: map[string]string{"nexus.corp:8082/postgres:16": "sha256:n"}}
	reg, d, err := svc.Digest(context.Background(), eng, "postgres:16")
	if err != nil || reg != "nexus.corp:8082" || d != "sha256:n" {
		t.Fatalf("%s %s %v", reg, d, err)
	}
	eng.digests = nil
	if reg, _, err := svc.Digest(context.Background(), eng, "postgres:16"); err == nil || reg != "docker.io" {
		t.Fatalf("offline: %s %v", reg, err)
	}
}

func TestText(t *testing.T) {
	cases := map[string]Status{
		"Pulling postgres:16…":                                  {Source: "postgres:16", Phase: PhasePulling},
		"Pulling n/postgres:16 · 1/3 layers · 1.0 MB / 2.0 MB…": {Source: "n/postgres:16", Phase: PhasePulling, PullProgress: docker.PullProgress{Layers: 3, Done: 1, Current: 1 << 20, Total: 2 << 20}},
		"Pulled n/postgres:16":                                  {Source: "n/postgres:16", Phase: PhaseDone},
		"Could not pull from Docker Hub: rate limit":            {Registry: "docker.io", Phase: PhaseError, Error: "rate limit"},
	}
	for want, st := range cases {
		if got := Text(st); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
