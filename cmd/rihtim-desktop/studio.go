package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
)

// Only these fields cross the Wails bridge. Never forward raw access logs.
type StudioRequest struct {
	LogID            string
	TraceId          string
	SpanId           string
	OriginDuration   *int64
	StartUTC         time.Time
	RequestMethod    string
	RequestPath      string
	RouterName       string
	ServiceName      string
	ServiceAddr      string
	DownstreamStatus int
	OriginStatus     int
	DurationMS       float64
}

type StudioSample struct {
	Requests []StudioRequest
	Skipped  int
	Cursor   string
	Limited  bool
	Gateway  string
}

func studioSample(logs string) StudioSample {
	sample := StudioSample{Requests: []StudioRequest{}}
	for line := range strings.Lines(logs) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var logged string
		if stamp, rest, ok := strings.Cut(line, " "); ok && !strings.HasPrefix(line, "{") {
			if _, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				line = rest
				logged = stamp
				sample.Cursor = stamp
			}
		}
		var row struct {
			StudioRequest
			Duration *int64
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.StartUTC.IsZero() || row.RequestMethod == "" || row.RequestPath == "" ||
			row.Duration == nil || *row.Duration < 0 || row.DownstreamStatus < 100 || row.DownstreamStatus > 599 ||
			(row.OriginStatus != 0 && (row.OriginStatus < 100 || row.OriginStatus > 599)) {
			sample.Skipped++
			continue
		}
		row.DurationMS = float64(*row.Duration) / float64(time.Millisecond)
		row.RequestPath, _, _ = strings.Cut(row.RequestPath, "?")
		row.StartUTC = row.StartUTC.UTC()
		row.LogID = ""
		safe, _ := json.Marshal(row.StudioRequest)
		row.LogID = fmt.Sprintf("%x", sha256.Sum256(append(safe, logged...)))
		sample.Requests = append(sample.Requests, row.StudioRequest)
	}
	return sample
}

func studioGateway(containers []docker.Container, project, service string) (string, error) {
	id := ""
	for _, c := range containers {
		if c.Project != project || c.Service != service || c.State != "running" || strings.EqualFold(c.Labels["com.docker.compose.oneoff"], "true") {
			continue
		}
		if id != "" {
			return "", errors.New("multiple running gateways for this project")
		}
		id = c.ID
	}
	if id == "" {
		return "", errors.New("no running Traefik gateway for this project")
	}
	return id, nil
}

// TraefikTraffic returns a fresh snapshot, never adding overlapping tails together.
func (a *App) TraefikTraffic(root, project, contextID, gateway, cursor string) (StudioSample, error) {
	var empty StudioSample
	s, err := a.current()
	if err != nil {
		return empty, err
	}
	if s.Root != root || contextID == "" || a.contexts.ActiveID() != contextID {
		return empty, errors.New("workspace or Docker context changed")
	}
	cfg, err := config.Load(root)
	if err != nil {
		return empty, errors.New("cannot read workspace configuration")
	}
	if cfg.Gateway.Kind != config.Traefik || cfg.Project != project || project == "" {
		return empty, errors.New("Traefik workspace changed")
	}
	cl := a.contexts.Client(contextID)
	if cl == nil {
		return empty, errors.New("Docker unavailable")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 6*time.Second)
	defer cancel()
	service := cfg.GatewayName()
	containers, err := cl.ContainersFilteredAPI(ctx, false, map[string][]string{"label": {"com.docker.compose.project=" + project, "com.docker.compose.service=" + service}, "status": {"running"}})
	if err != nil {
		return empty, errors.New("cannot list gateway containers")
	}
	id, err := studioGateway(containers, project, service)
	if err != nil {
		return empty, err
	}
	var since time.Time
	tail := 201
	if gateway == id && cursor != "" {
		since, err = time.Parse(time.RFC3339Nano, cursor)
		if err != nil {
			return empty, err
		}
		tail = 5001
	}
	logs, err := cl.ContainerLogsSince(ctx, id, tail, since)
	if err != nil {
		return empty, errors.New("cannot read gateway logs")
	}
	if current, _ := a.current(); current != s || a.contexts.ActiveID() != contextID {
		return empty, errors.New("workspace or Docker context changed")
	}
	limited := strings.Count(logs, "\n") >= tail
	if limited {
		_, logs, _ = strings.Cut(logs, "\n")
	}
	sample := studioSample(logs)
	if sample.Cursor == "" && gateway == id {
		sample.Cursor = cursor
	}
	sample.Gateway = id
	sample.Limited = limited
	for i := range sample.Requests {
		sample.Requests[i].LogID = id + "." + sample.Requests[i].LogID
	}
	return sample, nil
}
