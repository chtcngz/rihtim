package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"golang.org/x/text/unicode/norm"
)

type RedisSession struct {
	Token     string `json:"token"`
	Container string `json:"container"`
	Project   string `json:"project"`
	Service   string `json:"service"`
	Engine    string `json:"engine"`
}

type redisView struct {
	RedisSession
	stack     *stack.Stack
	auth      *docker.ServiceLogin // found in the workspace, or typed; never sent to the view
	client    *docker.Client
	direct    *explorer.RedisDirect
	subCancel context.CancelFunc
	subID     string
	ctx       context.Context
	cancel    context.CancelFunc
	// Protected by App.mu. Only the latest DB scan and detail are eligible.
	db           int
	scan, detail uint64
	create, edit redisGrant
	pending      bool
}

type redisGrant struct {
	ticket   string
	snapshot explorer.RedisSnapshot
}

var errRedisTarget = errors.New("Redis target changed. Reopen the service.")

func (a *App) OpenRedisView(root, id, service string) (RedisSession, error) {
	return a.openRedisDocker(root, id, service, "", nil)
}

// OpenRedisLogin opens a container's Redis with the login typed, where the workspace holds none
// that works (explorer.ErrRedisLogin). engineID is empty for a service of the open workspace.
func (a *App) OpenRedisLogin(root, id, service, engineID, user, password string) (RedisSession, error) {
	return a.openRedisDocker(root, id, service, engineID, &docker.ServiceLogin{User: user, Password: password})
}

// Docker's container inspector works without an open Compose workspace.
// Require the exact engine and ID from the row, even across context changes.
func (a *App) OpenRedisContainer(engineID, id string) (RedisSession, error) {
	if engineID == "" {
		return RedisSession{}, errRedisTarget
	}
	return a.openRedisDocker("", id, "", engineID, nil)
}

func (a *App) openRedisDocker(root, id, service, engineID string, login *docker.ServiceLogin) (RedisSession, error) {
	var zero RedisSession
	s, err := a.current()
	if len(id) < 12 || len(id) > 64 || strings.Trim(id, "0123456789abcdef") != "" ||
		engineID == "" && (err != nil || s.Root != root || service == "") {
		return zero, errRedisTarget
	}
	cl := a.contexts.ActiveClient()
	if cl == nil || !redisDockerAllowed(cl.Context()) {
		return zero, errors.New("Choose a local, verified SSH or verified TLS Docker context.")
	}
	if engineID != "" && engineID != cl.Context().ID {
		return zero, errRedisTarget
	}
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	t, err := cl.ContainerDetailsAPI(ctx, id)
	if err != nil || !t.Running || !strings.HasPrefix(t.ID, id) {
		return zero, errRedisTarget
	}
	project := t.Labels["com.docker.compose.project"]
	if engineID == "" {
		c, _, e := s.Load()
		if e != nil || project != c.Project || t.Labels["com.docker.compose.service"] != service {
			return zero, errRedisTarget
		}
	} else {
		service = t.Name
		if project == "" {
			project = "Docker"
		}
	}
	if login != nil {
		err = explorer.CheckRedisLogin(ctx, cl, t, *login)
	} else {
		login, err = explorer.FindRedisLogin(ctx, cl, t)
	}
	if err != nil {
		return zero, err
	}
	var b [16]byte
	if _, err = rand.Read(b[:]); err != nil {
		return zero, err
	}
	info := RedisSession{hex.EncodeToString(b[:]), t.ID, project, service, cl.Context().Name}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stack != s || a.contexts.ActiveClient() != cl {
		return zero, errRedisTarget
	}
	if a.redis != nil {
		a.redis.cancel()
	}
	lifetime, stop := context.WithCancel(a.ctx)
	a.redis = &redisView{RedisSession: info, stack: s, auth: login, client: cl, ctx: lifetime, cancel: stop, db: -1}
	return info, nil
}

