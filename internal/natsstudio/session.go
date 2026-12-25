package natsstudio

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/nats-io/nats.go"
	js "github.com/nats-io/nats.go/jetstream"
)

// Profiles passed over the bridge are ephemeral. Never serialize them into reports or audit.
type Profile struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLS      bool   `json:"tls"`
	First    bool   `json:"first"`
	CA       string `json:"ca"`
	Cert     string `json:"cert"`
	Key      string `json:"key"`
	User     string `json:"user"`
	Password string `json:"password"`
	Token    string `json:"token"`
	Creds    string `json:"creds"`
	// CredsIn is the container Creds is a path in, "" for this computer: read by who opens the profile.
	CredsIn string `json:"credsIn"`
	// CredsText is a .creds file's content, found in a container.
	CredsText string `json:"-"`
	Domain    string `json:"domain"`
	Write     bool   `json:"write"`
	// Pinned is the certificate the server's own container holds: that very one is trusted, whoever
	// signed it and whatever names it has.
	Pinned *x509.Certificate `json:"-"`
	// Via reaches a server whose port is not published here.
	Via *Via `json:"-"`
}

// Via is the way to a server that this computer cannot reach by itself. Host is a loopback address then.
type Via struct {
	Address string // what the server is called on screen
	Connect func() (net.Conn, error)
	Close   func() // called once the session it is used by has ended; Open's failure leaves it open
}

// Dial makes it a nats.CustomDialer.
func (v *Via) Dial(string, string) (net.Conn, error) { return v.Connect() }

type Connection struct {
	Account  string `json:"account"`
	ID       string `json:"id"`
	Address  string `json:"address"`
	Domain   string `json:"domain"`
	ServerID string `json:"serverID"`
	Cluster  string `json:"cluster"`
	Version  string `json:"version"`
	Name     string `json:"name"`
	Write    bool   `json:"write"`
}

type Command struct {
	file     string
	Op       string `json:"op"`
	Stream   string `json:"stream"`
	Name     string `json:"name"`
	Subject  string `json:"subject"`
	Sequence string `json:"sequence"`
	Body     string `json:"body"`
	Binary   bool   `json:"binary"`
	Offset   string `json:"offset"`
}

type Result struct {
	Items     []string `json:"items,omitempty"`
	Next      string   `json:"next,omitempty"`
	Text      string   `json:"text"`
	At        string   `json:"at"`
	Inventory *Report  `json:"inventory,omitempty"`
	Rows      []Row    `json:"rows,omitempty"`
	Facts     []Fact   `json:"facts,omitempty"`
	Challenge string   `json:"challenge,omitempty"`
	// Total counts the characters when Text is only the beginning. Ref names
	// the answer for Full and Payload.
	Total int    `json:"total,omitempty"`
	Ref   string `json:"ref,omitempty"`
	Save  bool   `json:"save,omitempty"`
}

type Manager struct {
	mu      sync.Mutex
	epoch   uint64
	current *session
	// Held while a stream is closed to its writers.
	critical sync.Mutex
}

type session struct {
	Connection
	ctx      context.Context
	cancel   context.CancelFunc
	nc       *nats.Conn
	dial     func() (*nats.Conn, error)
	critical *sync.Mutex
	via      *Via
	jet      js.JetStream
	prefix   string
	busy     atomic.Bool
	denied   atomic.Uint64
	slow     atomic.Uint64
	pending  *preview
	backup   *backupReceipt
	active   atomic.Pointer[context.CancelFunc]
	answer   atomic.Pointer[answer]
}

var token = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
var hostName = regexp.MustCompile(`^[a-zA-Z0-9.-]+$`)
var invalid = errors.New("invalid")
var changed = errors.New("changed")
var limit = errors.New("limit")
var closed = errors.New("closed")
var disabled = errors.New("disabled")

