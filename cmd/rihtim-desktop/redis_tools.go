package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"time"

	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) redisToolTarget(token string) (*redisView, explorer.Target, error) {
	a.mu.Lock()
	v := a.redis
	a.mu.Unlock()
	var target explorer.Target
	if v == nil || v.Token != token || !a.redisCurrent(v) {
		return nil, target, errRedisTarget
	}
	if v.direct == nil {
		ctx, cancel := context.WithTimeout(v.ctx, 6*time.Second)
		defer cancel()
		t, e := v.client.ContainerDetailsAPI(ctx, v.Container)
		if e != nil || !t.Running || t.ID != v.Container {
			return nil, target, errRedisTarget
		}
		t.Auth = v.auth
		target = t
	}
	return v, target, nil
}

func (a *App) RedisTools(token string, q explorer.RedisToolQuery) (explorer.RedisPage, error) {
	v, t, e := a.redisToolTarget(token)
	if e != nil {
		return explorer.RedisPage{}, e
	}
	a.mu.Lock()
	same := q.DB == v.db
	a.mu.Unlock()
	if !same {
		return explorer.RedisPage{}, errRedisTarget
	}
	ctx, cancel := context.WithTimeout(v.ctx, 10*time.Second)
	defer cancel()
	p, e := explorer.RedisTools(ctx, v.client, t, v.direct, q)
	if !a.redisCurrent(v) {
		return explorer.RedisPage{}, errRedisTarget
	}
	return p, e
}

func (a *App) RedisSubscribe(token, id, channel string) error {
	v, t, e := a.redisToolTarget(token)
	if e != nil {
		return e
	}
	if !explorer.ValidChannel(channel) || id == "" || len(id) > 100 {
		return explorer.ErrRedisInvalid
	}
	a.mu.Lock()
	if a.redis != v {
		a.mu.Unlock()
		return errRedisTarget
	}
	if v.subCancel != nil {
		v.subCancel()
	}
	ctx, cancel := context.WithCancel(v.ctx)
	v.subID, v.subCancel = id, cancel
	a.mu.Unlock()
	go func() {
		defer cancel()
		emit := func(kind, value string) {
			if ctx.Err() == nil {
				runtime.EventsEmit(a.ctx, "redis:message", id, kind, base64.StdEncoding.EncodeToString([]byte(value)))
			}
		}
		err := explorer.RedisSubscribe(ctx, v.client, t, v.direct, channel, emit)
		if err != nil {
			emit("end", err.Error())
		} else {
			emit("end", "")
		}
	}()
	return nil
}

func (a *App) RedisUnsubscribe(token, id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v := a.redis; v != nil && v.Token == token && v.subID == id && v.subCancel != nil {
		v.subCancel()
		v.subCancel = nil
	}
}

func (a *App) RedisPublish(token, channel, payload string) (int64, error) {
	v, t, e := a.redisToolTarget(token)
	if e != nil {
		return 0, e
	}
	if !explorer.ValidChannel(channel) || len(payload) > 65536 {
		return 0, explorer.ErrRedisInvalid
	}
	a.mu.Lock()
	if v.pending {
		a.mu.Unlock()
		return 0, errRedisTarget
	}
	v.pending = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); v.pending = false; a.mu.Unlock() }()
	answer, e := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: i18n.T("Publish message"), Message: fmt.Sprintf("%s / %s / %s\n%s\n%d bytes", v.Engine, v.Project, v.target(), redisQuote(channel), len(payload)), DefaultButton: "No", CancelButton: "No", Buttons: []string{"Yes", "No"}})
	if e != nil || answer != "Yes" {
		return -1, nil
	}
	if !a.redisCurrent(v) {
		return 0, errRedisTarget
	}
	ctx, cancel := context.WithTimeout(v.ctx, 8*time.Second)
	defer cancel()
	return explorer.RedisPublish(ctx, v.client, t, v.direct, channel, payload)
}