func redisDockerAllowed(c docker.DockerContext) bool {
	switch c.Type {
	case docker.ContextLocal:
		return docker.EngineIsLocal()
	case docker.ContextNpipe, docker.ContextUnix:
		return true
	case docker.ContextSSH:
		return !c.SSHInsecureIgnoreHostKey
	case docker.ContextTCPTLS:
		return c.TLSVerify
	}
	return false
}

func (a *App) RedisNodes(cfg explorer.RedisEndpoint) ([]string, error) {
	ctx, cancel := a.withTimeout(10 * time.Second)
	defer cancel()
	return cfg.Nodes(ctx)
}

func (a *App) OpenRedisEndpoint(cfg explorer.RedisEndpoint) (RedisSession, error) {
	a.mu.Lock()
	s, cl := a.stack, a.contexts.ActiveClient()
	a.mu.Unlock()
	ctx, cancel := a.withTimeout(12 * time.Second)
	defer cancel()
	d, err := cfg.Connect(ctx)
	if err != nil {
		return RedisSession{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s != a.stack || cl != a.contexts.ActiveClient() {
		d.Close()
		return RedisSession{}, errRedisTarget
	}
	var b [16]byte
	if _, err = rand.Read(b[:]); err != nil {
		d.Close()
		return RedisSession{}, err
	}
	mode := cfg.Mode
	if cfg.TLS {
		mode += " TLS"
	}
	info := RedisSession{hex.EncodeToString(b[:]), "", mode, d.Address, "Redis"}
	a.resetRedisLocked()
	life, stop := context.WithCancel(a.ctx)
	context.AfterFunc(life, d.Close)
	a.redis = &redisView{RedisSession: info, stack: s, client: cl, direct: d, ctx: life, cancel: stop, db: -1}
	return info, nil
}

func (v *redisView) target() string {
	if v.direct != nil {
		return v.Service
	}
	return v.Container[:min(12, len(v.Container))]
}

func (a *App) CloseRedisView(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.redis != nil && a.redis.Token == token {
		a.redis.cancel()
		a.redis = nil
	}
}

func (a *App) resetRedisLocked() {
	if a.redis != nil {
		a.redis.cancel()
		a.redis = nil
	}
}

func (a *App) RedisRead(token string, q explorer.RedisQuery) (explorer.RedisPage, error) {
	var zero explorer.RedisPage
	a.mu.Lock()
	v := a.redis
	if v == nil || v.Token != token || v.pending || a.stack != v.stack || q.Key != nil && q.DB != v.db {
		a.mu.Unlock()
		return zero, errRedisTarget
	}
	if q.Key == nil {
		v.scan++
		v.create = redisGrant{}
		if v.db != q.DB || q.Cursor == "0" {
			v.db = q.DB
			v.detail++
			v.edit = redisGrant{}
		}
	} else {
		v.detail++
		v.edit = redisGrant{}
	}
	scan, detail := v.scan, v.detail
	a.mu.Unlock()
	if !a.redisCurrent(v) {
		return zero, errRedisTarget
	}
	ctx, cancel := context.WithTimeout(v.ctx, 8*time.Second)
	defer cancel()
	var page explorer.RedisPage
	var err error
	if v.direct != nil {
		page, err = v.direct.Read(ctx, q)
	} else {
		t, e := v.client.ContainerDetailsAPI(ctx, v.Container)
		if e != nil || t.ID != v.Container || !t.Running {
			return zero, errRedisTarget
		}
		t.Auth = v.auth
		page, err = explorer.ReadRedis(ctx, v.client, t, q)
	}
	if err != nil {
		return zero, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.redis != v || a.stack != v.stack || a.contexts.ActiveClient() != v.client || q.DB != v.db || q.Key == nil && scan != v.scan || q.Key != nil && detail != v.detail {
		return zero, errRedisTarget
	}
	if snap, ok := explorer.Snapshot(q, page); ok {
		var b [16]byte
		if _, err = rand.Read(b[:]); err != nil {
			return zero, err
		}
		page.Ticket = hex.EncodeToString(b[:])
		grant := redisGrant{page.Ticket, snap}
		if snap.Create {
			v.create = grant
		} else {
			v.edit = grant
		}
	}
	return page, nil
}

// A fresh read and native confirmation are required for every mutation.
// Do not expose a general-purpose Redis command or accept a client-side snapshot.
func (a *App) RedisChange(token, ticket string, change explorer.RedisChange) (bool, error) {
	return a.changeRedis(token, ticket, change, func(message string) bool {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: i18n.T("Confirm Redis change"), Message: message,
			Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No",
		})
		return err == nil && answer == "Yes"
	})
}

func (a *App) changeRedis(token, ticket string, c explorer.RedisChange, confirm func(string) bool) (bool, error) {
	a.mu.Lock()
	v := a.redis
	if v == nil || token != v.Token || ticket == "" || v.pending || a.stack != v.stack {
		a.mu.Unlock()
		return false, errRedisTarget
	}
	g := v.edit
	if c.Action == "create" {
		g = v.create
	}
	if ticket != g.ticket || g.snapshot.DB != v.db || g.snapshot.Validate(c) != nil {
		a.mu.Unlock()
		return false, explorer.ErrRedisInvalid
	}
	v.pending = true
	v.detail++
	v.scan++
	a.mu.Unlock()
	defer func() { a.mu.Lock(); v.pending = false; a.mu.Unlock() }()
	if !a.redisCurrent(v) {
		return false, errRedisTarget
	}
	label := map[string]string{"create": "Create Redis string", "update": "Update Redis string and keep expiry", "delete": "Delete Redis key", "expire": "Set Redis expiry", "persist": "Remove Redis expiry"}[c.Action]
	if c.Kind != "" {
		label = map[string]string{"create": "Create collection", "add": "Add entry", "put": "Replace entry", "remove": "Remove entry"}[c.Action]
		if c.Action == "put" && (c.Kind == "stream" || c.Kind == "list" && c.Field == "") {
			label = "Add entry"
		}
	}
	target := v.target()
	if v.direct == nil {
		target = v.Service + " / " + target
	}
	message := fmt.Sprintf("%s\n%s / %s / %s / DB %d\n%s", i18n.T(label), v.Engine, v.Project, target, g.snapshot.DB, redisQuote(c.Key))
	if c.Kind != "" {
		message += "\n" + c.Kind + " " + redisQuote(c.Field)
	}
	if c.Action == "expire" {
		message += "\nTTL " + c.Millis + " ms"
	}
	if !confirm(message) {
		return false, nil
	}
	a.mu.Lock()
	v.create, v.edit = redisGrant{}, redisGrant{}
	a.mu.Unlock()
	if !a.redisCurrent(v) {
		return false, errRedisTarget
	}
	ctx, cancel := context.WithTimeout(v.ctx, 8*time.Second)
	defer cancel()
	var err error
	if v.direct != nil {
		err = v.direct.Apply(ctx, g.snapshot, c)
	} else {
		t, e := v.client.ContainerDetailsAPI(ctx, v.Container)
		if e != nil || !t.Running || t.ID != v.Container || !a.redisCurrent(v) {
			return false, errRedisTarget
		}
		t.Auth = v.auth
		err = explorer.ApplyRedis(ctx, v.client, t, g.snapshot, c)
	}
	status := "ok"
	if err != nil {
		status = "error"
	}
	a.recordAudit("redis_"+c.Action, v.target(), status, 0, fmt.Sprintf("DB %d", g.snapshot.DB))
	return err == nil, err
}

func (a *App) redisCurrent(v *redisView) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.redis == v && a.stack == v.stack && a.contexts.ActiveClient() == v.client
}

// redisQuote is strconv.Quote with what still cannot be told apart by eye
// spelled out: blank letters, and combining marks that have a composed form.
// The view does the same (redis.js).
func redisQuote(s string) string {
	composed := norm.NFC.IsNormalString(s)
	var b strings.Builder
	for _, r := range strconv.Quote(s) {
		if strings.ContainsRune("\u115f\u1160\u2800\u3164", r) || !composed && unicode.IsMark(r) {
			fmt.Fprintf(&b, "\\u%04x", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
