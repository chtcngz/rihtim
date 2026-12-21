package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Terminals: shells in containers. Their output arrives as term:data events ({id, data}: base64,
// as a read may end inside a UTF-8 sequence), their end as term:exit ({id, code, error}).

var terms = struct {
	sync.Mutex
	next int
	m    map[string]*docker.Session
}{m: map[string]*docker.Session{}}

func (a *App) TerminalOpen(container string, o docker.ExecOptions) (string, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	defer cancel()
	s, err := docker.Exec(ctx, container, o)
	if err != nil {
		return "", err
	}
	terms.Lock()
	terms.next++
	id := fmt.Sprintf("term%d", terms.next)
	terms.m[id] = s
	terms.Unlock()

	go func() {
		buf := make([]byte, 32<<10)
		var readErr error
		for {
			n, err := s.Read(buf)
			if n > 0 {
				runtime.EventsEmit(a.ctx, "term:data", map[string]string{"id": id, "data": base64.StdEncoding.EncodeToString(buf[:n])})
			}
			if err != nil {
				readErr = err
				break
			}
		}
		terms.Lock()
		_, open := terms.m[id]
		delete(terms.m, id)
		terms.Unlock()
		s.Close()
		code := s.ExitCode()
		msg := ""
		if open && code < 0 && readErr != nil {
			msg = readErr.Error()
		}
		runtime.EventsEmit(a.ctx, "term:exit", map[string]any{"id": id, "code": code, "error": msg})
	}()
	return id, nil
}

func session(id string) *docker.Session {
	terms.Lock()
	defer terms.Unlock()
	return terms.m[id]
}

// TerminalInput is what the user typed (or pasted), as the terminal encodes it.
func (a *App) TerminalInput(id, data string) error {
	s := session(id)
	if s == nil {
		return fmt.Errorf("the terminal has ended")
	}
	_, err := s.Write([]byte(data))
	return err
}

func (a *App) TerminalResize(id string, cols, rows int) error {
	if s := session(id); s != nil {
		return s.Resize(cols, rows)
	}
	return nil
}

func (a *App) TerminalClose(id string) {
	terms.Lock()
	s := terms.m[id]
	delete(terms.m, id)
	terms.Unlock()
	if s != nil {
		s.Close()
	}
}

// closeAllTerminals ends every container terminal when the app quits, so that no shell stays behind
// in its container.
func closeAllTerminals() {
	terms.Lock()
	all := make([]*docker.Session, 0, len(terms.m))
	for id, s := range terms.m {
		all = append(all, s)
		delete(terms.m, id)
	}
	terms.Unlock()
	var wg sync.WaitGroup
	for _, s := range all {
		wg.Add(1)
		go func() { defer wg.Done(); s.CloseWait() }()
	}
	wg.Wait()
}
