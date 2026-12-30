package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
	"github.com/chtcngz/rihtim/internal/ownengine/outside"
)

// Engines has the versions of Docker that came by an update, each in a folder of its own; EngineLink
// leads to the one to run. Without it the first one is run, in /usr/local/bin.
const (
	Engines    = "/usr/local/lib/rihtim"
	EngineLink = Engines + "/docker"
)

// Server is the agent's side of the channel.
type Server struct {
	Engine *Supervisor
	Socket string // the engine's
	Logs   []string
	Disk   Disk

	mu sync.Mutex
	// What was said last of the room on Windows.
	free, file int64
	told, runs bool

	sess channel.Session
	net  Network

	// The proxy and the name server at channel.Gate are there.
	gate bool
	web  outside.Web
	// route has what the containers send go by way of Windows, or not.
	route func(byWindows bool) error
	// names is WSL's own name server, for when Windows cannot be asked.
	names string
}

// Network is how the engine reaches the world.
type Network struct {
	// By way of Windows; the engine's own way out otherwise.
	ByWindows bool `json:"byWindows"`
	// Windows trusts certificates the running engine does not know yet: it reads them as it starts.
	NewRoots bool `json:"newRoots,omitempty"`
	// The certificates this computer's Windows trusts beside the world's usual ones.
	Roots []string `json:"roots,omitempty"`
}

// Handler is what the helper asks the agent itself.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		st := s.Engine.Status()
		if s.Disk != nil {
			st.ReadOnly, st.Used = s.Disk.ReadOnly(), s.Disk.Used()
			_ = s.leaveRoom(false)
		}
		tell(w, st)
	})
	mux.HandleFunc("POST /room", func(w http.ResponseWriter, r *http.Request) {
		free, err := strconv.ParseInt(r.FormValue("free"), 10, 64)
		file, err2 := strconv.ParseInt(r.FormValue("file"), 10, 64)
		if err = errors.Join(err, err2); err == nil && s.Disk != nil {
			s.mu.Lock()
			s.free, s.file, s.told = free, file, true
			s.mu.Unlock()
			err = s.leaveRoom(true)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	mux.HandleFunc("POST /start", func(http.ResponseWriter, *http.Request) { s.Engine.Start() })
	mux.HandleFunc("POST /stop", func(http.ResponseWriter, *http.Request) { s.Engine.Stop() })
	mux.HandleFunc("GET /logs", func(w http.ResponseWriter, _ *http.Request) { tell(w, s.logs()) })
	mux.HandleFunc("GET /network", func(w http.ResponseWriter, _ *http.Request) { tell(w, s.Network()) })
	mux.HandleFunc("POST /network/way", func(w http.ResponseWriter, r *http.Request) {
		if err := s.setWay(r.FormValue("windows") == "true"); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	mux.HandleFunc("POST /network/roots", func(w http.ResponseWriter, r *http.Request) {
		if err := s.setRoots(io.LimitReader(r.Body, 16<<20)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	mux.HandleFunc("GET /network/check", func(w http.ResponseWriter, r *http.Request) {
		tell(w, s.check(r.Context(), r.FormValue("host"), r.FormValue("address"), r.FormValue("only") == "direct"))
	})
	return mux
}

// startsWithin is what the containers that ran have to start in, once the engine runs.
const startsWithin = time.Minute

// leaveRoom goes by what is known of the room on Windows: when that is new, and when the engine began to
// run or ended since. Those containers that come with the engine have a while to start too.
func (s *Server) leaveRoom(isNew bool) error {
	st := s.Engine.Status()
	runs := st.State == Running && time.Since(st.Since) > startsWithin
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.told || !isNew && runs == s.runs {
		return nil
	}
	s.runs = runs
	return s.Disk.Leave(s.free, s.file, runs)
}

// logs are the ends of the engine's and the agent's logs, by their names.
func (s *Server) logs() map[string]string {
	out := map[string]string{}
	for _, f := range s.Logs {
		if l := tail(f, 0, 2000); len(l) > 0 {
			out[filepath.Base(f)] = strings.Join(l, "\n") + "\n"
		}
	}
	return out
}

func tell(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Attach serves the helper at the other end of c, until it is gone. A new helper takes the place of
// the one before.
func (s *Server) Attach(c net.Conn) error {
	sess, err := channel.Server(c)
	if err != nil {
		return err
	}
	s.mu.Lock()
	before := s.sess
	s.sess = sess
	s.mu.Unlock()
	if before.Session != nil {
		before.Close()
	}
	own := channel.NewListener()
	web := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: time.Minute}
	go web.Serve(own)
	defer web.Close()
	defer own.Close()
	return sess.Serve(func(k channel.Kind, port int, c net.Conn) {
		var to net.Conn
		var err error
		switch k {
		case channel.Agent:
			own.Put(c)
			return
		case channel.Docker:
			to, err = net.Dial("unix", s.Socket)
		case channel.Port:
			to, err = net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 10*time.Second)
		default:
			c.Close()
			return
		}
		if err != nil {
			c.Close()
			return
		}
		channel.Join(to.(interface {
			net.Conn
			CloseWrite() error
		}), c)
	})
}

// hostTimeout is how long Windows has to answer.
const hostTimeout = 10 * time.Second

// Host opens a port of Windows; an error where nothing listens on it.
func (s *Server) Host(ctx context.Context, port int) (net.Conn, error) {
	return s.session().DialHost(ctx, port)
}

func (s *Server) session() channel.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sess
}
