package natsstudio

import (
	"crypto/rand"
	"encoding/json"
	"unicode/utf8"
)

// The webview keeps several copies of each answer it is handed and is slow to
// return them. Send what a screen can show and hold the rest here, for the
// one answer on screen.
const maxShown = 65536

type answer struct {
	ref     string
	text    string
	payload []byte
}

var savable = map[string]bool{"message": true, "key": true, "object": true, "commit": true}

func (s *session) hold(op string, r *Result) {
	s.answer.Store(nil)
	a := &answer{ref: rand.Text(), text: r.Text}
	if savable[op] {
		var v struct {
			Base64 *[]byte `json:"base64"`
			Data   *[]byte `json:"data"`
		}
		if json.Unmarshal([]byte(r.Text), &v) == nil {
			if v.Base64 != nil {
				a.payload, r.Save = *v.Base64, true
			} else if v.Data != nil {
				a.payload, r.Save = *v.Data, true
			}
		}
	}
	if len(r.Text) > maxShown {
		n := 0
		for i := range r.Text {
			if n == maxShown {
				// A copy, so that the short text does not keep the long one.
				r.Total = utf8.RuneCountInString(r.Text)
				r.Text = string([]byte(r.Text[:i]))
				break
			}
			n++
		}
	}
	if r.Save || r.Total > 0 {
		r.Ref = a.ref
		s.answer.Store(a)
	}
}

func (m *Manager) held(id, ref string) (*answer, error) {
	m.mu.Lock()
	s := m.current
	m.mu.Unlock()
	if s == nil || s.ID != id {
		return nil, closed
	}
	a := s.answer.Load()
	if a == nil || ref == "" || a.ref != ref {
		return nil, changed
	}
	return a, nil
}

// Full returns the whole text of the answer on screen.
func (m *Manager) Full(id, ref string) (string, error) {
	a, e := m.held(id, ref)
	if e != nil {
		return "", e
	}
	return a.text, nil
}

// Payload returns the exact bytes of the record on screen.
func (m *Manager) Payload(id, ref string) ([]byte, error) {
	a, e := m.held(id, ref)
	if e != nil {
		return nil, e
	}
	return a.payload, nil
}
