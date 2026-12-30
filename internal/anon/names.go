package anon

import (
	"sort"
	"strings"
)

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

// kindNames are the kinds of the pattern (kinds), the longer of two that end alike first.
var kindNames = func() []string {
	list := strings.Split(strings.TrimPrefix(kinds[:strings.LastIndex(kinds, "|(?:nonascii")], "(?:"), "|")
	for _, k := range []string{"folder", "file"} {
		list = append(list, k, "spaced-"+k, "nonascii-"+k, "nonascii-spaced-"+k)
	}
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	return list
}()

// eachStandIn finds what the pattern standIn does, many times as fast, for a log has megabytes: the
// kinds are looked for only where a dash has five hex digits after it.
func eachStandIn(text string, do func(s, e int)) {
	from := 0
	for i := 0; i < len(text); {
		dash := strings.IndexByte(text[i:], '-')
		if dash < 0 {
			return
		}
		dash += i
		i = dash + 1
		e := dash + 1
		for e < len(text) && e < dash+6 && (text[e] >= '0' && text[e] <= '9' || text[e] >= 'a' && text[e] <= 'f') {
			e++
		}
		if e != dash+6 {
			continue
		}
		for _, k := range kindNames {
			if strings.HasSuffix(text[from:dash], k) {
				do(dash-len(k), e)
				i, from = e, e
				break
			}
		}
	}
}
