package bundle

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Hidden is what the log and the problem report have in a secret's place, unless Redactor.Mark gives more.
const Hidden = "[secret]"

// Redactor takes the passwords, keys and tokens out of a text of any kind: a program's output, an
// error. It knows them by how they are written, and by their value once Learn read the files they are
// in. It rather takes out too much: the text is for finding a fault, not for running anything.
type Redactor struct {
	// Mark gives what stands in a secret's place, beginning with "[secret": that two are the same one may
	// be what a fault is found by. Set before the first use; nil: Hidden for each.
	Mark func(value string) string

	mu    sync.RWMutex
	known map[string][]string // by file
	in    *strings.Replacer
}

var (
	keyRow = regexp.MustCompile(`^[\s|]*[A-Za-z0-9+/]{60,}={0,2}\s*$`)
	hexRow = regexp.MustCompile(`^[\s|]*[0-9a-fA-F]+\s*$`)
	// What a line with a secret has: one of these, or an address, or a form's own mark.
	formMarks = func() []string {
		out := []string{"://"}
		for _, f := range forms {
			out = append(out, f.has...)
		}
		return out
	}()
	privateKey = forms[0].re
)

func (r *Redactor) mark(v string) string {
	if r.Mark == nil {
		return Hidden
	}
	return r.Mark(v)
}

// Redact gives text without its secrets.
func (r *Redactor) Redact(text string) string {
	if text == "" {
		return text
	}
	if strings.Contains(text, "PRIVATE KEY") {
		text = privateKey.ReplaceAllStringFunc(text, r.mark)
	}
	r.mu.RLock()
	in := r.in
	r.mu.RUnlock()
	if in != nil {
		text = in.Replace(text)
	}
	if !strings.Contains(text, "\n") {
		return r.redactLine(text)
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = r.redactLine(lines[i])
	}
	return strings.Join(lines, "\n")
}

func (r *Redactor) redactLine(line string) string {
	if len(line) >= 60 && keyRow.MatchString(line) && !hexRow.MatchString(line) {
		return r.mark(line) // of a key whose first line is not here
	}
	named := hasAny(strings.ToLower(line), secretStems)
	if !named && !hasAny(line, formMarks) {
		return line
	}
	hits := scanForms(line, "")
	if named {
		hits = append(hits, scanText(line, "", true)...)
		hits = append(hits, scanPairs(line, jsonPair, true)...)
		hits = append(hits, scanPairs(line, xmlPair, true)...)
		// password: x, and JSON within JSON.
		for _, m := range secretPairs(loosePair, line) {
			if v := line[m[4]:m[5]]; !noValue(v) && !(sourceFile.MatchString(line[m[2]:m[3]]) && lineNumber.MatchString(v)) {
				hits = append(hits, hit{start: m[4], end: m[5]})
			}
		}
	}
	return r.replaceHits(line, hits)
}

// PasswordEncoder.java:87 in a stack trace is a place in the program, and the very thing looked for.
var (
	sourceFile = regexp.MustCompile(`\.(?:java|kt|kts|scala|groovy|clj|[cm]?js|jsx|[cm]?ts|tsx|vue|svelte|py|go|rb|php|cs|fs|rs|swift|c|cc|cpp|h|ex|exs)$`)
	lineNumber = regexp.MustCompile(`^\d{1,6}(?::\d{1,5})?\)*:?$`)
)

var loosePair = regexp.MustCompile(`([\pL_][\pL\pN_.-]*)\\*["']?\s*[:=]\s*\\*["']?([^\s"',\\]+)`)

func (r *Redactor) replaceHits(text string, hits []hit) string {
	hits = apart(slices.DeleteFunc(hits, func(h hit) bool {
		if h.start < 0 || h.end > len(text) {
			return true
		}
		// Taken out before, or Readable's word on it: a text may come through here twice.
		return strings.HasPrefix(text[h.start:h.end], "[secret") || strings.HasPrefix(text[h.start:h.end], "(set")
	}))
	if len(hits) == 0 {
		return text
	}
	var b strings.Builder
	at := 0
	for _, h := range hits {
		b.WriteString(text[at:h.start])
		b.WriteString(r.mark(text[h.start:h.end]))
		at = h.end
	}
	b.WriteString(text[at:])
	return b.String()
}

