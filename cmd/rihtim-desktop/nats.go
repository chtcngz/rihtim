package main

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/explorer"
)

// OpenNATS opens datacc's form for a NATS at an address: one that is no container of this Docker.
func (a *App) OpenNATS() (explorer.SessionInfo, error) {
	return a.openExplorer("nats", func(_ context.Context, m *explorer.Manager) (explorer.SessionInfo, error) {
		return m.OpenPlain("nats")
	})
}

// credsRoots are the open workspace's folders, where a .creds file may be.
func (a *App) credsRoots() []string {
	s, err := a.current()
	if err != nil {
		return nil
	}
	return []string{config.ProjectDir(s.Root), s.Root}
}

// NATSCredsFiles are the .creds files to choose from in a panel's form, those known to be the server's first.
func (a *App) NATSCredsFiles(sessionID string) ([]explorer.CredsFile, error) {
	if a.explorers == nil {
		return nil, errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	return a.explorers.CredsFiles(ctx, sessionID)
}

// NATSCredsText is the login in one of those files: the one the developer chose, looked for again, so
// that no other file can be asked for.
func (a *App) NATSCredsText(sessionID, key string) (string, error) {
	files, err := a.NATSCredsFiles(sessionID)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if f.Key() == key {
			return f.Text(), nil
		}
	}
	return "", errors.New("the file is gone")
}

var auditWord = regexp.MustCompile(`^[a-z][a-z-]{0,39}$`)

// NATSDone writes a change made in a panel's NATS into the audit log: what was done and how it ended.
func (a *App) NATSDone(op, status string) {
	if !auditWord.MatchString(op) {
		op = "unknown"
	}
	if !auditWord.MatchString(status) {
		status = "unknown"
	}
	a.recordAudit("nats."+op, "NATS", status, 0, "")
}
