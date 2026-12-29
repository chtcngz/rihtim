package anon

import (
	_ "embed"
	"regexp"
	"runtime/debug"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// Text finds what it knows the form or the name of. A report leaves the computer, so there it is the other
// way round: Strict tells a word only when it is known to be nobody's, and the rest gets a stand-in.

var (
	//go:embed words.txt
	wordList string
	//go:embed words-tr.txt
	wordListTR string
)

// turkish are plain in a sentence only: in a name they are somebody's own.
var turkish = set(wordListTR)

// words are what programs say when something goes wrong (Docker, Compose, Go, Java, PostgreSQL, Windows)
// and what Rıhtım says. Words of a trade (customer, invoice) stay out of it.
var words = func() map[string]bool {
	m := set(wordList)
	for w := range everyday {
		m[w] = true
	}
	for w := range vague {
		delete(m, w) // told by themselves only
	}
	return m
}()

// Keep tells of names of Rıhtım's own that are no words: the calls of its window.
func (a *Anon) Keep(names ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, n := range names {
		a.own[n] = true
	}
}

// Strict is text with every word hidden that is not known to be nobody's: a table in a database's error, a
// class, a route, a folder. theirs: the text is of somebody's own program, whose stacks are hidden too;
// of Rıhtım's own stacks each line stays, for that is where the fault is.
func (a *Anon) Strict(text string, theirs bool) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	seen := map[string]string{}
	for i := 0; i < len(lines); i++ {
		if !theirs {
			next := ""
			if i+1 < len(lines) {
				next = lines[i+1]
			}
			if ownFrame(lines[i], next) {
				continue // paths of public modules, nothing of this computer's
			}
		}
		lines[i] = a.strictLine(a.Text(lines[i]), theirs, seen)
	}
	return strings.Join(lines, "\n")
}

// StrictText is Strict of a text whose secrets go over more than one line (a key), read as one first.
func (a *Anon) StrictText(text string, theirs bool) string {
	return a.Strict(a.secrets.Redact(text), theirs)
}

var strictToken = regexp.MustCompile(`[\pL\pN_$](?:[\pL\pN\pM_.$-]*[\pL\pN\pM_$])?`)

func (a *Anon) strictLine(l string, theirs bool, seen map[string]string) string {
	return replaceAt(strictToken, l, func(l string, s, e int) string {
		w := l[s:e]
		name := nameAt(l, s, e)
		key := w
		if name {
			key = "\x00" + w
		}
		if got, ok := seen[key]; ok {
			return got
		}
		got := a.strictWord(w, name, theirs)
		seen[key] = got
		return got
	})
}

var keyBefore = regexp.MustCompile(`([A-Za-z]+)=["']?$`)

// nameAt tells whether what is at s:e stands where a name does: in quotes by itself, or after service=.
func nameAt(l string, s, e int) bool {
	if s == 0 {
		return false
	}
	if c := l[s-1]; e < len(l) && l[e] == c && (c == '"' || c == '\'' || c == '`') {
		return s < 2 || l[s-2] != '=' || keyIsName(l[:s])
	}
	return l[s-1] == '=' && keyIsName(l[:s])
}

func keyIsName(before string) bool {
	m := keyBefore.FindStringSubmatch(before[max(0, len(before)-24):])
	return m != nil && nameKeys[strings.ToLower(m[1])] != ""
}

