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

	"github.com/chtcngz/rihtim/internal/i18n"
)

// Health is whether the extension reaches a connection, as the extension itself answers: AKHQ's
// connection is only shown as connected when AKHQ lists its Kafka's topics, RedisInsight's when
// RedisInsight reads its Redis's overview.
type Health struct {
	Name string `json:"name"`
	// OK: AKHQ listed the topics; Topics is how many (internal topics left out). For RedisInsight,
	// Keys is how many keys its server holds (every database counted).
	OK     bool `json:"ok"`
	Topics int  `json:"topics"`
	Keys   int  `json:"keys"`
	// Starting: the extension itself does not answer yet (it was just started); asked again later.
	Starting bool   `json:"starting,omitempty"`
	Error    string `json:"error,omitempty"`
	// timedOut: what is behind the extension was asked and did not answer.
	timedOut bool
}

// probeTimeout: AKHQ (RedisInsight) waits for an unreachable broker (server); the card does not.
const probeTimeout = 12 * time.Second

// Probe asks the AKHQ answering at base (http://127.0.0.1:8085) for each connection's topics.
func Probe(ctx context.Context, base string, names []string) []Health {
	return probeAll(ctx, names, func(client *http.Client, name string) Health {
		return probeOne(ctx, client, akhqProbe, strings.TrimRight(base, "/")+"/api/"+url.PathEscape(name)+"/topic/name", name)
	})
}

// ProbeRedis asks the RedisInsight answering at base (http://127.0.0.1:5540) for each
// connection's overview: RedisInsight connects to the Redis to answer it.
func ProbeRedis(ctx context.Context, base string, names []string) []Health {
	return probeAll(ctx, names, func(client *http.Client, name string) Health {
		id := riID(Conn{Connection: Connection{Name: name}})
		return probeOne(ctx, client, riProbe, strings.TrimRight(base, "/")+"/api/databases/"+url.PathEscape(id)+"/overview", name)
	})
}

func probeAll(ctx context.Context, names []string, one func(*http.Client, string) Health) []Health {
	out := make([]Health, len(names))
	client := &http.Client{Timeout: probeTimeout}
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			out[i] = one(client, name)
		}(i, name)
	}
	wg.Wait()
	return out
}

// prober is what differs between the extensions asked: their name, what is behind them, and how
// their answer is read.
type prober struct {
	app, behind string
	// read fills h from a 200 answer.
	read func(h *Health, body []byte) error
	// notYet: this status means the extension has not set the connection up yet (it is starting).
	notYet int
}

var akhqProbe = prober{app: "AKHQ", behind: "Kafka", read: func(h *Health, body []byte) error {
	var topics []string
	if err := json.Unmarshal(body, &topics); err != nil {
		return err
	}
	h.Topics = len(topics)
	return nil
}}

var riProbe = prober{app: "RedisInsight", behind: "Redis", notYet: http.StatusNotFound, read: func(h *Health, body []byte) error {
	var o struct {
		TotalKeys *int `json:"totalKeys"`
	}
	if err := json.Unmarshal(body, &o); err != nil {
		return err
	}
	if o.TotalKeys != nil {
		h.Keys = *o.TotalKeys
	}
	return nil
}}

func probeOne(ctx context.Context, client *http.Client, p prober, u, name string) Health {
	h := Health{Name: name}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		h.Error = i18n.Error(err.Error())
		return h
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			h.timedOut = true
			h.Error = i18n.Error(p.behind + " did not answer in time")
		} else {
			h.Starting = true
			h.Error = i18n.Error(p.app + " is not answering yet")
		}
		return h
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusOK {
		if err := p.read(&h, body); err != nil {
			h.Error = i18n.Error(p.app + "'s answer could not be read")
			return h
		}
		h.OK = true
		return h
	}
	if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusBadGateway ||
		(p.notYet != 0 && resp.StatusCode == p.notYet) {
		h.Starting = true
		h.Error = i18n.Error(p.app + " is not answering yet")
		return h
	}
	h.Error = extError(p.app, resp.StatusCode, body)
	h.timedOut = strings.Contains(string(body), "Timed out") || strings.Contains(string(body), "TimeoutException")
	return h
}

// extError is the message of the extension's error answer ({"message": "…"}), shortened.
func extError(app string, status int, body []byte) string {
	var e struct {
		Message string `json:"message"`
	}
	msg := ""
	if json.Unmarshal(body, &e) == nil {
		msg = strings.TrimSpace(e.Message)
	}
	if msg == "" {
		msg = i18n.Error(fmt.Sprintf("%s answered %d", app, status))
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

// explain adds why AKHQ waits in vain for a broker that answers: it is sent on to localhost, which is
// AKHQ's own container there. Where that is only likely (a broker of this machine added by hand), it
// says so.
func (h *Health) explain(c Conn) {
	if h.OK || h.Starting || !h.timedOut {
		return
	}
	switch {
	case c.homebound != "":
		h.Error = i18n.Error(fmt.Sprintf("%s tells its clients to come to localhost, and to AKHQ, in a container of its own, that is AKHQ itself. "+
			"Give the broker an address for containers, such as PLAINTEXT://%s:9092, in KAFKA_ADVERTISED_LISTENERS", c.homebound, c.homebound))
	case strings.Contains(c.Bootstrap, "host.docker.internal"):
		h.Error = i18n.Error(fmt.Sprintf("%s did not answer in time. If that Kafka runs, it likely tells its clients to come to localhost, "+
			"which containers cannot follow: give it a listener that it advertises as host.docker.internal", c.Bootstrap))
	}
}

// Health asks the running extension whether it reaches each of its connections. Nil when it is
// not installed, not running, or connects to nothing.
func (m *Manager) Health(ctx context.Context, id string, ws *Workspace) []Health {
	for _, s := range m.List(ctx, ws) {
		if s.ID != id {
			continue
		}
		if !s.Installed || s.State != "running" || len(s.Connections) == 0 {
			return nil
		}
		names := make([]string, len(s.Connections))
		for i, c := range s.Connections {
			names[i] = c.Name
		}
		base := fmt.Sprintf("http://127.0.0.1:%d", s.Port)
		switch s.need() {
		case NeedKafka:
			health := Probe(ctx, base, names)
			for i, c := range s.Connections {
				health[i].explain(c)
			}
			return health
		case NeedRedis:
			return ProbeRedis(ctx, base, names)
		}
		return nil
	}
	return nil
}
