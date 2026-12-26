package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	wsfiles "github.com/chtcngz/rihtim/internal/files"
)

// Why a file is left out, and why the person is asked about something: words the window and the
// command line have texts for.
const (
	whyEnv    = "env"    // the developer's own values: .env.example stands in for them
	whyKey    = "key"    // a private key, or a store of keys
	whyLogin  = "login"  // somebody's own logins
	whySecret = "secret" // a file of a secrets folder that is no single value
	whyWhole  = "whole"  // a secret in it cannot be taken out of the text

	whyName        = "name"        // written under a secret's name, in a file that is not the workspace's settings
	whyRandom      = "random"      // under a plain name, looks made by a machine
	whyCode        = "code"        // written out in code
	whyCertificate = "certificate" // a certificate without its key
	whyOpaque      = "opaque"      // no text: what is in it cannot be told
	whyLarge       = "large"       // too large to look through
)

// maxLook is the largest text looked through.
const maxLook = 8 << 20

// Report is what a bundle takes out of the workspace: shown before it is written. No value is in it,
// only names.
type Report struct {
	// Tells this list from another: the workspace may change while the list is on the screen.
	ID    string `json:"id"`
	Files int    `json:"files"`
	// Values taken out, by file: the file goes with FILL_IN_… in their place.
	Taken []Taken `json:"taken"`
	// Files that do not go.
	LeftOut   []LeftOut  `json:"leftOut"`
	Questions []Question `json:"questions"`
}

type Taken struct {
	File  string   `json:"file"`
	Names []string `json:"names"`
}

type LeftOut struct {
	File string `json:"file"`
	Why  string `json:"why"`
}

// Question is what could not be judged: the person says whether it is taken out.
type Question struct {
	ID   string `json:"id"`
	File string `json:"file"`
	// The values' names; none: the file itself.
	Names []string `json:"names,omitempty"`
	Why   string   `json:"why"`
	// What happens unless the person says otherwise.
	Out bool `json:"out"`
}

// Need is a value the bundle was made without: whoever opens it gives it.
type Need struct {
	Name   string  `json:"name"`
	Places []Place `json:"places"`
	// It had several lines (a private key).
	Lines bool `json:"lines,omitempty"`
}

type Place struct {
	File string `json:"file"`
	Kind string `json:"kind"`
}

// entry is a file of the workspace on its way into a bundle.
type entry struct {
	rel, path string
	fi        os.FileInfo
	data      []byte // of an entry that is not a file as it is, or whose hits are places in it
	kind      string
	hits      []hit
	text      bool
	leftOut   string    // why it does not go
	ask       *Question // about the file itself
}

func (e *entry) read() ([]byte, error) {
	if e.data != nil {
		return e.data, nil
	}
	return os.ReadFile(e.path)
}