func options(p Profile) (string, []nats.Option, error) {
	ip := net.ParseIP(p.Host)
	local := ip != nil && ip.IsLoopback()
	if p.Port < 1 || p.Port > 65535 || (!local && !p.TLS) || (ip == nil && (!hostName.MatchString(p.Host) || len(p.Host) > 253)) ||
		(p.Domain != "" && !token.MatchString(p.Domain)) || (p.Password != "" && p.User == "") ||
		(!p.TLS && (p.First || p.CA != "" || p.Cert != "" || p.Key != "")) || (p.Cert == "") != (p.Key == "") {
		return "", nil, invalid
	}
	opts := []nats.Option{nats.Name("Rihtim NATS Studio"), nats.NoReconnect(), nats.IgnoreDiscoveredServers(), nats.Timeout(3 * time.Second)}
	if p.TLS {
		conf := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: p.Host}
		if p.Pinned != nil {
			conf.InsecureSkipVerify = true // VerifyConnection is stricter: one certificate, on every handshake
			conf.VerifyConnection = func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 || !cs.PeerCertificates[0].Equal(p.Pinned) {
					return errors.New("not the server's certificate")
				}
				return nil
			}
		}
		opts = append(opts, nats.Secure(conf))
		if p.First {
			opts = append(opts, nats.TLSHandshakeFirst())
		}
		if p.CA != "" {
			opts = append(opts, nats.RootCAs(p.CA))
		}
		if p.Cert != "" {
			opts = append(opts, nats.ClientCert(p.Cert, p.Key))
		}
	}
	if p.Via != nil {
		opts = append(opts, nats.SetCustomDialer(p.Via))
	}
	modes := 0
	if p.User != "" {
		modes++
		opts = append(opts, nats.UserInfo(p.User, p.Password))
	}
	if p.Token != "" {
		modes++
		opts = append(opts, nats.Token(p.Token))
	}
	if p.Creds != "" {
		modes++
		opts = append(opts, nats.UserCredentials(p.Creds))
	}
	if p.CredsText != "" {
		modes++
		opts = append(opts, nats.UserCredentialBytes([]byte(p.CredsText)))
	}
	if modes > 1 {
		return "", nil, invalid
	}
	return net.JoinHostPort(p.Host, strconv.Itoa(p.Port)), opts, nil
}

func (m *Manager) Close(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeLocked(id)
}

func (m *Manager) closeLocked(id string) {
	if id != "" && (m.current == nil || m.current.ID != id) {
		return
	}
	m.epoch++
	if s := m.current; s != nil {
		s.disconnect()
		m.current = nil
	}
}

func (m *Manager) Open(parent context.Context, p Profile) (Connection, error) {
	addr, opts, err := options(p)
	dialed := addr
	if err != nil {
		return Connection{}, err
	}
	m.mu.Lock()
	m.closeLocked("")
	epoch := m.epoch
	m.mu.Unlock()
	s := &session{prefix: "$JS.API.", critical: &m.critical, via: p.Via}
	if p.Via != nil {
		addr = p.Via.Address
	}
	opts = append(opts, nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, e error) {
		if errors.Is(e, nats.ErrPermissionViolation) {
			s.denied.Add(1)
			if stop := s.active.Load(); stop != nil {
				(*stop)()
			}
		}
		if errors.Is(e, nats.ErrSlowConsumer) {
			s.slow.Add(1)
		}
	}))
	s.dial = func() (*nats.Conn, error) { return nats.Connect("nats://"+dialed, opts...) }
	nc, err := s.dial()
	if err != nil {
		if errors.Is(err, nats.ErrAuthorization) || errors.Is(err, nats.ErrAuthExpired) || errors.Is(err, nats.ErrAuthRevoked) {
			return Connection{}, errors.New("auth")
		}
		return Connection{}, errors.New("connection")
	}
	s.nc = nc
	if p.Domain != "" {
		s.prefix = "$JS." + p.Domain + ".API."
		s.jet, err = js.NewWithDomain(nc, p.Domain)
	} else {
		s.jet, err = js.New(nc)
	}
	s.Connection = Connection{ID: rand.Text(), Address: addr, Domain: p.Domain, ServerID: nc.ConnectedServerId(), Cluster: nc.ConnectedClusterName(), Version: nc.ConnectedServerVersion(), Name: nc.ConnectedServerName(), Write: p.Write}
	probe, stop := context.WithTimeout(parent, 800*time.Millisecond)
	if raw, e := s.identity(probe); e == nil {
		var who struct {
			Server struct{ ID string }
			Data   struct{ Account string }
		}
		if json.Unmarshal(raw, &who) == nil && who.Server.ID == s.ServerID {
			s.Account = who.Data.Account
		}
	}
	stop()
	s.Write = s.Write && s.Account != ""
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil || s.ServerID == "" || parent.Err() != nil || epoch != m.epoch {
		nc.Close()
		return Connection{}, closed
	}
	s.ctx, s.cancel = context.WithCancel(parent)
	m.current = s
	return s.Connection, nil
}

