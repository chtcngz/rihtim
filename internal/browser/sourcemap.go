package browser

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Place is a line of the developer's source.
type Place struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Code string `json:"code"` // the line itself, when the map holds the source
	Own  bool   `json:"own"`  // not a library's
}

// sourceMap is a source map, version 3; one made of sections (Turbopack) has only those.
type sourceMap struct {
	SourceRoot     string    `json:"sourceRoot"`
	Sources        []string  `json:"sources"`
	SourcesContent []*string `json:"sourcesContent"`
	Mappings       string    `json:"mappings"`
	Sections       []struct {
		Offset struct{ Line, Column int }
		Map    *sourceMap
	} `json:"sections"`

	at string // the map's own path, which its sources are relative to
}

func parseMap(data []byte, at string) (*sourceMap, error) {
	var m sourceMap
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m.Mappings == "" && len(m.Sections) == 0 {
		return nil, errors.New("not a source map")
	}
	m.at = at
	return &m, nil
}

// find is the source a position of the script came from; line and column count from 0.
func (m *sourceMap) find(line, column int) (Place, bool) {
	if len(m.Sections) > 0 {
		for i := len(m.Sections) - 1; i >= 0; i-- {
			s := m.Sections[i]
			if s.Map == nil || line < s.Offset.Line || line == s.Offset.Line && column < s.Offset.Column {
				continue
			}
			if line == s.Offset.Line {
				column -= s.Offset.Column
			}
			s.Map.at = m.at
			return s.Map.find(line-s.Offset.Line, column)
		}
		return Place{}, false
	}
	source, sourceLine, ok := locate(m.Mappings, line, column)
	if !ok || source < 0 || source >= len(m.Sources) {
		return Place{}, false
	}
	p := Place{File: sourceName(m.SourceRoot, m.Sources[source], m.at), Line: sourceLine + 1}
	p.Own = own(m.Sources[source], p.File)
	if source < len(m.SourcesContent) && m.SourcesContent[source] != nil {
		if lines := strings.Split(*m.SourcesContent[source], "\n"); sourceLine >= 0 && sourceLine < len(lines) {
			p.Code = cut(strings.TrimSpace(lines[sourceLine]), 200)
		}
	}
	return p, true
}

const base64VLQ = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

var vlqDigit = func() (t [256]int8) {
	for i := range t {
		t[i] = -1
	}
	for i := range len(base64VLQ) {
		t[base64VLQ[i]] = int8(i)
	}
	return t
}()

// locate reads mappings up to the last segment that begins at or before the position on its line.
// Each number is the difference from the one before, so they are read from the start.
func locate(mappings string, line, column int) (source, sourceLine int, ok bool) {
	var f [5]int // column, source, line, column of the source, name
	n, value, shift, at := 0, 0, 0, 0
	end := func() bool { // of a segment; true when it is past the position
		if n == 0 {
			return false
		}
		if at == line {
			if f[0] > column {
				return true
			}
			source, sourceLine, ok = f[1], f[2], n >= 4
		}
		n = 0
		return false
	}
	for i := range len(mappings) {
		switch c := mappings[i]; c {
		case ',':
			if end() {
				return source, sourceLine, ok
			}
		case ';':
			if end() || at == line {
				return source, sourceLine, ok
			}
			at++
			f[0] = 0
		default:
			d := int(vlqDigit[c])
			if d < 0 || n >= len(f) || shift > 30 {
				return 0, 0, false
			}
			value |= (d & 31) << shift
			if d&32 != 0 {
				shift += 5
				continue
			}
			if value&1 != 0 {
				f[n] -= value >> 1
			} else {
				f[n] += value >> 1
			}
			n++
			value, shift = 0, 0
		}
	}
	end()
	return source, sourceLine, ok
}

// sourceName is a source's path as the developer knows it: src/App.vue, whatever the bundler wrote.
func sourceName(root, source, at string) string {
	if i := strings.Index(source, "://"); i >= 0 { // webpack://shop/./src/App.vue?1a2b, turbopack:///[project]/src/…
		scheme := source[:i]
		source = strings.TrimPrefix(source[i+3:], "/")
		if strings.HasPrefix(scheme, "webpack") {
			if _, rest, ok := strings.Cut(source, "/./"); ok {
				source = rest
			}
		}
		source = strings.TrimPrefix(source, "[project]/")
	} else if !strings.HasPrefix(source, "/") {
		if strings.Contains(root, "://") {
			root = ""
		}
		source = path.Join(root, source)
	}
	source, _, _ = strings.Cut(source, "?")
	source = strings.TrimLeft(path.Clean(source), "/")
	for strings.HasPrefix(source, "../") {
		source = source[3:]
	}
	if i := strings.LastIndex(source, "node_modules/"); i >= 0 {
		source = source[i:]
	}
	return source
}

// libraries are what bundlers write into a script besides the project's own files.
var libraries = regexp.MustCompile(`(^|/)node_modules/|(^|/)webpack/(bootstrap|runtime)|^(webpack|vite|\[turbopack\]|\[externals\])(/|$)|\x00|plugin-vue:export-helper|commonjsHelpers|modulepreload-polyfill|^external `)

func own(source, name string) bool {
	return !libraries.MatchString(source) && !libraries.MatchString(name)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// frame is a line of a stack: a position in a script.
type frame struct {
	url          *url.URL
	line, column int
	text         string
}

var position = regexp.MustCompile(`(https?://[^\s()@]+?):(\d+):(\d+)\)?$`)

// frames reads a stack as Chrome ("    at f (http://…:1:2)"), Firefox and Safari ("f@http://…:1:2") write it.
func frames(stack string) []frame {
	var out []frame
	for _, l := range strings.Split(stack, "\n") {
		l = strings.TrimSpace(l)
		m := position.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		u, err := url.Parse(m[1])
		if err != nil || strings.Contains(u.Path, "/__rihtim/") { // Rıhtım's own script
			continue
		}
		line, _ := strconv.Atoi(m[2])
		column, _ := strconv.Atoi(m[3])
		if line > 0 {
			out = append(out, frame{u, line, max(column, 1), strings.TrimPrefix(l, "at ")})
		}
	}
	return out
}

var mapComment = regexp.MustCompile(`(?m)^\s*(?://|/\*)[#@]\s*sourceMappingURL=(\S+)`)

// mapOf finds a script's source map: named at its end, else beside it, where a build that keeps
// maps to itself leaves them.
func mapOf(script string, get func(path string) ([]byte, error)) (*sourceMap, error) {
	body, err := get(script)
	if err != nil {
		return nil, err
	}
	body = body[max(0, len(body)-(16<<20)):] // an inline map is long
	at := script + ".map"
	if all := mapComment.FindAllSubmatch(body, -1); all != nil {
		ref := strings.TrimSuffix(string(all[len(all)-1][1]), "*/")
		if data, ok := strings.CutPrefix(ref, "data:"); ok {
			head, text, _ := strings.Cut(data, ",")
			if !strings.HasSuffix(head, ";base64") {
				return nil, errors.New("an inline map that is not base64")
			}
			raw, err := base64.StdEncoding.DecodeString(text)
			if err != nil {
				return nil, err
			}
			return parseMap(raw, script)
		}
		u, err := url.Parse(ref)
		if err != nil || u.Host != "" {
			return nil, errors.New("the map is elsewhere: " + ref)
		}
		at = (&url.URL{Path: script}).ResolveReference(u).Path
	}
	raw, err := get(at)
	if err != nil {
		return nil, err
	}
	return parseMap(raw, at)
}
