package spring

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// View is what the Spring tab shows of a service.
type View struct {
	State   string   `json:"state"`
	Port    int      `json:"port"`
	Loggers []Logger `json:"loggers"`
	Topics  []Topic  `json:"topics"`
	Changes []Change `json:"changes"`
	Serves  bool     `json:"serves"` // it is a config server itself
}

// Change is a level given from here, and what the logger had before ("": its parent's).
type Change struct {
	Name  string `json:"name"`
	Level string `json:"level"`
	Was   string `json:"was"`
	From  string `json:"from"`  // the level it wrote at before, its own or its parent's
	Topic string `json:"topic"` // the switch that made it
	Under string `json:"under"` // the package whose change took this one along

	before *Change // what was given to it from here before that
}

// Manager remembers, while Rıhtım runs, where each service's Actuator is, its login and the levels
// changed from here. Nothing of it is written down.
type Manager struct {
	mu       sync.Mutex
	services map[string]*service
	life     context.Context // ends with Close
	end      context.CancelFunc
	apps     map[string]App     // by container
	programs map[string]Program // by container and its start
}

type service struct {
	mu         sync.Mutex // one thing at a time with a service
	id         string
	way        Way
	client     *client
	at         endpoint
	user, pass string
	docs       DocsLogin
	changes    []Change
	given      []SettingChange
	cloud      bool // Spring Cloud is among its loggers
}

// service is what is remembered of one, and a context that ends with Close too.
func (m *Manager) service(ctx context.Context, key string) (*service, context.Context, context.CancelFunc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.services == nil {
		m.services = map[string]*service{}
		m.life, m.end = context.WithCancel(context.Background())
	}
	s := m.services[key]
	if s == nil {
		s = &service{}
		m.services[key] = s
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.life, cancel)
	return s, ctx, func() { stop(); cancel() }
}

// Close forgets every service and ends the ways to them, also those under way.
func (m *Manager) Close() {
	m.mu.Lock()
	all, end := m.services, m.end
	m.services, m.end = nil, nil
	m.mu.Unlock()
	if end != nil {
		end()
	}
	for _, s := range all {
		s.mu.Lock()
		s.leave()
		s.mu.Unlock()
	}
}

func (s *service) leave() {
	if s.client != nil {
		s.client.http.CloseIdleConnections()
		s.way.Close()
	}
	s.client, s.way, s.at = nil, nil, endpoint{}
}

// SetLogin is the login the service's Actuator is asked with from now on.
func (m *Manager) SetLogin(key, user, pass string) {
	s, _, done := m.service(context.Background(), key)
	defer done()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leave()
	s.user, s.pass = user, pass
}

// Look finds the service's Actuator, if it is not known yet, and reads its loggers. way makes the way
// to the service as it runs now.
func (m *Manager) Look(ctx context.Context, t Target, way func() Way) (View, error) {
	s, ctx, done := m.service(ctx, t.Key)
	defer done()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return View{}, err
	}
	return s.look(ctx, t, way)
}

func (s *service) look(ctx context.Context, t Target, way func() Way) (View, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if s.id != t.ID { // another container: it started with its own levels
		s.leave()
		s.id, s.changes, s.given = t.ID, nil, nil
	}
	if s.at != (endpoint{}) {
		if list, err := s.client.loggers(ctx, s.at); err == nil {
			return s.view(list), nil
		}
		s.leave() // looked for again: it may have started anew
	}
	s.way = way()
	s.client = newClient(s.way, s.user, s.pass)
	listening, err := s.way.Listening(ctx)
	if err != nil {
		s.leave()
		return View{}, err
	}
	if _, here := s.way.(Machine); !here && len(listening) == 0 {
		s.leave()
		return View{State: Starting}, nil
	}
	at, state := s.client.find(ctx, t, listening)
	if state == Missing && booting(t, listening) {
		state = Starting
	}
	if state != Ready {
		s.leave()
		return View{State: state, Port: at.port}, ctx.Err()
	}
	s.at = at
	list, err := s.client.loggers(ctx, at)
	if err != nil {
		s.leave()
		return View{}, err
	}
	return s.view(list), nil
}

func (s *service) view(list []Logger) View {
	now := map[string]string{}
	s.cloud = false
	serves := false
	for _, l := range list {
		now[l.Name] = l.Configured
		s.cloud = s.cloud || l.Name == "org.springframework.cloud.context"
		serves = serves || l.Name == serverLogger
	}
	// A program that started again in the meantime, or was told otherwise elsewhere, no longer has it.
	s.changes = slices.DeleteFunc(s.changes, func(c Change) bool { return now[c.Name] != c.Level })
	return View{State: Ready, Port: s.at.port, Loggers: list, Topics: Topics(list), Changes: append([]Change{}, s.changes...), Serves: serves}
}

