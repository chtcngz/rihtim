package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// Server is the agent's side of the channel.
type Server struct {
	Engine *Supervisor
	Socket string // the engine's

	mu   sync.Mutex
	sess channel.Session
}

// Handler is what the helper asks the agent itself.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Engine.Status())
	})
	mux.HandleFunc("POST /start", func(http.ResponseWriter, *http.Request) { s.Engine.Start() })
	mux.HandleFunc("POST /stop", func(http.ResponseWriter, *http.Request) { s.Engine.Stop() })
	return mux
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
	s.mu.Lock()
	sess := s.sess
	s.mu.Unlock()
	return sess.DialHost(ctx, port)
}
