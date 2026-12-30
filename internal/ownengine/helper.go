package ownengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// Status is the engine as the helper sees it.
type Status struct {
	State string    `json:"state"` // starting | running | stopped | failed | asleep
	Since time.Time `json:"since"`
	// Why it does not run; while it starts, why it went away.
	Problem *Problem `json:"problem,omitempty"`
	// The helper's own: the app it came with, and its process.
	App string `json:"app"`
	PID int    `json:"pid"`
	// The engine also answers at Docker's usual address, which every tool on Windows knows.
	Usual bool `json:"usual"`
	// There is so little room on the disk that the engine is not let write anymore.
	Full bool `json:"full,omitempty"`
	// How much of its disk is taken, in bytes, as last seen.
	Used int64 `json:"used,omitempty"`
	// After how many minutes without use it is closed; 0: never.
	NapAfter int `json:"napAfter"`
	// What keeps it open: the last request that was a use of it, and those under way, longest first.
	LastUse string   `json:"lastUse,omitempty"`
	InUse   []string `json:"inUse,omitempty"`
}

// Channel is one wsl.exe that speaks to the agent.
type Channel struct {
	io.ReadWriteCloser
	// Said gives what it wrote as errors, once it has ended.
	Said func() string
}

// Helper keeps the engine running and is its address on Windows. It runs apart from the window: the
// containers go on when that is closed.
type Helper struct {
	App    string
	Events *Events
	// Connect starts the agent in the distribution, and the distribution with it.
	Connect func(ctx context.Context) (Channel, error)
	// End ends the distribution, and nothing else of WSL.
	End func(ctx context.Context) error
	// Owner tells which program holds a port of Windows; "" for none, WSL and the helper.
	Owner func(port int) string
	// Busy tells whether anything listens on it.
	Busy func(port int) bool
	// Pauses between attempts; after the last one it is left until somebody starts it.
	Pauses []time.Duration
	// Tick is how often the agent is asked while the engine starts, and a tenth of how often when it runs.
	Tick time.Duration
	// Patience is how long the engine's side may give no answer before the connection is given up, and all
	// that runs there with it; one look waits a thirtieth of that. The time a computer sleeps does not
	// count but for one look. 0: five minutes.
	Patience time.Duration
	// Net is Windows' network; Dir is where what is known of it is kept.
	Net Net
	Dir string
	// Room tells what is free on Windows' disk and how large the file is the engine's disk is in, in bytes.
	Room func() (free, file int64, err error)
	// RoomEvery is how often it is looked at.
	RoomEvery time.Duration
	// Anew has WSL let go of the engine's disk, which needs all of WSL to end: it refuses where other
	// distributions run.
	Anew func(ctx context.Context) error

	// NapAfter takes the place of what the person chose, for tests.
	NapAfter *time.Duration

	way   *way
	proxy *Proxy
	ports *ports

	closing  sync.Mutex // held while the engine is stopped and its distribution ended
	mu       sync.Mutex
	status   Status
	sess     channel.Session
	wanted   bool
	stops    int            // how often it was asked to stop
	looking  sync.WaitGroup // what watches the network; it may still be asking Windows as its connection ends
	since    time.Time      // of the agent's status taken last
	uses     map[*use]bool  // requests under way
	used     time.Time      // when it was used last
	napAfter time.Duration  // how long it is left open without use; 0: always
	changed  chan struct{}  // closed, and made anew, at every change of status
	wake     chan struct{}
}

func (h *Helper) setUp() {
	h.wanted, h.changed, h.wake = true, make(chan struct{}), make(chan struct{}, 1)
	h.uses = map[*use]bool{}
	h.used, h.napAfter = time.Now(), h.readNap()
	h.status = Status{State: agent.Starting, Since: time.Now(), App: h.App, PID: os.Getpid(), NapAfter: int(h.napAfter / time.Minute)}
	dial := func() (net.Conn, error) { return h.session().Dial(channel.Docker, 0) }
	h.way = newWay(h.Net, h.Dir)
	h.proxy = NewProxy(dial, h.up, h.Owner)
	h.proxy.Use = h.use
	h.ports = &ports{proxy: h.proxy, busy: h.Busy, grace: 2 * time.Second,
		dial: func(n int) (net.Conn, error) { return h.session().Dial(channel.Port, n) }}
}

func (h *Helper) session() channel.Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sess
}

func (h *Helper) Status() Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.status
	st.InUse = h.inUse()
	return st
}

func (h *Helper) update(do func(*Status)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tell(do)
}

