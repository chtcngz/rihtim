// Package natsstudio offers a one-shot local inventory and explicit sessions
// for NATS operations. Browsing never consumes or acknowledges messages.
package natsstudio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/nats-io/nats.go"
)

type Report struct {
	ServerID string   `json:"serverID"`
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Cluster  string   `json:"cluster"`
	Started  string   `json:"started"`
	Finished string   `json:"finished"`
	Status   string   `json:"status"`
	Streams  []Stream `json:"streams"`
}

// Decimal strings survive the Wails JSON boundary, including values above 2^53.
type Stream struct {
	Name      string `json:"name"`
	Messages  string `json:"messages"`
	Bytes     string `json:"bytes"`
	First     string `json:"first"`
	Last      string `json:"last"`
	Consumers string `json:"consumers"`
}

func Read(ctx context.Context, port int) (Report, error) {
	if port < 1 || port > 65535 {
		return Report{}, errors.New("invalid-port")
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	ctx, deny := context.WithCancelCause(ctx)
	defer deny(nil)
	// Only a numeric port crosses the bridge. Never follow a cluster redirect.
	nc, err := nats.Connect(fmt.Sprintf("nats://127.0.0.1:%d", port),
		nats.Name("Rihtim NATS Studio"), nats.Timeout(2*time.Second), nats.NoReconnect(), nats.IgnoreDiscoveredServers(),
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, e error) {
			if errors.Is(e, nats.ErrPermissionViolation) {
				deny(nats.ErrPermissionViolation)
			}
		}))
	if err != nil {
		if errors.Is(err, nats.ErrAuthorization) {
			return Report{}, errors.New("auth")
		}
		return Report{}, errors.New("connection")
	}
	defer nc.Close()
	r := Report{ServerID: nc.ConnectedServerId(), Name: nc.ConnectedServerName(), Version: nc.ConnectedServerVersion(), Cluster: nc.ConnectedClusterName(), Started: stamp()}
	if r.ServerID == "" {
		return Report{}, errors.New("connection")
	}
	ask := func(subject, body string) ([]byte, error) {
		m, err := nc.RequestWithContext(ctx, subject, []byte(body))
		if err != nil && errors.Is(context.Cause(ctx), nats.ErrPermissionViolation) {
			return nil, nats.ErrPermissionViolation
		}
		if err != nil {
			return nil, err
		}
		return m.Data, nil
	}
	r.Streams, r.Status = inventory(func(offset int) ([]byte, error) {
		return ask("$JS.API.STREAM.LIST", fmt.Sprintf(`{"offset":%d}`, offset))
	}, func() ([]byte, error) {
		return ask("$JS.API.STREAM.NAMES", "{}")
	})
	r.Finished = stamp()
	return r, nil
}

func stamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func sameNames(request func() ([]byte, error), seen map[string]bool) bool {
	data, err := request()
	var p struct {
		Type    string          `json:"type"`
		Error   json.RawMessage `json:"error"`
		Total   int             `json:"total"`
		Streams []string        `json:"streams"`
	}
	if err != nil || len(data) > 4<<20 || json.Unmarshal(data, &p) != nil || p.Type != "io.nats.jetstream.api.v1.stream_names_response" ||
		p.Error != nil || p.Total != len(seen) || len(p.Streams) != len(seen) {
		return false
	}
	found := map[string]bool{}
	for _, n := range p.Streams {
		if !seen[n] || found[n] {
			return false
		}
		found[n] = true
	}
	return true
}

// Inspect the LIST envelope itself. Missing members, drift and incomplete
// pages must never turn into an apparently empty or complete list.
type page struct {
	Type  string `json:"type"`
	Error *struct {
		Code    int `json:"code"`
		ErrCode int `json:"err_code"`
	} `json:"error"`
	Total   *int     `json:"total"`
	Offset  *int     `json:"offset"`
	Missing []string `json:"missing"`
	Streams []struct {
		Config struct {
			Name string `json:"name"`
		} `json:"config"`
		State struct {
			Messages  *uint64 `json:"messages"`
			Bytes     *uint64 `json:"bytes"`
			First     *uint64 `json:"first_seq"`
			Last      *uint64 `json:"last_seq"`
			Consumers *uint64 `json:"consumer_count"`
		} `json:"state"`
	} `json:"streams"`
}

func decimal(n *uint64) string { return strconv.FormatUint(*n, 10) }

func inventory(request func(int) ([]byte, error), names func() ([]byte, error)) ([]Stream, string) {
	rows := []Stream{}
	seen := map[string]bool{}
	total := -1
	for i := 0; i < 32; i++ {
		data, err := request(len(rows))
		switch {
		case errors.Is(err, nats.ErrNoResponders):
			return nil, "unavailable"
		case errors.Is(err, nats.ErrPermissionViolation):
			return nil, "denied"
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, nats.ErrTimeout):
			return nil, "timeout"
		case errors.Is(err, context.Canceled):
			return nil, "cancelled"
		case err != nil:
			return nil, "connection"
		case len(data) > 4<<20:
			return nil, "limit"
		}
		var p page
		if json.Unmarshal(data, &p) != nil {
			return nil, "invalid"
		}
		if p.Error != nil {
			switch {
			case p.Error.Code == 403:
				return nil, "denied"
			case p.Error.ErrCode == 10039 || p.Error.ErrCode == 10076:
				return nil, "disabled"
			default:
				return nil, "api"
			}
		}
		if p.Type != "io.nats.jetstream.api.v1.stream_list_response" || p.Total == nil || p.Offset == nil || *p.Total < 0 {
			return nil, "invalid"
		}
		if *p.Total > 1024 {
			return nil, "limit"
		}
		if len(p.Missing) != 0 || *p.Offset != len(rows) || (total >= 0 && total != *p.Total) || len(rows)+len(p.Streams) > *p.Total {
			return nil, "incomplete"
		}
		total = *p.Total
		for _, s := range p.Streams {
			n, v := s.Config.Name, s.State
			if n == "" || v.Messages == nil || v.Bytes == nil || v.First == nil || v.Last == nil || v.Consumers == nil {
				return nil, "invalid"
			}
			if seen[n] {
				return nil, "incomplete"
			}
			seen[n] = true
			rows = append(rows, Stream{n, decimal(v.Messages), decimal(v.Bytes), decimal(v.First), decimal(v.Last), decimal(v.Consumers)})
		}
		if len(rows) == total {
			// Pages are separate reads. An add and a delete between them can
			// push a stream over the boundary unseen, so compare with the
			// names, which fit one answer for every list allowed here.
			if i > 0 && !sameNames(names, seen) {
				return nil, "incomplete"
			}
			return rows, "ok"
		}
		if len(p.Streams) == 0 {
			return nil, "incomplete"
		}
	}
	return nil, "limit"
}
