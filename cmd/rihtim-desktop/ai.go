package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/askai"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/mcpserver"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
)

var aiLog = applog.For("ai")

// aiToolsFlag starts this program as the server of Rıhtım's reading tools for a workspace's folder, over
// its input and output and without a window: the Claude CLI starts it (AskAI).
const aiToolsFlag = "--ai-tools"

func serveAITools(root string) error {
	server := mcpserver.New(mcpserver.Options{Version: version, Open: func(string) (*stack.Stack, error) { return stack.Open(root) }})
	err := server.Run(context.Background(), &mcp.StdioTransport{})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// ServiceWhy is Rıhtım's own finding on why a service does not work, with no AI (stack.Why).
func (a *App) ServiceWhy(name string) (stack.Why, error) {
	s, err := a.current()
	if err != nil {
		return stack.Why{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	defer cancel()
	return s.Why(run.Look(ctx), name)
}

// AIReady tells whether the Claude CLI is installed here: without it the window has no AI buttons.
func (a *App) AIReady() bool { return askai.Find() != "" }

// AIGoes tells where the questions go: to the server of the CLI's settings, to Anthropic or to a cloud.
func (a *App) AIGoes() askai.Goes {
	cli := askai.Find()
	setup, err := askai.ReadSetup()
	if cli == "" || err != nil {
		return askai.Goes{}
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	return askai.Where(ctx, cli, setup)
}

// AIModels are the models of the server the Claude CLI is set up with. The names are only for choosing:
// nothing is written into the CLI's settings.
func (a *App) AIModels() askai.Models {
	setup, err := askai.ReadSetup()
	if err != nil {
		return askai.Models{Names: []string{}, Error: i18n.Error(err.Error())}
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	m, err := askai.ListModels(ctx, setup)
	if err != nil {
		aiLog.Warn("the models are not listed", "err", err)
		m.Error = i18n.Error(err.Error())
	}
	return m
}

// AICLI is the Claude CLI of this computer.
type AICLI struct {
	Path    string `json:"path"` // "" when there is none
	Version string `json:"version"`
}

func (a *App) AIVersion() AICLI {
	cli := askai.Find()
	if cli == "" {
		return AICLI{}
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	return AICLI{Path: cli, Version: askai.Version(ctx, cli)}
}

// AISettings is the CLI's settings file, with its keys covered unless show.
func (a *App) AISettings(show bool) (askai.Settings, error) {
	return aiSettings(askai.UserSettings().Read(show))
}

// AIEditSettings puts single settings into a draft of that file, or covers and shows its keys. It writes nothing.
func (a *App) AIEditSettings(draft, stamp string, fields map[string]string, show bool) (askai.Settings, error) {
	return aiSettings(askai.UserSettings().Edit(draft, stamp, fields, show))
}

// AISaveSettings writes the draft, and gives the name of the old file's copy.
func (a *App) AISaveSettings(draft, stamp string) (string, error) {
	backup, err := askai.UserSettings().Save(draft, stamp)
	if err != nil {
		return "", err
	}
	aiLog.Info("the settings of the CLI were saved")
	return backup, nil
}

// AITryServer asks the server of a draft for its models, before the draft is saved.
func (a *App) AITryServer(draft, stamp string) askai.Models {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	m, err := askai.UserSettings().Try(ctx, draft, stamp)
	if m.Names == nil {
		m.Names = []string{}
	}
	if err != nil {
		aiLog.Warn("the models are not listed", "err", err)
		m.Error = i18n.Error(err.Error())
	}
	return m
}

func aiSettings(s askai.Settings, err error) (askai.Settings, error) {
	s.Error = i18n.Error(s.Error)
	return s, err
}

// AISent is what went out for a question: every word of it, and how many secrets were hidden in it.
type AISent struct {
	Text   string `json:"text"`
	Hidden int    `json:"hidden"`
}

// AIPreview is the question as AskAI will send it by the same id, for somebody to look at first.
func (a *App) AIPreview(id string, q askai.Question) (AISent, error) {
	s, err := a.current()
	if err != nil {
		return AISent{}, err
	}
	sent := aiText(a.ctx, s, q)
	a.mu.Lock()
	a.aiShown.id, a.aiShown.sent = id, sent
	a.mu.Unlock()
	return sent, nil
}

// AskAI asks the Claude CLI of this computer about a service. model: "" takes the one of its settings. The answer comes as ai:event events of id
// ({text}, {tool, about} or {retry}), then ai:end with the whole of it or an error. StopLogs(id) ends it.
func (a *App) AskAI(id, model string, q askai.Question) (AISent, error) {
	s, err := a.current()
	if err != nil {
		return AISent{}, err
	}
	if model != "" && !askai.ValidModel(model) {
		return AISent{}, errors.New("this is not a name a model can have")
	}
	cli := askai.Find()
	if cli == "" {
		return AISent{}, errors.New("the Claude CLI is not installed on this computer")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	a.logs[id] = cancel
	sent, seen := a.aiShown.sent, a.aiShown.id == id
	a.aiShown.id, a.aiShown.sent = "", AISent{}
	a.mu.Unlock()
	if !seen {
		sent = aiText(ctx, s, q)
	}
	self, err := os.Executable()
	if err != nil {
		cancel()
		return AISent{}, err
	}
	ask := askai.Ask{CLI: cli, Model: model, System: askai.System(askai.AnswerIn(q.Lang)), Text: sent.Text,
		Tools: &askai.Tools{Command: self, Args: []string{aiToolsFlag, s.Root}, Env: map[string]string{}}}
	// The tools look at the engine in use here, not at the one a terminal would.
	for _, kv := range run.ExtraEnv() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			ask.Tools.Env[k] = v
		}
	}
	go func() {
		defer cancel()
		answer, err := ask.Run(ctx, func(e askai.Event) {
			emit(a.ctx, "ai:event", map[string]any{"id": id, "text": e.Text, "tool": e.Tool, "about": e.About, "retry": e.Retry})
		})
		a.mu.Lock()
		delete(a.logs, id)
		a.mu.Unlock()
		if errors.Is(err, context.Canceled) {
			return
		}
		end := map[string]string{"id": id, "text": answer.Text, "model": answer.Model}
		if err != nil {
			// The server's own words may hold the key it refused.
			said, _ := mcpserver.Clean(s, err.Error())
			aiLog.Warn("no answer", "err", said)
			end["error"] = i18n.Error(said)
		}
		emit(a.ctx, "ai:end", end)
	}()
	return sent, nil
}

// aiText is the question as it goes out: with Rıhtım's own finding where the service does not work, and
// without the workspace's secrets.
func aiText(ctx context.Context, s *stack.Stack, q askai.Question) AISent {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if w, err := s.Why(ctx, q.Service); err == nil && !w.Working {
		q.Why = mcpserver.WhyText(w)
	}
	text, hidden := mcpserver.Clean(s, q.Text())
	// The title is a line of the log once more: its secrets are not two each.
	_, twice := mcpserver.Clean(s, q.Title)
	return AISent{Text: text, Hidden: max(hidden-twice, min(hidden, 1))}
}