// tell is update where h.mu is held.
func (h *Helper) tell(do func(*Status)) {
	before := h.status.State
	do(&h.status)
	if h.status.State != before {
		h.status.Since = time.Now()
	}
	close(h.changed)
	h.changed = make(chan struct{})
}

func (h *Helper) set(state string, p *Problem) {
	h.update(func(s *Status) { s.State, s.Problem = state, p })
}

// up waits for an engine that is starting: a docker command given right after the computer was turned
// on does not fail for it.
func (h *Helper) up(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for {
		h.mu.Lock()
		s, changed := h.status, h.changed
		h.mu.Unlock()
		switch s.State {
		case agent.Running:
			return nil
		case agent.Stopped:
			return errors.New("Rıhtım's Docker engine is stopped")
		case Asleep:
			return errAsleep
		case agent.Failed:
			return fmt.Errorf("Rıhtım's Docker engine does not run: %w", s.Problem)
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return errors.New("Rıhtım's Docker engine is still starting")
		}
	}
}

func (h *Helper) want(on bool) {
	h.mu.Lock()
	h.wanted = on
	if !on {
		h.stops++
	}
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *Helper) stopped() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stops
}

func (h *Helper) isWanted() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.wanted
}

// Run keeps the engine running until ctx ends; it goes on running then.
func (h *Helper) Run(ctx context.Context) {
	failed := 0
	for ctx.Err() == nil {
		if !h.isWanted() || h.Status().State == Asleep {
			select {
			case <-ctx.Done():
				return
			case <-h.wake:
			}
			failed = 0
			continue
		}
		began, stops := time.Now(), h.stopped()
		p := h.hold(ctx)
		if ctx.Err() != nil {
			return
		}
		if p == nil { // closed for want of use, and maybe asked for since
			continue
		}
		if !h.isWanted() || h.stopped() != stops { // asked for, and maybe wanted again since
			continue
		}
		if torn(p) {
			if err := h.Anew(ctx); err != nil {
				p = &Problem{Code: WSLHeld, Text: err.Error()}
			}
		}
		if time.Since(began) > time.Minute {
			failed = 0
		}
		if lasting(p.Code) || failed >= len(h.Pauses) {
			h.Events.Add("failed", p)
			h.mu.Lock()
			h.wanted = false
			h.mu.Unlock()
			h.set(agent.Failed, p)
			continue
		}
		h.Events.Add("lost", p)
		h.set(agent.Starting, p)
		select {
		case <-ctx.Done():
		case <-h.wake:
		case <-time.After(h.Pauses[failed]):
		}
		failed++
	}
}

