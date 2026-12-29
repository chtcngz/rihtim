package anon

import "strings"

// Names gives what the stand-ins in text stand for, as far as this run was told of them. For a screen of
// this computer's own, never for a file. A secret's stand-in is left out: a password is shown nowhere.
func (a *Anon) Names(text string) map[string]string {
	out := map[string]string{}
	a.mu.RLock()
	defer a.mu.RUnlock()
	eachStandIn(text, func(s, e int) {
		if v, ok := a.given[text[s:e]]; ok && !strings.HasPrefix(text[s:e], "secret-") {
			out[text[s:e]] = v
		}
	})
	return out
}

// Restore is text with those names in the stand-ins' places.
func (a *Anon) Restore(text string) string {
	var b strings.Builder
	at := 0
	a.mu.RLock()
	defer a.mu.RUnlock()
	eachStandIn(text, func(s, e int) {
		if v, ok := a.given[text[s:e]]; ok && !strings.HasPrefix(text[s:e], "secret-") {
			b.WriteString(text[at:s])
			b.WriteString(v)
			at = e
		}
	})
	if at == 0 {
		return text
	}
	b.WriteString(text[at:])
	return b.String()
}

// eachStandIn finds what the pattern standIn does, some twenty times as fast: a log has megabytes.
func eachStandIn(text string, do func(s, e int)) {
	for i := 0; i < len(text); {
		dash := strings.IndexByte(text[i:], '-')
		if dash < 0 {
			return
		}
		dash += i
		i = dash + 1
		s, e := dash, dash+1
		for s > 0 && text[s-1] >= 'a' && text[s-1] <= 'z' {
			s--
		}
		for e < len(text) && e < dash+6 && (text[e] >= '0' && text[e] <= '9' || text[e] >= 'a' && text[e] <= 'f') {
			e++
		}
		if s == dash || e != dash+6 || s > 0 && isWord(text[s-1]) || e < len(text) && isWord(text[e]) {
			continue
		}
		do(s, e)
		i = e
	}
}