var (
	keyFile = regexp.MustCompile(`(?i)(^id_(rsa|dsa|ecdsa|ed25519)$|\.(key|p12|pfx|jks|jceks|keystore|bks|ppk|kdbx|p8|pvk)$|^(keystore|cwallet\.sso|ewallet\.p12)$)`)
	// Somebody's own logins, whole files of them.
	loginFile = regexp.MustCompile(`(?i)(^|/)(\.git-credentials|\.netrc|_netrc|\.pgpass|pgpass\.conf|\.my\.cnf|\.htpasswd|\.docker/config\.json|\.aws/credentials|\.kube/config|kubeconfig|\.vault-token|\.terraformrc)$`)
	certFile  = regexp.MustCompile(`(?i)\.(pem|crt|cer|der|ca-bundle)$`)
	// Files with nothing to look for: pictures, fonts, sound, programs.
	harmless  = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|ico|icns|bmp|webp|avif|tiff?|woff2?|ttf|otf|eot|mp[34]|ogg|wav|webm|mov|class|jar|war|dll|exe|so|dylib|wasm|pyc|o|a)$`)
	secretDir = regexp.MustCompile(`(?i)(^|/)\.?(secrets?|gizli)/`)
)

// inspect looks at a file and notes what of it is a secret. setup: it is one of the files that set
// the workspace up (its compose files, rihtim.yaml, its services' env files); secretFile: compose
// gives it to a container as a secret.
func (e *entry) inspect(setup, secretFile bool) error {
	base := path.Base(e.rel)
	switch {
	case loginFile.MatchString(e.rel):
		e.leftOut = whyLogin
		return nil
	case keyFile.MatchString(base):
		e.leftOut = whyKey
		return nil
	case harmless.MatchString(base) && !secretFile:
		return nil
	}
	ask := func(why string, out bool) { e.ask = &Question{File: e.rel, Why: why, Out: out} }
	if e.data == nil {
		size := e.fi.Size()
		if fi, err := os.Stat(e.path); err == nil {
			size = fi.Size()
		}
		if size > maxLook {
			ask(whyLarge, secretFile)
			return nil
		}
	}
	data, err := e.read()
	if err != nil {
		return err
	}
	inSecrets := secretFile || secretDir.MatchString("/"+e.rel)
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) && certFile.MatchString(base) {
		switch {
		case inSecrets:
			e.leftOut = whySecret
		case certFile.MatchString(base):
			ask(whyCertificate, false)
		default:
			// An env file in UTF-16, say, is as good as unread.
			ask(whyOpaque, setup || e.kind != kindText)
		}
		return nil
	}
	text := string(data)
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "-----BEGIN") || strings.HasPrefix(trimmed, "PuTTY-User-Key-File") || certFile.MatchString(base) {
		switch {
		case strings.Contains(text, "PRIVATE KEY") || strings.HasPrefix(trimmed, "PuTTY"):
			e.leftOut = whyKey
			return nil
		case strings.Contains(text, "-----BEGIN CERTIFICATE") || strings.Contains(text, "-----BEGIN PUBLIC KEY"):
			ask(whyCertificate, false)
			return nil
		case certFile.MatchString(base):
			e.leftOut = whyKey
			return nil
		}
	}
	e.text = true
	// A file of a secrets folder is one value, unless its name says it is something else.
	if inSecrets && trimmed != "" && (secretFile || e.kind == kindText && !strings.HasPrefix(base, ".") && !strings.HasSuffix(strings.ToLower(base), ".md")) {
		if strings.ContainsAny(trimmed, "\r\n") {
			e.leftOut = whySecret
			return nil
		}
		at := strings.Index(text, trimmed)
		e.data = data
		e.hits = []hit{{start: at, end: at + len(trimmed), name: strings.TrimSuffix(base, path.Ext(base)), value: trimmed}}
		return nil
	}
	hits, broken := scanFile(e.kind, text, setup || inSecrets)
	if broken {
		e.leftOut = whyWhole
		return nil
	}
	if isExample(e.rel) {
		kept := hits[:0]
		for _, h := range hits {
			if !yoursHere.MatchString(h.value) {
				kept = append(kept, h)
			}
		}
		hits = kept
	}
	for i := range hits {
		if strings.Contains(hits[i].value, "\x00") {
			hits[i].value = text[hits[i].start:hits[i].end]
		} else if e.kind == kindCompose {
			hits[i].value = strings.ReplaceAll(hits[i].value, "$$", "$")
		}
	}
	if e.hits = hits; len(hits) > 0 {
		e.data = data
	}
	return nil
}

func (h hit) question(rel string) string {
	if h.unsure == whyRandom {
		return h.unsure + ":" + rel + ":" + h.name
	}
	return h.unsure + ":" + rel
}

// stripped is a workspace with its secrets taken out, ready to be written.
type stripped struct {
	entries []*entry
	report  Report
	needs   []Need
	missing []string
	folders []string // skipped
	// The new text of the files that change.
	texts map[string]string
}

// collect lists the files of a bundle of the workspace at root, each looked through unless asIs.
func collect(c *config.Config, root, dest string, asIs bool) (*stripped, error) {
	s := &stripped{texts: map[string]string{}}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if linked := config.LinkedDir(root); linked != "" {
		// The project's files are in its own folder; rihtim.yaml goes in as a workspace that has
		// them next to it.
		data, err := os.ReadFile(c.File)
		if err == nil {
			data, err = config.Unlinked(data)
		}
		if err != nil {
			return nil, err
		}
		s.entries = append(s.entries, &entry{rel: config.FileName, data: data, kind: kindCompose})
		root = linked
	}
	setup, secretFiles := map[string]bool{}, map[string]bool{}
	mark := func(set map[string]bool, p string) { set[strings.ToLower(filepath.Clean(p))] = true }
	for _, f := range c.ComposeInputs {
		mark(setup, f)
	}
	mark(setup, c.File)
	mark(setup, filepath.Join(root, config.EnvFile))
	for _, svc := range c.Services {
		for _, f := range svc.EnvFiles {
			mark(setup, c.Abs(f))
		}
	}
	for _, f := range append([]string{c.File}, c.ComposeInputs...) {
		for _, p := range secretFilesOf(f) {
			mark(secretFiles, filepath.Join(filepath.Dir(f), p))
			mark(secretFiles, filepath.Join(root, p))
		}
	}
	var looks []func() error
	err = filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if fi.IsDir() {
			if p != root && skipDirs[fi.Name()] {
				s.folders = append(s.folders, rel+"/")
				return filepath.SkipDir
			}
			return nil
		}
		if root != c.HomeDir() && !c.IsVariant() && rel == config.FileName {
			return nil // another workspace's, written above
		}
		// The description of the bundle this workspace came in: this one gets its own.
		if rel == ManifestName || strings.EqualFold(p, dest) || !wsfiles.Copyable(p, fi.Mode()) {
			return nil
		}
		e := &entry{rel: rel, path: p, fi: fi, kind: kindOf(rel)}
		key := strings.ToLower(filepath.Clean(p))
		isSetup := setup[key] || isEnvName(path.Base(rel))
		if e.kind == kindYAML && (isSetup || rel == config.FileName) {
			e.kind = kindCompose
		} else if setup[key] && e.kind == kindText {
			e.kind = kindEnv
		}
		s.entries = append(s.entries, e)
		if asIs {
			return nil
		}
		looks = append(looks, func() error {
			err := e.inspect(isSetup, secretFiles[key])
			if rel == config.EnvFile {
				e.leftOut = whyEnv
			}
			return err
		})
		return nil
	})
	if err == nil {
		err = together(looks)
	}
	if err != nil {
		return nil, err
	}
	if !asIs {
		if len(s.entries) > 0 && s.entries[0].path == "" {
			if err := s.entries[0].inspect(true, false); err != nil {
				return nil, err
			}
		}
		s.report.ID = s.id()
	}
	return s, nil
}

// together does the work on every processor; the first error is given.
func together(work []func() error) error {
	errs := make([]error, len(work))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), len(work)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(work) {
					return
				}
				errs[i] = work[i]()
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// secretFilesOf are the files a compose file gives to containers as secrets.
func secretFilesOf(file string) []string {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var doc struct {
		Secrets map[string]struct {
			File string `yaml:"file"`
		} `yaml:"secrets"`
	}
	if yaml.Unmarshal(data, &doc) != nil {
		return nil
	}
	var out []string
	for _, s := range doc.Secrets {
		if s.File != "" && !filepath.IsAbs(s.File) {
			out = append(out, filepath.FromSlash(s.File))
		}
	}
	return out
}

// id tells the workspace as it was looked at: its files, and what was found where.
func (s *stripped) id() string {
	h := sha256.New()
	for _, e := range s.entries {
		fmt.Fprintf(h, "%q %q %v\n", e.rel, e.leftOut, e.ask != nil)
		for _, x := range e.hits {
			fmt.Fprintf(h, " %d %d %q %q\n", x.start, x.end, x.name, x.unsure)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// strip takes the secrets out. choices: what the person said of the questions, by ID.
func (s *stripped) strip(choices map[string]bool) error {
	out := func(id string, byDefault bool) bool {
		if v, ok := choices[id]; ok {
			return v
		}
		return byDefault
	}
	questions := map[string]*Question{}
	var order []string
	ask := func(q Question, name string) bool {
		if questions[q.ID] == nil {
			questions[q.ID] = &q
			order = append(order, q.ID)
		}
		if name != "" {
			questions[q.ID].Names = addName(questions[q.ID].Names, name)
		}
		return out(q.ID, q.Out)
	}
	t := &tokens{byValue: map[string]string{}, used: map[string]bool{}, lines: map[string]bool{}, names: map[string]string{}}
	// First what is known to go, so that the same password is found where nothing gives it away.
	for _, e := range s.entries {
		if e.leftOut != "" && e.leftOut != whyEnv {
			continue
		}
		if e.ask != nil {
			e.ask.ID = "file:" + e.rel
			if ask(*e.ask, "") {
				e.leftOut = e.ask.Why
			}
			continue
		}
		kept := e.hits[:0]
		for _, h := range e.hits {
			if h.unsure != "" && !ask(Question{ID: h.question(e.rel), File: e.rel, Why: h.unsure, Out: h.unsure != whyCode}, h.name) {
				continue
			}
			kept = append(kept, h)
			if !h.comment {
				t.of(h)
			}
		}
		e.hits = kept
	}
	known := t.known()
	var envText string
	var haveEnv bool
	var example *entry
	for _, e := range s.entries {
		if !e.text || e.leftOut != "" && e.leftOut != whyEnv {
			continue
		}
		data, err := e.read()
		if err != nil {
			return err
		}
		text := string(data)
		e.hits = apart(append(e.hits, known.in(text, e.hits)...))
		var names []string
		var b strings.Builder
		at := 0
		for _, h := range e.hits {
			if h.end > len(text) || h.start < at {
				return fmt.Errorf("%s changed while it was read", e.rel)
			}
			b.WriteString(text[at:h.start])
			if h.comment {
				b.WriteString("***")
			} else {
				b.WriteString(t.of(h))
			}
			at = h.end
			if h.unsure == "" {
				names = addName(names, h.name)
			}
		}
		b.WriteString(text[at:])
		if len(e.hits) > 0 {
			s.texts[e.rel] = b.String()
		}
		s.report.took(e, names)
		if e.leftOut == whyEnv {
			envText, haveEnv = b.String(), true
		}
		if e.rel == config.EnvExample {
			example = e
			if s.texts[e.rel] == "" {
				s.texts[e.rel] = text
			}
		}
	}
	if haveEnv {
		if example == nil {
			s.entries = append(s.entries, &entry{rel: config.EnvExample, data: []byte{}, kind: kindEnv, text: true})
			s.texts[config.EnvExample] = "# The workspace's .env, its passwords and keys taken out: copy to .env and fill in the FILL_IN_ ones.\n" + strings.TrimRight(envText, "\r\n") + "\n"
		} else {
			s.texts[config.EnvExample] = completed(s.texts[config.EnvExample], envText)
		}
	}
	return s.finish(questions, order, t)
}

// took notes the values taken out of a file; the .env's are missing from .env.example.
func (r *Report) took(e *entry, names []string) {
	if len(names) == 0 {
		return
	}
	file := e.rel
	if e.leftOut == whyEnv {
		file = config.EnvExample
	}
	for i := range r.Taken {
		if r.Taken[i].File == file {
			for _, n := range names {
				r.Taken[i].Names = addName(r.Taken[i].Names, n)
			}
			return
		}
	}
	r.Taken = append(r.Taken, Taken{File: file, Names: names})
}

func (s *stripped) finish(questions map[string]*Question, order []string, t *tokens) error {
	kept := s.entries[:0]
	for _, e := range s.entries {
		if e.leftOut == "" {
			kept = append(kept, e)
			continue
		}
		if e.ask == nil {
			s.report.LeftOut = append(s.report.LeftOut, LeftOut{File: e.rel, Why: e.leftOut})
		}
		if e.leftOut != whyEnv {
			s.missing = append(s.missing, e.rel)
		}
	}
	s.entries = kept
	s.report.Files = len(kept)
	for _, id := range order {
		s.report.Questions = append(s.report.Questions, *questions[id])
	}
	needs := map[string]*Need{}
	for _, e := range s.entries {
		text, changed := s.texts[e.rel]
		if !changed {
			continue
		}
		for _, w := range fillWords.FindAllString(text, -1) {
			w = t.longest(w)
			if w == "" {
				continue
			}
			if needs[w] == nil {
				needs[w] = &Need{Name: w, Lines: t.lines[w]}
			}
			p := Place{File: e.rel, Kind: e.kind}
			if n := needs[w].Places; len(n) == 0 || n[len(n)-1] != p {
				needs[w].Places = append(n, p)
			}
		}
	}
	for _, n := range needs {
		s.needs = append(s.needs, *n)
	}
	sort.Slice(s.needs, func(i, j int) bool { return s.needs[i].Name < s.needs[j].Name })
	return nil
}

var fillWords = regexp.MustCompile(`FILL_IN_[A-Z0-9_]+`)

func addName(names []string, name string) []string {
	for _, n := range names {
		if n == name {
			return names
		}
	}
	return append(names, name)
}

// tokens are the words put in the secrets' places. A value has one word wherever it is, so that a
// database and its clients still agree on the password, filled in or not.
type tokens struct {
	byValue map[string]string
	used    map[string]bool
	lines   map[string]bool
	names   map[string]string // what each value was called where it was found first
}

func (t *tokens) of(h hit) string {
	if fillWord.MatchString(h.value) {
		t.used[h.value], t.byValue[h.value] = true, h.value
		return h.value // of the bundle this workspace came in, not filled in yet
	}
	if w := t.byValue[h.value]; w != "" {
		return w
	}
	base := strings.ToUpper(strings.Join(wordsOf(h.name), "_"))
	base = strings.Trim(notWord.ReplaceAllString(base, "_"), "_")
	if base == "" {
		base = "SECRET"
	}
	w := fillPrefix + base
	for i := 2; t.used[w]; i++ {
		w = fmt.Sprintf("%s%s_%d", fillPrefix, base, i)
	}
	t.used[w], t.byValue[h.value], t.names[h.value] = true, w, h.name
	t.lines[w] = strings.Contains(h.value, "\n")
	return w
}

// longest is the word a run of its letters stands for: in FILL_IN_A_b, FILL_IN_A.
func (t *tokens) longest(run string) string {
	for n := len(run); n > len(fillPrefix); n-- {
		if t.used[run[:n]] {
			return run[:n]
		}
	}
	return ""
}

var notWord = regexp.MustCompile(`[^A-Z0-9]+`)

// knownValues are the passwords found, looked for in every other text.
type knownValues []hit

// known leaves out the values that may as well be a plain word (postgres, shop): taken out
// everywhere, they would break the workspace.
func (t *tokens) known() knownValues {
	var out knownValues
	for v := range t.byValue {
		if fillWord.MatchString(v) || strings.ContainsAny(v, "\r\n") || !telling(v) {
			continue
		}
		name := t.names[v]
		seen := map[string]bool{}
		for _, form := range []string{v, url.QueryEscape(v), url.PathEscape(v), strings.ReplaceAll(v, "$", "$$")} {
			if !seen[form] {
				seen[form] = true
				// text: the form looked for; value: what it stands for.
				out = append(out, hit{name: form, value: v, unsure: name})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func telling(v string) bool {
	digit, letter, other := false, false, false
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r < 128 && !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'):
			other = true
		default:
			letter = true
		}
	}
	n := len(v)
	return n >= 12 && (digit || other) || n >= 16 || n >= 6 && digit && letter || n >= 8 && other && letter
}

// in finds them in a text, but where a hit is already.
func (k knownValues) in(text string, there []hit) []hit {
	var hits []hit
	for _, v := range k {
		form := v.name
		for at := 0; ; {
			i := strings.Index(text[at:], form)
			if i < 0 {
				break
			}
			s, e := at+i, at+i+len(form)
			at = e
			// Part of a longer word is another word, unless it is long enough to be no accident.
			if len(form) < 12 && (s > 0 && wordByte(text[s-1]) && wordByte(form[0]) || e < len(text) && wordByte(text[e]) && wordByte(form[len(form)-1])) {
				continue
			}
			j := sort.Search(len(there), func(j int) bool { return there[j].end > s })
			if j < len(there) && there[j].start <= s && e <= there[j].end {
				continue
			}
			hits = append(hits, hit{start: s, end: e, name: v.unsure, value: v.value})
		}
	}
	return hits
}

func wordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// completed is an .env.example with what only the .env has: the keys it lacks, and the values it
// leaves empty or says "yours here" for. The importer makes the new .env of it.
func completed(example, env string) string {
	type line struct{ key, text, value string }
	parse := func(text string) (out []line) {
		for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			m := envLine.FindStringSubmatch(l)
			if m == nil {
				out = append(out, line{text: l})
				continue
			}
			v := strings.TrimSpace(m[2])
			if strings.HasPrefix(v, "#") {
				v = ""
			}
			out = append(out, line{key: m[1], text: l, value: strings.Trim(v, `"'`)})
		}
		return out
	}
	own := map[string]line{}
	var order []string
	for _, l := range parse(env) {
		if l.key != "" {
			if _, ok := own[l.key]; !ok {
				order = append(order, l.key)
			}
			own[l.key] = l
		}
	}
	var b strings.Builder
	there := map[string]bool{}
	for _, l := range parse(strings.TrimRight(example, "\r\n")) {
		if l.key != "" {
			there[l.key] = true
			if mine, ok := own[l.key]; ok && mine.value != "" && (l.value == "" || yoursHere.MatchString(l.value)) {
				l.text = mine.text
			}
		}
		b.WriteString(l.text + "\n")
	}
	more := false
	for _, k := range order {
		if !there[k] {
			if !more {
				b.WriteString("\n# Only in the .env this bundle was made from:\n")
				more = true
			}
			b.WriteString(own[k].text + "\n")
		}
	}
	return b.String()
}

// Preview is what ExportZip would take out, without writing anything.
func Preview(root string) (Report, error) {
	c, err := config.Load(root)
	if err != nil {
		return Report{}, err
	}
	s, err := collect(c, root, "", false)
	if err != nil {
		return Report{}, err
	}
	if err := s.strip(nil); err != nil {
		return Report{}, err
	}
	return s.report, nil
}

func (m Manifest) marshal() []byte {
	data, _ := json.MarshalIndent(m, "", "  ")
	return data
}
