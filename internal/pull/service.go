package pull

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Engine is what a pull needs of the Docker engine (docker.Client).
type Engine interface {
	// ImagePull pulls ref through the engine, with the login docker login keeps for its registry.
	ImagePull(ctx context.Context, ref string, progress func(docker.PullProgress)) error
	ImageTag(ctx context.Context, src, ref string) error
	// RegistryDigest is the tag's digest in its registry now.
	RegistryDigest(ctx context.Context, ref string) (string, error)
}

// Status is how a pull goes: one event shape for every screen.
type Status struct {
	Image    string `json:"image"`            // as asked (postgres:16)
	Reason   string `json:"reason,omitempty"` // why it is pulled (a tool, a workspace…)
	Source   string `json:"source"`           // what is pulled now (nexus.corp:8082/postgres:16)
	Registry string `json:"registry"`
	LoggedIn bool   `json:"loggedIn"`
	Attempt  int    `json:"attempt"` // which candidate, from 1
	Of       int    `json:"of"`      // of how many
	Phase    string `json:"phase"`   // pulling, done, error
	docker.PullProgress
	Text  string `json:"text"`
	Error string `json:"error,omitempty"`
}

// Phases of a Status.
const (
	PhasePulling = "pulling"
	PhaseDone    = "done"
	PhaseError   = "error"
)

// MaxEventsPerSecond bounds the progress events of a pull (a change of phase always goes).
const MaxEventsPerSecond = 6

// Service pulls images by the settings and the logins. Its zero value is not usable: New.
type Service struct {
	// LoggedIn are the registries docker login signed in to, other than Docker Hub
	// (docker.LoggedInRegistries).
	LoggedIn func() []string
	// OnStatus is told of each pull's progress, whoever asked for it.
	OnStatus func(Status)

	now func() time.Time

	mu       sync.Mutex
	path     string
	settings Settings
}

// New is a Service with the settings at path (DefaultPath; "": in memory only). Settings that do
// not read are the defaults, and the error says why.
func New(path string) (*Service, error) {
	s, err := Load(path)
	return &Service{LoggedIn: docker.LoggedInRegistries, now: time.Now, path: path, settings: s}, err
}

// Settings are the rules and strict mode now.
func (s *Service) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// SetSettings checks the settings, keeps them and saves them.
func (s *Service) SetSettings(n Settings) (Settings, error) {
	n, err := n.Normalize()
	if err != nil {
		return s.Settings(), err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := Save(s.path, n); err != nil {
		return s.settings, err
	}
	s.settings = n
	return n, nil
}

func (s *Service) loggedIn() []string {
	if s.LoggedIn == nil {
		return nil
	}
	return s.LoggedIn()
}

// Plan is where a pull of the image would go now, without pulling it.
func (s *Service) Plan(image string) Plan {
	return Route(image, s.Settings(), s.loggedIn())
}

// Pull pulls the image from the first of its plan's candidates that has it and names it as the
// image. report (and OnStatus) are told how it goes. The error names each candidate's failure.
func (s *Service) Pull(ctx context.Context, eng Engine, image, reason string, report func(Status)) error {
	plan := s.Plan(image)
	now := s.now
	if now == nil {
		now = time.Now
	}
	var last time.Time
	tell := func(st Status, always bool) {
		if !always {
			t := now()
			if t.Sub(last) < time.Second/MaxEventsPerSecond {
				return
			}
			last = t
		}
		st.Text = Text(st)
		if report != nil {
			report(st)
		}
		if s.OnStatus != nil {
			s.OnStatus(st)
		}
	}
	var errs []string
	for i, c := range plan.Candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		base := Status{Image: plan.Image, Reason: reason, Source: c.Ref, Registry: c.Registry, LoggedIn: c.LoggedIn, Attempt: i + 1, Of: len(plan.Candidates)}
		st := base
		st.Phase = PhasePulling
		tell(st, true)
		last = time.Time{}
		err := eng.ImagePull(ctx, c.Ref, func(p docker.PullProgress) {
			st := base
			st.Phase, st.PullProgress = PhasePulling, p
			tell(st, false)
		})
		if err == nil && c.Ref != plan.Image {
			if terr := eng.ImageTag(ctx, c.Ref, plan.Image); terr != nil {
				err = fmt.Errorf("tag %s as %s: %w", c.Ref, plan.Image, terr)
			}
		}
		if err == nil {
			st := base
			st.Phase = PhaseDone
			tell(st, true)
			return nil
		}
		errs = append(errs, RegistryLabel(c.Registry)+": "+err.Error())
		st = base
		st.Phase, st.Error = PhaseError, err.Error()
		tell(st, true)
	}
	if plan.Strict && !plan.Candidates[len(plan.Candidates)-1].Own {
		errs = append(errs, RegistryLabel(plan.Source)+": not tried (strict mode)")
	}
	return &Error{Image: plan.Image, Tried: errs}
}

// Error is a pull none of whose candidates gave the image: each says why, in order.
type Error struct {
	Image string
	Tried []string // "nexus.corp:8082: manifest unknown", "Docker Hub: not tried (strict mode)"
}

func (e *Error) Error() string { return strings.Join(e.Tried, "; ") }

// IsPullError tells whether err is (or wraps) a pull that found the image nowhere, and which image.
func IsPullError(err error) (string, bool) {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Image, true
	}
	return "", false
}

// EnsureEngine is an Engine that tells whether it has an image.
type EnsureEngine interface {
	Engine
	ImageExists(ctx context.Context, ref string) bool
}

// Ensure pulls the image (Pull) where the engine does not have it yet.
func (s *Service) Ensure(ctx context.Context, eng EnsureEngine, image, reason string, report func(Status)) error {
	if eng.ImageExists(ctx, image) {
		return nil
	}
	return s.Pull(ctx, eng, image, reason, report)
}

// Digest is the image's digest in the first of its candidates that answers, and which it was.
func (s *Service) Digest(ctx context.Context, eng Engine, image string) (registry, digest string, err error) {
	plan := s.Plan(image)
	for _, c := range plan.Candidates {
		digest, err = eng.RegistryDigest(ctx, c.Ref)
		registry = c.Registry
		if err == nil {
			return registry, digest, nil
		}
	}
	return registry, "", err
}

// RegistryLabel is a registry as the developer reads it (docker.io: Docker Hub).
func RegistryLabel(r string) string {
	if docker.IsDockerHub(r) {
		return "Docker Hub"
	}
	return r
}

// Text says a pull's status in a line.
func Text(st Status) string {
	switch st.Phase {
	case PhaseDone:
		return "Pulled " + st.Source
	case PhaseError:
		return "Could not pull from " + RegistryLabel(st.Registry) + ": " + st.Error
	}
	t := "Pulling " + st.Source
	if st.Layers > 0 {
		t += fmt.Sprintf(" · %d/%d layers", st.Done, st.Layers)
	}
	if st.Total > 0 {
		t += fmt.Sprintf(" · %s / %s", mb(st.Current), mb(st.Total))
	}
	return t + "…"
}

func mb(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }
