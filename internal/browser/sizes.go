package browser

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
)

// Part is what one package, or the project's own code, has in the scripts.
type Part struct {
	Name string `json:"name"` // the package's; "" for the project's own code, "?" for what no source is known of
	Size int    `json:"size"`
}

const shownParts = 8

// parts tells how much of a script came from where, by its map.
func (m *sourceMap) parts(body []byte) map[string]int {
	if len(m.Sections) > 0 {
		return nil
	}
	names := make([]string, len(m.Sources))
	for i, s := range m.Sources {
		names[i] = packageOf(sourceName(m.SourceRoot, s, m.at), s)
	}
	name := func(source int) string {
		if source < 0 || source >= len(names) {
			return "?"
		}
		return names[source]
	}
	out := map[string]int{}
	source := 0 // goes on from line to line
	mappings := m.Mappings
	for line := range bytes.SplitSeq(body, []byte("\n")) {
		var segments string
		segments, mappings, _ = strings.Cut(mappings, ";")
		at, column, now := 0, 0, "?"
		for s := range strings.SplitSeq(segments, ",") {
			f, n, ok := numbers(s)
			if !ok {
				return nil
			}
			if n == 0 {
				continue
			}
			column += f[0]
			out[now] += max(column-at, 0)
			at, now = max(column, at), "?"
			if n >= 4 {
				source += f[1]
				now = name(source)
			}
		}
		out[now] += max(columns(line)-at, 0)
	}
	return out
}

// numbers reads one segment of a map.
func numbers(s string) (f [5]int, n int, ok bool) {
	value, shift := 0, 0
	for i := range len(s) {
		d := int(vlqDigit[s[i]])
		if d < 0 || n >= len(f) || shift > 30 {
			return f, n, false
		}
		value |= (d & 31) << shift
		if d&32 != 0 {
			shift += 5
			continue
		}
		if f[n] = value >> 1; value&1 != 0 {
			f[n] = -f[n]
		}
		n++
		value, shift = 0, 0
	}
	return f, n, true
}

func packageOf(name, source string) string {
	if i := strings.LastIndex(name, "node_modules/"); i >= 0 {
		p := strings.SplitN(name[i+len("node_modules/"):], "/", 3)
		if strings.HasPrefix(p[0], "@") && len(p) > 1 {
			return p[0] + "/" + p[1]
		}
		return p[0]
	}
	if !own(source, name) {
		return "?"
	}
	return ""
}

// largest are the biggest parts; the rest is one, with those no source is known of.
func largest(sizes map[string]int) []Part {
	out := []Part{}
	rest := sizes["?"]
	for name, size := range sizes {
		if name != "?" && size > 0 {
			out = append(out, Part{name, size})
		}
	}
	slices.SortFunc(out, func(a, b Part) int { return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.Name, b.Name)) })
	for len(out) > shownParts {
		rest += out[len(out)-1].Size
		out = out[:len(out)-1]
	}
	if rest > 0 && len(out) > 0 {
		out = append(out, Part{"?", rest})
	}
	return out
}
