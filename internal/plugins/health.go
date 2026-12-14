package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Health is whether AKHQ reaches a connection's Kafka, as AKHQ itself answers: the connection is
// only shown as connected when AKHQ lists its topics.
type Health struct {
	Name string `json:"name"`
	// OK: AKHQ listed the topics; Topics is how many (internal topics left out).
	OK     bool `json:"ok"`
	Topics int  `json:"topics"`
	// Starting: AKHQ itself does not answer yet (it was just started); asked again later.
	Starting bool   `json:"starting,omitempty"`
	Error    string `json:"error,omitempty"`
}

// probeTimeout: AKHQ waits for an unreachable broker; the card does not.
const probeTimeout = 12 * time.Second

// Probe asks the AKHQ answering at base (http://127.0.0.1:8085) for each connection's topics.
func Probe(ctx context.Context, base string, names []string) []Health {
	out := make([]Health, len(names))
	client := &http.Client{Timeout: probeTimeout}
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			out[i] = probeOne(ctx, client, base, name)
		}(i, name)
	}
	wg.Wait()
	return out
}

func probeOne(ctx context.Context, client *http.Client, base, name string) Health {
	h := Health{Name: name}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(base, "/")+"/api/"+url.PathEscape(name)+"/topic/name", nil)
	if err != nil {
		h.Error = err.Error()
		return h
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			h.Error = "Kafka did not answer in time"
		} else {
			h.Starting = true
			h.Error = "AKHQ is not answering yet"
		}
		return h
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusOK {
		var topics []string
		if err := json.Unmarshal(body, &topics); err != nil {
			h.Error = "AKHQ's answer could not be read"
			return h
		}
		h.OK, h.Topics = true, len(topics)
		return h
	}
	if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusBadGateway {
		h.Starting = true
		h.Error = "AKHQ is not answering yet"
		return h
	}
	h.Error = akhqError(resp.StatusCode, body)
	return h
}

// akhqError is the message of AKHQ's error answer ({"message": "…"}), shortened.
func akhqError(status int, body []byte) string {
	var e struct {
		Message string `json:"message"`
	}
	msg := ""
	if json.Unmarshal(body, &e) == nil {
		msg = strings.TrimSpace(e.Message)
	}
	if msg == "" {
		msg = fmt.Sprintf("AKHQ answered %d", status)
	}
	// "org.apache.kafka.common.errors.TimeoutException: Timed out waiting…" → the part after the class.
	if i := strings.Index(msg, "Exception: "); i >= 0 {
		msg = msg[i+len("Exception: "):]
	}
	msg = strings.TrimPrefix(msg, "Internal Server Error: ")
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	return msg
}

// Health asks the running extension whether it reaches each of its connections. Nil when it is
// not installed, not running, or needs no Kafka.
func (m *Manager) Health(ctx context.Context, id string, ws *Workspace) []Health {
	for _, s := range m.List(ctx, ws) {
		if s.ID != id {
			continue
		}
		if !s.Installed || s.State != "running" || !s.needsKafka() || len(s.Connections) == 0 {
			return nil
		}
		names := make([]string, len(s.Connections))
		for i, c := range s.Connections {
			names[i] = c.Name
		}
		return Probe(ctx, fmt.Sprintf("http://127.0.0.1:%d", s.Port), names)
	}
	return nil
}