// identity asks who this connection is. Behind a leaf node the servers on both
// sides answer, in any order, so wait for the one connected to.
func (s *session) identity(ctx context.Context) (json.RawMessage, error) {
	inbox := nats.NewInbox()
	sub, e := s.nc.SubscribeSync(inbox)
	if e != nil {
		return nil, e
	}
	defer sub.Unsubscribe()
	if e = s.nc.PublishRequest("$SYS.REQ.USER.INFO", inbox, []byte("{}")); e != nil {
		return nil, e
	}
	for {
		m, e := sub.NextMsgWithContext(ctx)
		if e != nil {
			return nil, e
		}
		if len(m.Data) == 0 && m.Header.Get("Status") == "503" {
			return nil, nats.ErrNoResponders
		}
		var who struct{ Server struct{ ID string } }
		if utf8.Valid(m.Data) && json.Unmarshal(m.Data, &who) == nil && who.Server.ID == s.ServerID {
			return m.Data, nil
		}
	}
}

func (m *Manager) Run(id string, c Command) (Result, error) {
	m.mu.Lock()
	s := m.current
	m.mu.Unlock()
	if s == nil || s.ID != id || !s.nc.IsConnected() {
		return Result{}, closed
	}
	if !s.busy.CompareAndSwap(false, true) {
		return Result{}, errors.New("busy")
	}
	defer s.busy.Store(false)
	if len(c.Body) > 2<<20 || len(c.Stream)+len(c.Subject)+len(c.Name)+len(c.Sequence)+len(c.Offset) > 2048 {
		return Result{}, limit
	}
	duration := 12 * time.Second
	if c.Op == "snapshot" || c.Op == "commit" {
		duration = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(s.ctx, duration)
	defer cancel()
	s.active.Store(&cancel)
	defer s.active.Store(nil)
	denied := s.denied.Load()
	var r Result
	var err error
	if c.Op == "commit" {
		r, err = s.commit(ctx, c)
	} else {
		s.pending = nil
		if writes[c.Op] {
			r, err = s.prepare(ctx, c)
		} else {
			r, err = s.read(ctx, c)
		}
	}
	if err == kept || err == held || err == refused {
		// Nothing was deleted, and that is certain.
		return Result{}, err
	}
	if c.Op == "commit" && ((err != nil && err != changed && err != invalid) || s.ctx.Err() != nil || denied != s.denied.Load()) {
		return Result{}, errors.New("uncertain")
	}
	if s.ctx.Err() != nil {
		return Result{}, closed
	}
	if denied != s.denied.Load() {
		return Result{}, errors.New("denied")
	}
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, nats.ErrTimeout):
			return Result{}, errors.New("timeout")
		case errors.Is(err, nats.ErrNoResponders):
			return Result{}, errors.New("unavailable")
		case errors.Is(err, js.ErrMsgNotFound), errors.Is(err, js.ErrStreamNotFound), errors.Is(err, js.ErrConsumerNotFound), errors.Is(err, js.ErrKeyNotFound), errors.Is(err, js.ErrObjectNotFound):
			return Result{}, errors.New("missing")
		case err == invalid || err == limit || err == changed || err == closed || err == disabled || err == needBackup || err == unsupported || err == unsafePeer || err == crowded:
			return Result{}, err
		default:
			return Result{}, errors.New("api")
		}
	}
	s.hold(c.Op, &r)
	r.At = stamp()
	return r, nil
}

func result(v any) (Result, error) {
	// The panel shows this as plain text. Web escaping would only change what
	// a subject such as "orders.>" looks like.
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	if b.Len() > 4<<20 {
		return Result{}, limit
	}
	return Result{Text: strings.TrimSuffix(readable(b.Bytes()), "\n")}, err
}

// The server web-escapes its own answers. Undo only that, on whole escapes,
// so that a literal backslash in a payload stays what it is.
func readable(b []byte) string {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 == len(b) {
			out = append(out, b[i])
			continue
		}
		if i+6 <= len(b) {
			switch strings.ToLower(string(b[i : i+6])) {
			case `\u003c`:
				out, i = append(out, '<'), i+5
				continue
			case `\u003e`:
				out, i = append(out, '>'), i+5
				continue
			case `\u0026`:
				out, i = append(out, '&'), i+5
				continue
			}
		}
		out = append(out, b[i], b[i+1])
		i++
	}
	return string(out)
}

func subject(v string, wild bool) bool {
	if v == "" || strings.ContainsAny(v, " \t\r\n\x00") {
		return false
	}
	parts := strings.Split(v, ".")
	for i, p := range parts {
		if p == "" || strings.ContainsAny(p, "*>") && !(wild && (p == "*" || p == ">" && i == len(parts)-1)) {
			return false
		}
	}
	return true
}

func seq(v string) (uint64, error) {
	n, e := strconv.ParseUint(v, 10, 64)
	if e != nil || strconv.FormatUint(n, 10) != v {
		return 0, invalid
	}
	return n, nil
}