// hold keeps one connection to the agent for as long as it lasts, and tells how it ended; nil: it was
// closed because nobody used it.
func (h *Helper) hold(ctx context.Context) *Problem {
	c, err := h.Connect(ctx)
	if err != nil {
		return diagnose(err.Error(), nil)
	}
	defer c.Close()
	sess, err := channel.Client(c)
	if err != nil {
		return diagnose(err.Error(), nil)
	}
	defer sess.Close()
	h.mu.Lock()
	h.sess = sess
	h.mu.Unlock()
	go sess.Serve(h.fromContainer)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer h.proxy.client.CloseIdleConnections()
	stop := context.AfterFunc(ctx, func() { sess.Close() })
	defer stop()
	reached := false
	watching := false
	var crashes time.Time // the last one told
	unanswered := 0       // looks in a row
	for {
		var st agent.Status
		if err := h.ask(ctx, http.MethodGet, "/status", &st); err != nil {
			if !sess.IsClosed() && ctx.Err() == nil {
				// It is still there and did not answer in time: a computer that woke up, or a busy one.
				if unanswered++; unanswered == 1 {
					note.Warn("the engine's side does not answer", "err", err)
				}
				if unanswered < looksBeforeGivenUp && !h.pause(ctx, sess, h.Tick) {
					continue
				}
			}
			break
		}
		if unanswered > 0 {
			note.Info("the engine's side answers again", "unanswered", unanswered)
			unanswered = 0
		}
		if st.Used > 0 && far(st.Used, h.Status().Used) {
			h.update(func(s *Status) { s.Used = st.Used })
		}
		if !reached {
			reached = true
			h.looking.Go(func() { h.watchNetwork(ctx) })
			h.looking.Go(func() { h.watchRoom(ctx) })
			if n := len(st.Crashes); n > 0 { // of the time before this helper
				crashes = st.Crashes[n-1].At
			}
			if st.State == agent.Stopped || st.State == agent.Failed { // whoever connects wants it to run
				_ = h.ask(ctx, http.MethodPost, "/start", nil)
				continue
			}
		}
		for _, x := range st.Crashes {
			if x.At.After(crashes) {
				crashes = x.At
				h.Events.Add("crashed", diagnose(x.Reason, x.Lines))
			}
		}
		if st.ReadOnly && h.isWanted() {
			if h.roomy() {
				_ = h.ask(ctx, http.MethodPost, "/stop", nil)
				sess.Close()
				c.Close()
				_ = h.End(ctx)
				return readOnly()
			}
			if now := h.Status(); now.State != agent.Failed {
				h.set(agent.Failed, readOnly())
				h.Events.Add("failed", readOnly())
			}
			if h.pause(ctx, sess, h.Tick*10) {
				break
			}
			continue
		}
		h.take(st)
		if st.State == agent.Running && !watching {
			watching = true
			go h.ports.watch(ctx)
		}
		if h.napped(ctx, func() error {
			err := h.ask(ctx, http.MethodPost, "/stop", nil)
			sess.Close()
			c.Close()
			return errors.Join(err, h.End(ctx))
		}) {
			return nil
		}
		every := h.Tick
		if st.State == agent.Running {
			every *= 10
		}
		if h.pause(ctx, sess, every) {
			break
		}
	}
	sess.Close()
	c.Close()
	said := ""
	if c.Said != nil {
		said = c.Said()
	}
	if reached {
		if unanswered >= looksBeforeGivenUp {
			// WSL has to let go of what stands still, or every new connection waits for it as well.
			end, cancel := context.WithTimeout(ctx, 3*time.Minute)
			if err := h.End(end); err != nil {
				note.Warn("the distribution that does not answer was not ended", "err", err)
			}
			cancel()
			return &Problem{Code: WSLStopped, Text: "WSL gave no answer for " + h.patience().String()}
		}
		if said != "" {
			said = ": " + said
		}
		return &Problem{Code: WSLStopped, Text: "WSL ended the engine's distribution" + said}
	}
	if said == "" {
		said = "the engine's distribution did not answer"
	}
	return diagnose(said, nil)
}

const looksBeforeGivenUp = 30

func (h *Helper) patience() time.Duration {
	if h.Patience == 0 {
		return 5 * time.Minute
	}
	return h.Patience
}

// answers tells whether the engine's side is there at all, rather than standing still.
func (h *Helper) answers(ctx context.Context) bool {
	for range 2 { // the first look may have begun before the computer slept
		if h.ask(ctx, http.MethodGet, "/status", nil) == nil {
			return true
		}
	}
	return false
}

// pause waits, and tells whether the connection ended meanwhile.
func (h *Helper) pause(ctx context.Context, sess channel.Session, d time.Duration) (ended bool) {
	select {
	case <-ctx.Done():
		return true
	case <-sess.CloseChan():
		return true
	case <-time.After(d):
		return false
	}
}

// take makes the agent's status the helper's.
func (h *Helper) take(st agent.Status) {
	if !h.isWanted() {
		return
	}
	var p *Problem
	if st.Reason != "" {
		var rows []string
		if n := len(st.Crashes); n > 0 {
			rows = st.Crashes[n-1].Lines
		}
		p = diagnose(st.Reason, rows)
		if p.Code == Crashed && h.Status().Full {
			p.Code = DiskFull
		}
	}
	now := h.Status()
	h.mu.Lock()
	again := !h.since.Equal(st.Since)
	h.since = st.Since
	h.mu.Unlock()
	// It may have ended and come back between two looks.
	if !again && now.State == st.State && (p == nil) == (now.Problem == nil) {
		return
	}
	if st.State == agent.Starting && p == nil {
		p = now.Problem // it went away and comes back: why is still worth telling
	}
	h.update(func(s *Status) {
		s.State, s.Problem = st.State, p
		if again {
			s.Since = time.Now()
		}
	})
	switch st.State {
	case agent.Running:
		if again || now.State != agent.Running {
			h.Events.Add("started", nil)
		}
	case agent.Failed:
		h.Events.Add("failed", p)
	}
}

func (h *Helper) ask(ctx context.Context, method, path string, into any) error {
	return h.send(ctx, method, path, nil, into)
}

