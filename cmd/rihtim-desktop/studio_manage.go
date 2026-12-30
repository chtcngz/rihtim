package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
)

type StudioScope struct{ Root, Project, Context string }

// engineHere tells whether the active engine is this computer's, however it is reached: the gateway's
// port is asked for on 127.0.0.1. Docker in WSL has a TCP address; a server's ports are brought here.
func (a *App) engineHere() bool {
	cl := a.contexts.ActiveClient()
	return cl != nil && (cl.IsLocal() || cl.OverSSH())
}

func (a *App) studioScope(scope StudioScope) (*stack.Stack, *config.Config, error) {
	s, err := a.current()
	if err != nil {
		return nil, nil, err
	}
	if !a.engineHere() || a.contexts.ActiveID() != scope.Context || s.Root != scope.Root {
		return nil, nil, errors.New("open the original workspace on the local Docker engine")
	}
	cfg, _, err := s.Load()
	if err != nil {
		return nil, nil, err
	}
	if cfg.Project != scope.Project || cfg.Gateway.Kind != config.Traefik {
		return nil, nil, errors.New("workspace changed")
	}
	return s, cfg, nil
}

func (a *App) StudioManagement(scope StudioScope) (stack.StudioSettings, error) {
	s, _, err := a.studioScope(scope)
	if err != nil {
		return stack.StudioSettings{}, err
	}
	return s.StudioSettings()
}

func (a *App) StudioPreview(scope StudioScope, policy generate.StudioPolicy) (stack.StudioSettings, error) {
	s, _, err := a.studioScope(scope)
	if err != nil {
		return stack.StudioSettings{}, err
	}
	c, st, err := s.Load()
	if err != nil {
		return stack.StudioSettings{}, err
	}
	plan, err := generate.BaseTraefik(c)
	if err != nil {
		return stack.StudioSettings{}, err
	}
	policy.RevisionID = time.Now().UnixMilli()
	preview, err := generate.StudioCompile(c, plan, policy)
	return stack.StudioSettings{Dynamic: preview.Dynamic, Warnings: append(preview.Warnings, generate.StudioOffWarnings(c, st, policy)...)}, err
}

func (a *App) StudioApply(scope StudioScope, revision int64, policy generate.StudioPolicy) error {
	s, _, err := a.studioScope(scope)
	if err != nil {
		return err
	}
	cl := a.contexts.Client(scope.Context)
	if cl == nil {
		return errors.New("Docker unavailable")
	}
	// The engine the window was opened on, not the one active when a command runs.
	ctx, cancel := context.WithTimeout(run.WithDocker(a.ctx, cl.CLIEnv()), 3*time.Minute)
	defer cancel()
	return s.SaveStudio(ctx, revision, policy)
}

func (a *App) StudioCaptures(scope StudioScope, clear bool) (string, error) {
	s, _, err := a.studioScope(scope)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	return s.StudioEvents(ctx, clear)
}

var traceID = regexp.MustCompile("^[a-f0-9]{16}([a-f0-9]{16})?$")
var traceAddress = regexp.MustCompile("^127[.]0[.]0[.]1:[0-9]{1,5}$")

type StudioSpan struct {
	TraceID, SpanID, OperationName, ProcessID, Service string
	StartTime, Duration                                int64
	References                                         []struct{ SpanID, RefType string }
}

func (a *App) StudioSpans(scope StudioScope, id string) ([]StudioSpan, error) {
	s, _, err := a.studioScope(scope)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
	defer cancel()
	addr, err := s.StudioTracePort(ctx)
	if err != nil {
		return nil, err
	}
	if !traceAddress.MatchString(addr) {
		return nil, errors.New("invalid Jaeger address")
	}
	path := "/api/traces?service=" + scope.Project + "-gateway&limit=15"
	if id != "" {
		if !traceID.MatchString(id) {
			return nil, errors.New("invalid trace ID")
		}
		path = "/api/traces/" + id
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+addr+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := studioHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New(resp.Status)
	}
	var result struct {
		Data []struct {
			Spans     []StudioSpan
			Processes map[string]struct{ ServiceName string }
		}
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&result); err != nil {
		return nil, err
	}
	var spans []StudioSpan
	for _, trace := range result.Data {
		for _, span := range trace.Spans {
			span.Service = trace.Processes[span.ProcessID].ServiceName
			spans = append(spans, span)
		}
	}
	return spans, nil
}

var studioHTTP = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type StudioCall struct {
	Method, Path, Host, Body string
	Headers                  map[string]string
}
type StudioResult struct {
	Status            int
	DurationMS        float64
	Body, ContentType string
	Truncated         bool
}

func (a *App) StudioSend(scope StudioScope, call StudioCall) (StudioResult, error) {
	_, c, err := a.studioScope(scope)
	if err != nil {
		return StudioResult{}, err
	}
	return studioCall(a.ctx, c.Gateway.Port, call)
}

func studioCall(ctx context.Context, port int, c StudioCall) (StudioResult, error) {
	var out StudioResult
	switch c.Method {
	case "GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS":
	default:
		return out, errors.New("invalid HTTP method")
	}
	if !strings.HasPrefix(c.Path, "/") || strings.HasPrefix(c.Path, "//") || strings.ContainsAny(c.Path, "#\\\r\n") || len(c.Body) > 65536 || len(c.Path) > 4096 {
		return out, errors.New("invalid path or body exceeds 64 KiB")
	}
	req, err := http.NewRequestWithContext(ctx, c.Method, fmt.Sprintf("http://127.0.0.1:%d%s", port, c.Path), strings.NewReader(c.Body))
	if err != nil {
		return out, err
	}
	req.Host = fmt.Sprintf("localhost:%d", port)
	if c.Host != "" {
		if !regexp.MustCompile("^[a-zA-Z0-9.-]+(:[0-9]+)?$").MatchString(c.Host) {
			return out, errors.New("invalid Host")
		}
		req.Host = c.Host
	}
	for k, v := range c.Headers {
		switch strings.ToLower(k) {
		case "connection", "upgrade", "host", "transfer-encoding", "content-length", "proxy-authorization", "forwarded", "x-forwarded-for", "x-forwarded-host", "x-forwarded-proto":
			return out, errors.New("reserved header: " + k)
		}
		req.Header.Set(k, v)
	}
	start := time.Now()
	resp, err := studioHTTP.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil {
		return out, err
	}
	out.Status = resp.StatusCode
	out.DurationMS = float64(time.Since(start)) / float64(time.Millisecond)
	out.Truncated = len(b) > 65536
	out.ContentType = resp.Header.Get("Content-Type")
	out.Body = string(b[:min(len(b), 65536)])
	return out, nil
}