// change does what with the loggers as they are now, and gives them as they are after it.
func (m *Manager) change(ctx context.Context, key string, do func(ctx context.Context, s *service, now []Logger) error) (View, error) {
	s, ctx, done := m.service(ctx, key)
	defer done()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil || s.at == (endpoint{}) {
		return View{}, errors.New(i18n.T("The log levels of the service are not read yet"))
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	now, err := s.client.loggers(ctx, s.at)
	if err != nil {
		return View{}, err
	}
	s.view(now)
	failed := do(ctx, s, now)
	list, err := s.client.loggers(ctx, s.at)
	if failed != nil {
		return View{}, failed
	}
	if err != nil {
		return View{}, err
	}
	return s.view(list), nil
}

// give sets a logger's level and remembers what it had.
func (s *service) give(ctx context.Context, now []Logger, name, level, topic string) error {
	was, from := "", ""
	if i := slices.IndexFunc(now, func(l Logger) bool { return l.Name == name }); i >= 0 {
		was, from = now[i].Configured, now[i].Level
	}
	at := slices.IndexFunc(s.changes, func(c Change) bool { return c.Name == name })
	if at >= 0 {
		was, from = s.changes[at].Was, s.changes[at].From
	}
	if err := s.client.set(ctx, s.at, name, level); err != nil {
		return err
	}
	if at >= 0 {
		s.changes = slices.Delete(s.changes, at, at+1)
	}
	if level != was {
		s.changes = append(s.changes, Change{Name: name, Level: level, Was: was, From: from, Topic: topic})
	}
	return nil
}

// SetLevel gives a logger a level, and with it those under it that have one of their own: they would
// not follow. The whole app (ROOT) takes none along, or every library would talk. "" gives it, and
// those that came along, back what they had before.
func (m *Manager) SetLevel(ctx context.Context, key, name, level string) (View, error) {
	return m.change(ctx, key, func(ctx context.Context, s *service, now []Logger) error {
		if level == "" {
			if err := s.undo(ctx, now, func(c Change) bool { return c.Name == name }); err != nil {
				return err
			}
			return s.release(ctx, now, name)
		}
		if err := s.give(ctx, now, name, level, ""); err != nil {
			return err
		}
		for _, l := range now {
			if l.Configured != "" && strings.HasPrefix(l.Name, name+".") {
				if err := s.take(ctx, now, l, level, name); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// take gives a logger the level of the package it is under.
func (s *service) take(ctx context.Context, now []Logger, l Logger, level, under string) error {
	if l.Configured == level {
		return nil
	}
	at := slices.IndexFunc(s.changes, func(c Change) bool { return c.Name == l.Name })
	c := Change{Name: l.Name, Was: l.Configured, From: l.Level}
	if at >= 0 {
		c = s.changes[at]
		if c.Under != under {
			before := c
			c.before = &before
		}
	}
	c.Level, c.Topic, c.Under = level, "", under
	if err := s.client.set(ctx, s.at, l.Name, level); err != nil {
		return err
	}
	if at >= 0 {
		s.changes[at] = c
	} else {
		s.changes = append(s.changes, c)
	}
	return nil
}

// release gives those that came along with a package back what they had before it.
func (s *service) release(ctx context.Context, now []Logger, under string) error {
	for _, c := range slices.Clone(s.changes) {
		if c.Under != under {
			continue
		}
		if c.before == nil {
			if err := s.give(ctx, now, c.Name, c.Was, ""); err != nil {
				return err
			}
			continue
		}
		if err := s.client.set(ctx, s.at, c.Name, c.before.Level); err != nil {
			return err
		}
		s.changes[slices.IndexFunc(s.changes, func(x Change) bool { return x.Name == c.Name })] = *c.before
	}
	return nil
}

func (s *service) undo(ctx context.Context, now []Logger, which func(Change) bool) error {
	for _, c := range slices.Clone(s.changes) {
		if which(c) {
			if err := s.give(ctx, now, c.Name, c.Was, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetTopic turns a subject on or off. Off is as it was before; what the service's own settings turn
// on is silenced.
func (m *Manager) SetTopic(ctx context.Context, key, id string, on bool) (View, error) {
	return m.change(ctx, key, func(ctx context.Context, s *service, now []Logger) error {
		find := func(list []Logger) (Topic, bool) {
			topics := Topics(list)
			i := slices.IndexFunc(topics, func(t Topic) bool { return t.ID == id })
			if i < 0 {
				return Topic{}, false
			}
			return topics[i], true
		}
		t, ok := find(now)
		if !ok {
			return errors.New("no such topic: " + id)
		}
		if on {
			// A silence given from here goes first: what the service itself writes comes back.
			if err := s.undo(ctx, now, func(c Change) bool { return c.Topic == id }); err != nil {
				return err
			}
			now, err := s.client.loggers(ctx, s.at)
			if err != nil {
				return err
			}
			if t, ok = find(now); !ok || t.On {
				return nil
			}
			for _, n := range append(slices.Clone(t.names), t.also...) {
				if err := s.give(ctx, now, n, t.level, id); err != nil {
					return err
				}
			}
			return nil
		}
		names := append(slices.Clone(t.names), t.also...)
		if err := s.undo(ctx, now, func(c Change) bool { return slices.Contains(names, c.Name) }); err != nil {
			return err
		}
		now, err := s.client.loggers(ctx, s.at)
		if err != nil {
			return err
		}
		if t, ok = find(now); !ok || !t.On {
			return nil
		}
		for _, n := range t.names {
			if err := s.give(ctx, now, n, t.silent, id); err != nil {
				return err
			}
		}
		return nil
	})
}