func (h *Helper) send(ctx context.Context, method, path string, body []byte, into any) error {
	limit := h.patience() / looksBeforeGivenUp
	if path == "/stop" {
		limit = 2 * time.Minute
	}
	if strings.HasPrefix(path, "/network/") {
		limit = 40 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(context.Context, string, string) (net.Conn, error) {
		return h.session().Dial(channel.Agent, 0)
	}}}
	return request(ctx, &c, method, path, body, into)
}

func request(ctx context.Context, c *http.Client, method, path string, body []byte, into any) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://rihtim"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r, err := c.Do(req)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 4<<10))
		return fmt.Errorf("%s: %s", r.Status, b)
	}
	if into == nil {
		return nil
	}
	return json.NewDecoder(r.Body).Decode(into)
}

// fromContainer is a connection the engine's side opened: to host.docker.internal, or to the world.
func (h *Helper) fromContainer(k channel.Kind, port int, c net.Conn) {
	switch k {
	case channel.Host:
	case channel.TCP:
		h.way.tcp(c)
		return
	case channel.UDP:
		h.way.udp(c)
		return
	case channel.Web:
		h.way.web.Serve(c)
		return
	case channel.Name:
		h.way.name(c)
		return
	default:
		c.Close()
		return
	}
	var to net.Conn
	var err error
	// A program may listen on IPv6's localhost alone.
	for _, ip := range []string{"127.0.0.1", "::1"} {
		if to, err = net.DialTimeout("tcp", net.JoinHostPort(ip, strconv.Itoa(port)), 5*time.Second); err == nil {
			if channel.Opened(c) != nil {
				break
			}
			channel.Join(to.(*net.TCPConn), c)
			return
		}
	}
	if to != nil {
		to.Close()
	}
	c.Close()
}

// Start has the engine run; it returns at once.
func (h *Helper) Start() {
	was := h.Status().State
	switch was {
	case agent.Running, agent.Starting:
		if h.isWanted() {
			return
		}
	}
	h.set(agent.Starting, nil)
	h.want(true)
	if was == Asleep { // it is closed to the end first, and comes up with its distribution
		return
	}
	// Given up while the distribution goes on: the agent is still there.
	go func() { _ = h.ask(context.Background(), http.MethodPost, "/start", nil) }()
}

// Stop ends the engine and its distribution, and returns once they have.
func (h *Helper) Stop(ctx context.Context) error {
	h.want(false)
	h.closing.Lock() // it may just be closed for want of use
	defer h.closing.Unlock()
	var err error
	if s := h.session(); s.Session != nil && !s.IsClosed() {
		if h.answers(ctx) { // else there is nobody to stop it nicely, and its distribution is ended as it is
			err = h.ask(ctx, http.MethodPost, "/stop", nil)
		}
		s.Close()
	}
	err = errors.Join(err, h.End(ctx))
	h.set(agent.Stopped, nil)
	h.Events.Add("stopped", nil)
	return err
}

// Control is what the window asks the helper.
func (h *Helper) Control(quit func()) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h.Status())
	})
	mux.HandleFunc("POST /start", func(http.ResponseWriter, *http.Request) { h.Start() })
	mux.HandleFunc("POST /stop", func(w http.ResponseWriter, r *http.Request) {
		if err := h.Stop(context.WithoutCancel(r.Context())); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	tell := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	// Something is being done with it, a new version put in say: it is not closed meanwhile.
	mux.HandleFunc("POST /stay", func(http.ResponseWriter, *http.Request) { h.stay("it is being changed") })
	mux.HandleFunc("POST /nap", func(w http.ResponseWriter, r *http.Request) {
		if err := h.chooseNap(r.FormValue("after")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	})
	mux.HandleFunc("GET /network", func(w http.ResponseWriter, r *http.Request) { tell(w, h.networkState(r.Context())) })
	mux.HandleFunc("GET /logs", func(w http.ResponseWriter, r *http.Request) {
		var logs map[string]string
		if err := h.ask(r.Context(), http.MethodGet, "/logs", &logs); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		tell(w, logs)
	})
	mux.HandleFunc("POST /network/way", func(w http.ResponseWriter, r *http.Request) {
		if err := h.way.choose(r.FormValue("way")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	})
	mux.HandleFunc("POST /network/check", func(w http.ResponseWriter, r *http.Request) {
		host := r.FormValue("host")
		if host == "" {
			host = checkHost
		}
		tell(w, h.checkNetwork(r.Context(), host))
	})
	// The helper leaves; the engine goes on, for a newer helper that comes at once.
	mux.HandleFunc("POST /quit", func(http.ResponseWriter, *http.Request) { go quit() })
	return mux
}
