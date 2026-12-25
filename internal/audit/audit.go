package audit

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/files"
)

const maxAuditEntries = 2000

// Entry records a single user or automated infrastructure action.
type Entry struct {
	ID          string    `json:"id"`
	Timestamp   time.Time `json:"timestamp"`
	ContextID   string    `json:"contextId,omitempty"`
	ContextName string    `json:"contextName,omitempty"`
	Action      string    `json:"action"`
	Target      string    `json:"target,omitempty"`
	Status      string    `json:"status"` // ok | error | info
	DurationMs  int64     `json:"durationMs,omitempty"`
	Detail      string    `json:"detail,omitempty"`
}

// Filter narrows returned audit log entries.
type Filter struct {
	Action    string
	Search    string
	ContextID string
}

// Logger appends and queries persistent JSONL audit records.
type Logger struct {
	path string

	mu      sync.RWMutex
	entries []Entry
}

// DefaultPath returns %APPDATA%\rihtim\audit.jsonl.
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "audit.jsonl")
}

// NewLogger loads existing JSONL audit entries from path and prepares for appending.
func NewLogger(path string) *Logger {
	l := &Logger{path: path}
	l.load()
	return l
}

func (l *Logger) load() {
	if l.path == "" {
		return
	}
	f, err := os.Open(l.path)
	if err != nil {
		return
	}
	defer f.Close()

	var loaded []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 2<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e Entry
		if json.Unmarshal([]byte(line), &e) == nil {
			loaded = append(loaded, e)
		}
	}
	if len(loaded) > maxAuditEntries {
		loaded = loaded[len(loaded)-maxAuditEntries:]
	}
	l.mu.Lock()
	l.entries = loaded
	l.mu.Unlock()
}

// Record persists an Entry and returns the finalized record (with ID & Timestamp populated).
func (l *Logger) Record(e Entry) Entry {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now()
	}
	if e.ID == "" {
		var b [4]byte
		_, _ = rand.Read(b[:])
		e.ID = "aud-" + hex.EncodeToString(b[:])
	}
	if e.Status == "" {
		e.Status = "ok"
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, e)
	if len(l.entries) > maxAuditEntries+200 {
		l.entries = append([]Entry{}, l.entries[len(l.entries)-maxAuditEntries:]...)
		_ = l.rewriteLocked()
	} else {
		_ = l.appendLocked(e)
	}
	return e
}

func (l *Logger) appendLocked(e Entry) error {
	if l.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return err
}

func (l *Logger) rewriteLocked() error {
	if l.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return err
	}
	var buf []byte
	for _, e := range l.entries {
		line, err := json.Marshal(e)
		if err != nil {
			continue
		}
		buf = append(buf, line...)
		buf = append(buf, '\n')
	}
	return files.Replace(l.path, buf, 0o600)
}

// List returns matching entries newest first, up to limit (0 means default 200).
func (l *Logger) List(limit int, f Filter) []Entry {
	if limit <= 0 {
		limit = 200
	}
	search := strings.ToLower(strings.TrimSpace(f.Search))
	actionFilter := strings.ToLower(strings.TrimSpace(f.Action))

	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]Entry, 0, min(limit, len(l.entries)))
	for i := len(l.entries) - 1; i >= 0; i-- {
		e := l.entries[i]
		if f.ContextID != "" && e.ContextID != f.ContextID {
			continue
		}
		if actionFilter != "" && !matchesActionCategory(e.Action, actionFilter) {
			continue
		}
		if search != "" {
			hay := strings.ToLower(e.Action + " " + e.Target + " " + e.Detail + " " + e.ContextName + " " + e.Status)
			if !strings.Contains(hay, search) {
				continue
			}
		}
		out = append(out, e)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// Clear removes all audit log entries from memory and disk.
func (l *Logger) Clear() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = nil
	if l.path == "" {
		return nil
	}
	err := os.Remove(l.path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func matchesActionCategory(action, filter string) bool {
	a := strings.ToLower(action)
	if a == filter {
		return true
	}
	switch filter {
	case "stack":
		return a == "start_all" || a == "stop_all" || a == "restart_all" || a == "reset" || a == "reset_service" || a == "update_all" || a == "update" || a == "profile" || a == "enable" || a == "disable"
	case "container":
		return a == "start" || a == "stop" || a == "restart" || a == "recreate" || a == "realm_import" || a == "pause" || a == "unpause" || a == "kill" || a == "remove" || a == "pull" ||
			a == "run" || a == "push" || a == "tag" || a == "image_save" || a == "image_load" || strings.HasPrefix(a, "network_") ||
			strings.HasPrefix(a, "file_") || a == "folder_new"
	case "prune":
		return a == "prune" || a == "auto_prune"
	case "backup":
		return a == "backup" || a == "restore"
	case "context":
		return a == "context_switch" || a == "context_save" || a == "context_delete"
	case "alerts":
		return a == "crash_alert" || a == "settings_apply" || a == "engine"
	default:
		return strings.Contains(a, filter)
	}
}
