package natsstudio

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"strconv"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	js "github.com/nats-io/nats.go/jetstream"
)

// NATS has no "delete only if unchanged". A message stored between the last
// check and the deletion would be lost, although its sender got a
// confirmation. So a stream is closed to writers first, checked once more, and
// deleted only then. If anything is different, its config is put back.

// Nothing was deleted and the stream works as before.
var kept = errors.New("kept")

// Nothing was deleted, but the config could not be put back.
var held = errors.New("held")

var refused = errors.New("denied")
var gone = errors.New("gone")

const holdPrefix = "_RIHTIM_HOLD."

// How long the config is tried to be put back, on a new connection if needed.
var reopenLimit = 15 * time.Second

const wrongLastSequence = 10071

type deletion struct {
	Created string
	Config  json.RawMessage
	State   struct {
		Last      uint64 `json:"last_seq"`
		First     uint64 `json:"first_seq"`
		Messages  uint64 `json:"messages"`
		Consumers uint64 `json:"consumer_count"`
	}
	Consumers map[string]string
}

// deleteStream deletes exactly what the confirmed plan showed.
func (s *session) deleteStream(ctx context.Context, name, proof string) (Result, error) {
	var plan deletion
	var conf struct {
		Mirror json.RawMessage
		Sealed bool
	}
	if json.Unmarshal([]byte(proof), &plan) != nil || json.Unmarshal(plan.Config, &conf) != nil || plan.Created == "" {
		return Result{}, kept
	}
	// From here on closing the panel waits, so that a stream is never left
	// closed to its writers.
	s.critical.Lock()
	defer s.critical.Unlock()
	if ctx.Err() != nil {
		return Result{}, kept
	}
	// Clients cannot write to a mirror or a sealed stream.
	writable := len(conf.Mirror) == 0 && !conf.Sealed
	if writable {
		if e := s.closeToWriters(ctx, name, plan); e != nil {
			return Result{}, e
		}
	}
	back := func() error {
		if !writable {
			return kept
		}
		return s.reopen(ctx, name, plan)
	}
	if !s.unchanged(ctx, name, plan) {
		if e := back(); e != nil && e != gone {
			return Result{}, e
		}
		return Result{}, kept
	}
	d, e := s.api(ctx, "STREAM.DELETE."+name, struct{}{})
	if e == nil {
		_, e = s.api(ctx, "STREAM.INFO."+name, struct{}{})
		if errors.Is(e, js.ErrStreamNotFound) {
			return result(d)
		}
	}
	// No clear answer: the server says which of the two it is.
	switch e := back(); e {
	case gone:
		return result(map[string]bool{"success": true})
	case nil:
		return Result{}, kept
	default:
		if !writable {
			return Result{}, errors.New("uncertain")
		}
		return Result{}, e
	}
}

func (s *session) unchanged(ctx context.Context, name string, plan deletion) bool {
	d, e := s.api(ctx, "STREAM.INFO."+name, struct{}{})
	var now deletion
	if e != nil || json.Unmarshal(d, &now) != nil || now.Created != plan.Created || now.State != plan.State {
		return false
	}
	if plan.Consumers == nil {
		return true
	}
	pos, e := s.positions(ctx, name)
	return e == nil && maps.Equal(pos, plan.Consumers)
}

// closeToWriters gives the stream a subject nobody else knows, then waits until
// everything that reached it earlier is stored. On an error the stream is open
// again, unless the error is held.
func (s *session) closeToWriters(ctx context.Context, name string, plan deletion) error {
	config := map[string]json.RawMessage{}
	if json.Unmarshal(plan.Config, &config) != nil {
		return kept
	}
	hold := holdPrefix + rand.Text()
	config["subjects"], _ = json.Marshal([]string{hold})
	// The question below needs an answer.
	config["no_ack"] = json.RawMessage("false")
	config["max_msg_size"] = json.RawMessage("-1")
	denied := s.denied.Load()
	_, e := s.api(ctx, "STREAM.UPDATE."+name, config)
	switch {
	case e == nil:
	case denied != s.denied.Load():
		return refused
	case errors.Is(e, js.ErrStreamNotFound), errors.Is(e, apiFailure), errors.Is(e, disabled), errors.Is(e, nats.ErrNoResponders):
		// A clear no: nothing was changed.
		return kept
	default:
		// It may still be on its way. Let it land before undoing it.
		time.Sleep(time.Second)
		if e := s.reopen(ctx, name, plan); e != nil && e != gone {
			return e
		}
		return kept
	}
	if !s.settled(ctx, name, hold, plan.State.Last) {
		if e := s.reopen(ctx, name, plan); e != nil && e != gone {
			return e
		}
		return kept
	}
	return nil
}

