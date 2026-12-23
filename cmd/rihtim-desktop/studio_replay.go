package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
)

// StudioReplay repeats only a path on the workspace's local HTTP gateway.
// Never forward credentials, query parameters, bodies or redirects.
func (a *App) StudioReplay(root, project, contextID, method, path string) (int, error) {
	s, err := a.current()
	if err != nil {
		return 0, err
	}
	if s.Root != root || a.contexts.ActiveID() != contextID {
		return 0, errors.New("workspace or Docker context changed")
	}
	cfg, err := config.Load(root)
	if err != nil || cfg.Project != project || cfg.Gateway.Kind != config.Traefik {
		return 0, errors.New("Traefik workspace changed")
	}
	if a.ActiveDockerContext().Type != "local" {
		return 0, errors.New("replay requires the local Docker context")
	}
	return studioRepeat(a.ctx, cfg.Gateway.Port, method, path)
}

func studioRepeat(ctx context.Context, port int, method, path string) (int, error) {
	u, err := url.ParseRequestURI(path)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(path, "/") ||
		strings.HasPrefix(u.Path, "//") || strings.ContainsAny(path, "?#\\") || port < 1 || port > 65535 ||
		(method != http.MethodGet && method != http.MethodHead) {
		return 0, errors.New("expected GET or HEAD with a local path")
	}
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", port, path), nil)
	if err != nil {
		return 0, err
	}
	req.Host = fmt.Sprintf("localhost:%d", port)
	client := http.Client{
		Timeout:       8 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}
