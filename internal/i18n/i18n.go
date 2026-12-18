// Package i18n is the desktop app's language on the Go side: the tray's menu, the system
// notifications, the titles of the file dialogs and of the tasks. The window's own text is
// translated by its frontend (frontend/i18n.js); the language is the one picked there, which the
// window tells the backend. English is the text as written in the code; a text with no Turkish here
// stays in English. Names (Docker, Kafka, WSL…) are not translated.
package i18n

import (
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
)

// The languages the app speaks.
const (
	English = "en"
	Turkish = "tr"
)

var lang atomic.Value

// Lang is the language in use: English until another is set.
func Lang() string {
	if l, ok := lang.Load().(string); ok {
		return l
	}
	return English
}

// SetLang changes the language; an unknown one is English. It says whether it changed.
func SetLang(l string) bool {
	l = Normalize(l)
	old := Lang()
	lang.Store(l)
	return old != l
}

// Normalize gives the language a code or a locale (tr, tr-TR, tr_TR.UTF-8) names, English when it
// is not one the app speaks.
func Normalize(l string) string {
	l = strings.ToLower(strings.TrimSpace(l))
	if l == Turkish || strings.HasPrefix(l, "tr-") || strings.HasPrefix(l, "tr_") || strings.HasPrefix(l, "tr.") {
		return Turkish
	}
	return English
}

// T is s in the language in use.
func T(s string) string {
	if Lang() == Turkish {
		if t, ok := tr[s]; ok {
			return t
		}
	}
	return s
}

// F formats with the format in the language in use; a Turkish format may reorder its arguments
// (%[2]s).
func F(format string, args ...any) string {
	return fmt.Sprintf(T(format), args...)
}

// taskPattern turns a task's title (as the code names it, in English) into the language in use.
type taskPattern struct {
	re *regexp.Regexp
	tr string // with $1, $2… for the parts the pattern takes
}

// Task is a task's title in the language in use. The title itself stays English: the code
// recognises tasks by it.
func Task(title string) string {
	if Lang() != Turkish {
		return title
	}
	if t, ok := tr[title]; ok {
		return t
	}
	for _, p := range taskPatterns {
		if m := p.re.FindStringSubmatchIndex(title); m != nil {
			return string(p.re.ExpandString(nil, p.tr, title, m))
		}
	}
	return title
}