// The server confirms a message to the network before it is stored. This one
// queues up behind them and cannot be stored itself: it expects a last message
// ID that no message has. The refusal says whether the last sequence was right.
func (s *session) settled(ctx context.Context, name, subject string, last uint64) bool {
	m := nats.NewMsg(subject)
	m.Header.Set(js.ExpectedStreamHeader, name)
	m.Header.Set(js.ExpectedLastSeqHeader, strconv.FormatUint(last, 10))
	m.Header.Set(js.ExpectedLastMsgIDHeader, rand.Text())
	answer, e := s.nc.RequestMsgWithContext(ctx, m)
	if e != nil {
		return false
	}
	var v struct {
		Error *struct {
			ErrCode int `json:"err_code"`
		}
	}
	// Any other refusal is an answer from behind the queue as well. The state
	// is compared next.
	return json.Unmarshal(answer.Data, &v) == nil && v.Error != nil && v.Error.ErrCode != wrongLastSequence
}

// reopen puts the config back. It returns gone if the stream no longer exists,
// and held if it gave up. It does not stop with the session or its connection.
func (s *session) reopen(ctx context.Context, name string, plan deletion) error {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), reopenLimit)
	defer stop()
	for {
		e := s.tryReopen(ctx, name, plan)
		if e == nil || e == gone {
			return e
		}
		select {
		case <-ctx.Done():
			return held
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (s *session) tryReopen(ctx context.Context, name string, plan deletion) error {
	ctx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	via := s
	if !s.nc.IsConnected() {
		nc, e := s.dial()
		if e != nil {
			return e
		}
		defer nc.Close()
		via = &session{Connection: s.Connection, prefix: s.prefix, nc: nc}
	}
	now, e := via.streamStamp(ctx, name)
	if errors.Is(e, js.ErrStreamNotFound) || e == nil && now.Created != plan.Created {
		return gone
	}
	if e != nil {
		return e
	}
	if _, e = via.api(ctx, "STREAM.UPDATE."+name, plan.Config); errors.Is(e, js.ErrStreamNotFound) {
		return gone
	} else if e != nil {
		return e
	}
	if now, e = via.streamStamp(ctx, name); e != nil {
		return e
	}
	if !sameSubjects(json.RawMessage(now.Config), plan.Config) {
		return changed
	}
	return nil
}

func sameSubjects(a, b json.RawMessage) bool {
	var x, y struct{ Subjects json.RawMessage }
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && bytes.Equal(x.Subjects, y.Subjects)
}

// Shutdown closes the session and waits for a deletion that is being finished
// or undone, but never longer than limit.
func (m *Manager) Shutdown(limit time.Duration) {
	m.Close("")
	end := time.Now().Add(limit)
	for !m.critical.TryLock() {
		if time.Now().After(end) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.critical.Unlock()
}

// The connection is closed at once, or as soon as a deletion is done with it.
func (s *session) disconnect() {
	s.cancel()
	if s.critical.TryLock() {
		s.leave()
		s.critical.Unlock()
		return
	}
	go func(lock *sync.Mutex) {
		lock.Lock()
		defer lock.Unlock()
		s.leave()
	}(s.critical)
}

func (s *session) leave() {
	s.nc.Close()
	if s.via != nil && s.via.Close != nil {
		go s.via.Close() // the engine takes seconds to remove a helper
	}
}