var (
	address  = regexp.MustCompile(`^0x[0-9a-fA-F]+$`)
	commit   = regexp.MustCompile(`^g?[0-9a-f]{7,}$`)
	longID   = regexp.MustCompile(`^\d{9,}$`)
	uuid     = regexp.MustCompile(`^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	javaOwn  = regexp.MustCompile(`^(?:java|javax|jakarta|jdk|sun|kotlin|kotlinx|scala|groovy)\.`)
	ownerIn  = regexp.MustCompile(`^(?:com|io)\.github\.`)
	// A number of somebody's records: BX-4471. ORA-00942 is Oracle's.
	recordNo = regexp.MustCompile(`^([A-ZÇĞİÖŞÜ]{1,4})-?\d{3,}$`)
	openNo   = set(`ORA TNS UTF ISO SHA RFC JSR HTTP TLS CVE SQL PG HHH AMQ WSL E`)
	javaCall = regexp.MustCompile(`^[\w.$]+$`)
)

func (a *Anon) strictWord(w string, name, theirs bool) string {
	a.mu.RLock()
	own := a.own[w] && !theirs
	a.mu.RUnlock()
	if own || hexID.MatchString(w) || address.MatchString(w) || !theirs && commit.MatchString(w) && strings.ContainsAny(w, "0123456789") && strings.ContainsAny(w, "abcdef") || public(w) && !strings.HasPrefix(w, "$") ||
		javaCall.MatchString(w) && (javaOwn.MatchString(w) || openPackages.MatchString(w) && !ownerIn.MatchString(w)) {
		return w
	}
	if uuid.MatchString(w) || theirs && longID.MatchString(w) {
		return a.standIn("number", w)
	}
	if m := recordNo.FindStringSubmatch(w); theirs && m != nil && !openNo[m[1]] {
		return a.standIn("number", w)
	}
	// What is hidden already stays as it is; around it there may be more: service-3f9a1-orders.
	var b strings.Builder
	at := 0
	marks := markedAt(w)
	for _, m := range marks {
		b.WriteString(a.strictPart(w[at:m[0]], true))
		b.WriteString(w[m[0]:m[1]])
		at = m[1]
	}
	b.WriteString(a.strictPart(w[at:], name || len(marks) > 0))
	return b.String()
}

// markedAt finds the stand-ins in a word.
func markedAt(w string) [][]int {
	var out [][]int
	for _, m := range standIn.FindAllStringIndex(w, -1) {
		if m[0] > 0 && alnum(w[m[0]-1]) || m[1] < len(w) && alnum(w[m[1]]) {
			continue
		}
		if strings.HasPrefix(w[m[0]:], "ip-") && m[1]+6 <= len(w) && w[m[1]] == '.' && fiveHex.MatchString(w[m[1]+1:m[1]+6]) {
			m[1] += 6 // the address in its network
		}
		out = append(out, m)
	}
	return out
}

var fiveHex = regexp.MustCompile(`^[0-9a-f]{5}$`)

func alnum(b byte) bool { return b != '_' && isWord(b) || b >= 0x80 }

// strictPart hides the words of a name one by one: of SIPARIS_API_URL that leaves _API_URL.
func (a *Anon) strictPart(w string, name bool) string {
	spans := wordSpans(w)
	if len(spans) == 0 {
		return w
	}
	if random(w) {
		return a.standIn("text", w)
	}
	var b strings.Builder
	at := 0
	for _, s := range spans {
		word := w[s[0]:s[1]]
		low := strings.ToLower(word)
		if len([]rune(word)) <= 2 || words[low] || (vague[low] || turkish[low]) && !name && len(spans) == 1 {
			continue
		}
		b.WriteString(w[at:s[0]])
		if s[0] > 0 && alnum(w[s[0]-1]) {
			b.WriteByte('-')
		}
		b.WriteString(a.standIn("word", word))
		if s[1] < len(w) && alnum(w[s[1]]) {
			b.WriteByte('-')
		}
		at = s[1]
	}
	b.WriteString(w[at:])
	return b.String()
}

// random tells a token or a key, letters and digits mixed, from a name with a number in it.
func random(w string) bool {
	if len(w) < 12 || strings.Contains(w, ".") {
		return false
	}
	n := 0
	for i := 1; i < len(w); i++ {
		if alnum(w[i]) && alnum(w[i-1]) && (w[i] <= '9') != (w[i-1] <= '9') {
			n++
		}
	}
	return n >= 4
}

// wordSpans finds the words of a name: dbPassword, DB_PASSWORD2, PSQLException.
func wordSpans(w string) [][2]int {
	type letter struct {
		at int
		r  rune
	}
	var out [][2]int
	var run []letter
	flush := func(end int) {
		from := 0
		for i := 1; i < len(run); i++ {
			up, before := unicode.IsUpper(run[i].r), unicode.IsUpper(run[i-1].r)
			if up && !before || up && before && i+1 < len(run) && unicode.IsLower(run[i+1].r) {
				out = append(out, [2]int{run[from].at, run[i].at})
				from = i
			}
		}
		if len(run) > 0 {
			out = append(out, [2]int{run[from].at, end})
		}
		run = run[:0]
	}
	for i, r := range w {
		if unicode.IsLetter(r) || unicode.IsMark(r) {
			run = append(run, letter{i, r})
			continue
		}
		flush(i)
	}
	flush(len(w))
	return out
}

// --- stacks ------------------------------------------------------------------------------------------

const ownModule = "github.com/chtcngz/rihtim/"

// openModules are Go's own packages and the modules Rıhtım is built with: their names are in public.
var openModules = func() []string {
	list := strings.Fields(`runtime internal/ net os sync syscall reflect encoding/ io time context bufio crypto/ database/ testing log iter slices sort strings
		bytes errors fmt path text/ html mime/ hash/ math regexp strconv unicode vendor/ golang.org/`)
	list = append(list, ownModule)
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, d := range info.Deps {
			list = append(list, d.Path)
		}
	}
	return list
}()

func openModule(p string) bool {
	for _, m := range openModules {
		if rest, ok := strings.CutPrefix(p, m); ok && (strings.HasSuffix(m, "/") || rest == "" || strings.ContainsRune("/.@", rune(rest[0]))) {
			return true
		}
	}
	return false
}

var (
	// runtime/debug.Stack(...), created by main.(*App).Start in goroutine 7
	frameCall = regexp.MustCompile(`^(?:created by )?([\w.@/~-]+\.(?:[\w.·*()\[\]-]+))(?:\((?:[0-9a-fx?, {}.+_]*)\))?(?: in goroutine \d+)?$`)
	// 	github.com/chtcngz/rihtim/internal/stack/stack.go:120 +0x58
	frameFile = regexp.MustCompile(`^([\w.@/~+-]+\.(?:go|s)):\d+(?: \+0x[0-9a-f]+)?$`)
	// #	0x46f1c1	runtime.gopark+0xc1	runtime/proc.go:398
	frameRow = regexp.MustCompile(`^#\s+0x[0-9a-f]+\s+(\S+)\+0x[0-9a-f]+\s+(\S+\.(?:go|s)):\d+$`)
	// at openLog (http://wails.localhost/app.js:120:5)
	framePage = regexp.MustCompile(`^(?:at )?(?:async )?[\w.$<>/]*(?: \[as \w+\])?[ @]*\(?(?:https?://wails\.localhost(?::\d+)?|wails://wails)/[\w./-]*:\d+:\d+\)?$`)
)

func ownFrame(l, next string) bool {
	l = strings.TrimSpace(strings.TrimPrefix(l, "    | "))
	if m := frameFile.FindStringSubmatch(l); m != nil {
		return openModule(m[1])
	}
	if m := frameRow.FindStringSubmatch(l); m != nil {
		return openModule(m[2]) && (openModule(m[1]) || strings.HasPrefix(m[1], "main.") && strings.HasPrefix(m[2], ownModule))
	}
	if m := frameCall.FindStringSubmatch(l); m != nil {
		at := strings.TrimSpace(strings.TrimPrefix(next, "    | "))
		f := frameFile.FindStringSubmatch(at)
		return f != nil && openModule(f[1]) && (openModule(m[1]) || strings.HasPrefix(m[1], "main.") && strings.HasPrefix(f[1], ownModule))
	}
	return framePage.MatchString(l)
}

// --- what a workspace's files name -------------------------------------------------------------------

// learnYAML learns the names a compose file or rihtim.yaml gives, read without Compose: one that Compose
// refuses is what a report is made about.
func (a *Anon) learnYAML(data []byte) {
	var top map[string]any
	if yaml.Unmarshal(data, &top) != nil {
		return
	}
	if n, ok := top["name"].(string); ok {
		a.Learn("project", n)
	}
	if n, ok := top["project"].(string); ok {
		a.Learn("project", n)
	}
	for part, kind := range map[string]string{"services": "service", "volumes": "volume", "networks": "network", "secrets": "name", "configs": "name"} {
		list, _ := top[part].(map[string]any)
		for n, v := range list {
			a.Learn(kind, n)
			of, _ := v.(map[string]any)
			for _, k := range []string{"container_name", "hostname", "name"} {
				if s, ok := of[k].(string); ok && !strings.Contains(s, "$") {
					a.Learn(kind, s)
				}
			}
		}
	}
}