// Learn reads files of a workspace (its settings, compose files, env files) for the secrets in them:
// their values are taken out from now on wherever they turn up. A file read before is read anew.
// Given back are the values that stay, plain words the files have elsewhere too: the caller may know
// which of them everybody has.
func (r *Redactor) Learn(paths ...string) (left []string) {
	found := map[string][]string{}
	var plain strings.Builder // what is not secret in them
	for _, p := range paths {
		if fi, err := os.Stat(p); err != nil || fi.IsDir() || fi.Size() > maxLook {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		text := string(data)
		hits, _ := scanFile(kindFor(p), text, true)
		for _, h := range hits {
			found[p] = append(found[p], text[h.start:h.end], h.value)
		}
		plain.WriteString(r.replaceHits(text, hits))
		plain.WriteByte('\n')
	}
	rest := plain.String()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.known == nil {
		r.known = map[string][]string{}
	}
	for _, p := range paths {
		delete(r.known, p)
	}
	for p, values := range found {
		r.known[p] = slices.DeleteFunc(values, func(v string) bool {
			if !secretSized(v) {
				return true
			}
			if plainWord.MatchString(v) && strings.Contains(rest, v) {
				left = append(left, v)
				return true
			}
			return false
		})
	}
	var pairs []string
	var all []string
	for _, values := range r.known {
		all = append(all, values...)
	}
	// Of two that begin the same the longer one goes first.
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	for _, v := range slices.Compact(all) {
		pairs = append(pairs, v, r.mark(v))
	}
	r.in = nil
	if len(pairs) > 0 {
		r.in = strings.NewReplacer(pairs...)
	}
	return left
}

// secretSized: a value long enough to give a secret away wherever it is seen.
func secretSized(v string) bool {
	if len(v) < 4 || strings.ContainsAny(v, "\n\x00") || strings.HasPrefix(v, "${") {
		return false
	}
	_, err := strconv.Atoi(v)
	return err != nil || len(v) >= 6
}

// plainWord: "postgres", the password of the user postgres in the database postgres, says nothing, and
// taken out everywhere it would leave no name readable. Wrong-Word-91 is a password wherever it stands.
var plainWord = regexp.MustCompile(`^[a-z]+(?:[-_][a-z]+)*$`)

func named(key string) bool { yes, _ := secretName(key); return yes }

// A version (16.6-alpine), or how much is logged.
var plainValue = regexp.MustCompile(`^(?:v?\d{1,4}(?:\.\d{1,3}){1,2}(?:-[a-z]{2,8}[\d.]{0,4})?|(?i:trace|debug|info|warn|warning|error|json|text|latest))$`)

func kindFor(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	if k := kindOf(p); k != kindYAML {
		return k
	}
	return kindCompose
}

// Readable is a file of a workspace as the problem report shows it: every secret taken out, the
// uncertain ones too, and of an env file only which values are set.
func (r *Redactor) Readable(path, text string) string {
	kind := kindFor(path)
	if kind == kindEnv {
		lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
		var out []string
		for _, l := range lines {
			m := envLine.FindStringSubmatch(l)
			if m == nil || strings.HasPrefix(strings.TrimSpace(l), "#") {
				continue
			}
			v := strings.Trim(strings.TrimSpace(m[2]), `"'`)
			switch {
			case v == "":
				v = "(empty)"
			case !named(m[1]) && plainValue.MatchString(v): // may be the very fault
			case !noValue(v) && !numberOnly.MatchString(v) || pathValue.MatchString(v):
				v = "(set, " + strconv.Itoa(len([]rune(v))) + " characters)"
			}
			out = append(out, m[1]+"="+v)
		}
		return strings.Join(out, "\n")
	}
	hits, broken := scanFile(kind, text, true)
	if broken {
		return "(left out: a secret in it cannot be told apart from the rest)"
	}
	return r.Redact(r.replaceHits(text, hits))
}
