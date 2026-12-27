// Package anon makes what Rıhtım writes down about itself (internal/applog, internal/report) free of
// what belongs to a company or a person: passwords and keys, domains, addresses, e-mails, names of
// people, computers, folders, projects, services and images. Each gets a stand-in made of its kind and a
// few characters: domain-3f9a1. The same thing has the same one in every file made on this computer, so
// a log can still be followed; another computer has others, and nobody can work the name out from it.
//
// What is recognised: anything with a form of its own, whatever is written under a key that says what it
// is (Value), and the names Learn was told of, wherever they turn up. A name that has none of these, in
// the middle of a sentence, cannot be recognised: for those the person gives words of their own (Hide).
package anon

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/net/publicsuffix"

	"github.com/chtcngz/rihtim/internal/bundle"
	"github.com/chtcngz/rihtim/internal/files"
)

const maxNames = 20000

// Anon is one computer's stand-ins.
type Anon struct {
	key     []byte
	secrets bundle.Redactor

	mu    sync.RWMutex
	names map[string]string // small letters -> stand-in
	words []string          // a company's own: hidden inside other words too
	re    *regexp.Regexp    // of words
	given map[string]string // stand-in -> what it stands for
}

// New gives the stand-ins that go with the key kept in file, which it makes when it is not there. One
// that cannot be kept serves this run.
func New(file string) *Anon {
	a := With(nil)
	if file == "" {
		return a
	}
	var kept struct {
		Key string `json:"key"`
	}
	if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &kept) == nil {
		if k, err := hex.DecodeString(kept.Key); err == nil && len(k) >= 16 {
			a.key = k
			return a
		}
	}
	kept.Key = hex.EncodeToString(a.key)
	if data, err := json.Marshal(kept); err == nil && os.MkdirAll(filepath.Dir(file), 0o755) == nil {
		_ = files.Replace(file, data, 0o600)
	}
	return a
}

// DefaultFile is where the key is; every program of Rıhtım's on this computer uses the same one.
func DefaultFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "anonymous.json")
}

// With is New with a key given; nil: one made for this run.
func With(key []byte) *Anon {
	if len(key) == 0 {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
	}
	a := &Anon{key: key, names: map[string]string{}, given: map[string]string{}}
	a.secrets.Mark = func(v string) string { return "[secret-" + a.mark("\x00"+v) + "]" }
	a.learnComputer()
	return a
}

func (a *Anon) mark(v string) string {
	m := hmac.New(sha256.New, a.key)
	m.Write([]byte(strings.ToLower(v)))
	return hex.EncodeToString(m.Sum(nil))[:5]
}

func (a *Anon) standIn(kind, v string) string {
	s := kind + "-" + a.mark(v)
	a.mu.RLock()
	_, there := a.given[s]
	a.mu.RUnlock()
	if !there {
		a.mu.Lock()
		if len(a.given) < maxNames {
			a.given[s] = v
		}
		a.mu.Unlock()
	}
	return s
}

// Given lists what the stand-ins in text stand for, for the person at this computer only.
func (a *Anon) Given(text string) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var rows []string
	seen := map[string]bool{}
	for _, s := range standIn.FindAllString(text, -1) {
		if v, ok := a.given[s]; ok && !seen[s] {
			seen[s] = true
			rows = append(rows, s+" = "+v)
		}
	}
	sort.Strings(rows)
	return strings.Join(rows, "\n")
}

// --- what is told ------------------------------------------------------------------------------------

// Learn tells of names of a kind (service, container, project, image, user…): they are hidden wherever
// they turn up from now on. One made of everyday technical words (redis, api-gateway) stays.
func (a *Anon) Learn(kind string, names ...string) {
	for _, n := range names {
		n = strings.TrimSpace(n)
		if len(n) < 2 || len(n) > 200 || Everyday(n) || hexID.MatchString(n) || standInOnly.MatchString(n) {
			continue
		}
		low := strings.ToLower(n)
		a.mu.RLock()
		_, there := a.names[low]
		full := len(a.names) >= maxNames
		a.mu.RUnlock()
		if there || full {
			continue
		}
		s := a.standIn(kind, n)
		a.mu.Lock()
		a.names[low] = s
		a.mu.Unlock()
	}
}

// Hide has words hidden inside other words too: a company's name, as in ACME_API_URL.
func (a *Anon) Hide(words ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, w := range words {
		w = strings.ToLower(strings.TrimSpace(w))
		if len([]rune(w)) < 3 || a.has(w) {
			continue
		}
		a.words = append(a.words, w)
	}
	if len(a.words) == 0 {
		return
	}
	// The longer one first: of acme and acmesoft both are whole.
	sort.Slice(a.words, func(i, j int) bool { return len(a.words[i]) > len(a.words[j]) })
	var quoted []string
	for _, w := range a.words {
		quoted = append(quoted, regexp.QuoteMeta(w))
	}
	a.re = regexp.MustCompile(`(?i)` + strings.Join(quoted, "|"))
}

func (a *Anon) has(w string) bool {
	for _, x := range a.words {
		if x == w {
			return true
		}
	}
	return false
}

// LearnFiles reads a workspace's files for their secrets, and for whose they are: the domains and
// registries in them name the company.
func (a *Anon) LearnFiles(paths ...string) {
	a.Learn("secret", a.secrets.Learn(paths...)...) // but for words everybody has: postgres
	for _, p := range paths {
		if fi, err := os.Stat(p); err != nil || fi.Size() > 2<<20 {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		text := string(data)
		for _, m := range imageRow.FindAllStringSubmatch(text, -1) {
			a.LearnImage(m[1])
		}
		for _, m := range hostToken.FindAllString(text, -1) {
			if h := strings.Trim(m, "."); isDomain(h, false) && !public(h) {
				a.LearnDomain(h)
			}
		}
	}
}

// LearnDomain hides the name a domain is registered under also where it stands alone.
func (a *Anon) LearnDomain(h string) {
	h = strings.ToLower(h)
	if public(h) {
		return
	}
	own, err := publicsuffix.EffectiveTLDPlusOne(h)
	if err != nil {
		return
	}
	if w, _, _ := strings.Cut(own, "."); len(w) >= 4 && !Everyday(w) {
		a.Hide(w)
	}
}

// LearnImage tells of an image: registry.acme.com/shop/orders:1.2.
func (a *Anon) LearnImage(ref string) {
	ref, _, _ = strings.Cut(ref, "@")
	parts := strings.Split(ref, "/")
	last := len(parts) - 1
	parts[last], _, _ = strings.Cut(parts[last], ":")
	if len(parts) > 1 && strings.ContainsAny(parts[0], ".:") {
		host, _, _ := strings.Cut(parts[0], ":")
		if isDomain(host, true) {
			a.LearnDomain(host)
		}
		if public(host) && !strings.HasSuffix(host, "docker.io") && len(parts) > 2 && !Everyday(parts[1]) {
			a.Learn("name", parts[1])
		}
		parts = parts[1:]
	}
	a.Learn("image", parts...)
}

// LearnPath tells of the folders of a path: C:\Users\ayse\Projects\acme.
func (a *Anon) LearnPath(p string) {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if len(seg) > 2 && !strings.Contains(seg, ":") {
			a.Learn("folder", seg)
		}
	}
}

func (a *Anon) learnComputer() {
	for _, v := range []string{"USERNAME", "USER", "LOGNAME"} {
		if u := os.Getenv(v); u != "root" && len(u) > 2 {
			a.Learn("user", u)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if u := filepath.Base(home); len(u) > 2 && u != "root" {
			a.Learn("user", u)
		}
	}
	if h, err := os.Hostname(); err == nil {
		a.Learn("computer", h)
	}
	for _, v := range []string{"COMPUTERNAME", "USERDOMAIN", "USERDNSDOMAIN"} {
		a.Learn("computer", os.Getenv(v))
	}
}

// --- values ------------------------------------------------------------------------------------------

// Value is v, written under key, as it may be told. A key that says what it is (service, host, path…)
// has it hidden whatever it looks like, unless it is a name everybody has.
func (a *Anon) Value(key, v string) string {
	if v == "" {
		return v
	}
	low := strings.ToLower(key)
	switch low {
	case "arg":
		return a.arg(v)
	case "path", "dir", "folder", "file", "root":
		return a.Text(a.path(v))
	case "ip":
		return a.Text(v)
	case "word":
		return a.name("text", v)
	case "adapter", "issuer", "subject", "owner", "organization":
		return a.maker(low, v)
	case "vpn":
		return a.maker("adapter", v)
	case "roots":
		return a.maker("issuer", v)
	}
	if kind, ok := nameKeys[low]; ok {
		if low == "image" {
			a.LearnImage(v)
			return a.Text(v)
		}
		return a.name(kind, v)
	}
	// Judged by its name too: password, token.
	if t := a.secrets.Redact(key + "=" + v); !strings.HasPrefix(t, key+"="+v) && strings.HasPrefix(t, key+"=") {
		v = t[len(key)+1:]
	}
	return a.Text(v)
}

var nameKeys = map[string]string{
	"service": "service", "container": "container", "project": "project", "workspace": "project", "name": "name", "volume": "volume",
	"network": "network", "topic": "name", "stream": "name", "database": "name", "branch": "name", "repository": "name", "group": "name",
	"image": "image", "user": "user", "username": "user", "computer": "computer", "host": "host", "hostname": "host", "proxy": "host", "script": "host",
	"server": "host", "domain": "domain", "suffix": "domain", "target": "name", "context": "name", "distro": "name",
}

func (a *Anon) name(kind, v string) string {
	t := a.Text(v)
	if t != v || Everyday(v) || hexID.MatchString(v) || standInOnly.MatchString(v) {
		return t
	}
	host, _, _ := strings.Cut(v, ":")
	if _, err := netip.ParseAddr(strings.Trim(v, "[]")); err == nil || public(host) || strings.Contains(v, "://") {
		return t // it has a form, and stayed: a public one, this computer
	}
	a.Learn(kind, v)
	return a.standIn(kind, v)
}

// maker is the name of a network adapter or of who gave a certificate out: the makers everybody knows
// are told, for they say which VPN or proxy it is; the rest is hidden.
func (a *Anon) maker(kind, v string) string {
	var known []string
	for _, m := range makers.FindAllString(v, -1) {
		if n := len(known); n == 0 || !strings.EqualFold(known[n-1], m) {
			known = append(known, m)
		}
	}
	rest := makers.ReplaceAllString(v, "")
	if strings.TrimFunc(rest, func(r rune) bool { return !unicode.IsLetter(r) }) == "" || everydayWords(rest) {
		return a.Text(v)
	}
	return strings.Join(append(known, a.standIn(kind, v)), " ")
}

// arg is an argument of a command: options and technical words stay.
func (a *Anon) arg(v string) string {
	if v == "" || len(v) > 4000 {
		return a.Text(v)
	}
	if strings.HasPrefix(v, "-") {
		if opt, rest, ok := strings.Cut(v, "="); ok && !strings.ContainsAny(opt, " \t") {
			if t := a.Text(v); t != v {
				return t
			}
			return opt + "=" + a.arg(rest)
		}
		return a.Text(v)
	}
	if t := a.Text(v); t != v || !plainName.MatchString(v) {
		return t
	}
	if k, rest, ok := strings.Cut(v, "="); ok && rest != "" {
		return k + "=" + a.name("name", rest)
	}
	return a.name("name", v)
}

var plainName = regexp.MustCompile(`^[\pL\pN][\pL\pN_.=-]*$`)

// --- texts -------------------------------------------------------------------------------------------

var (
	standIn     = regexp.MustCompile(`\b[a-z]+-[0-9a-f]{5}\b`)
	standInOnly = regexp.MustCompile(`^(?:[a-z]+-)+[0-9a-f]{5}(?:\.[\w-]+)*$`)
	hexID       = regexp.MustCompile(`^(?:sha256:)?[0-9a-f]{12,}$`)
	email       = regexp.MustCompile(`[\pL\pN._%+-]+@[\pL\pN-]+(?:\.[\pL\pN-]+)+`)
	// Of a Go module in a stack.
	moduleVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+`)
	hostToken     = regexp.MustCompile(`[\pL\pN_](?:[\pL\pN_-]*[\pL\pN_])?(?:\.[\pL\pN_](?:[\pL\pN_-]*[\pL\pN_])?)+`)
	// What a host stands after, whatever its last part is: intranet hosts have no dot at all.
	afterHost = regexp.MustCompile(`((?:://(?:[^\s/@"'<>]*@)?)|(?:\bdial (?:tcp|udp)[46]?:? (?:lookup )?)|(?:\bproxyconnect tcp:? )|(?:\blookup )|(?:\bno such host:? )|(?:\bfor host )|(?:\bvalid for )|(?:\bresolve host:? ))([\pL\pN_](?:[\pL\pN_.-]*[\pL\pN_])?)`)
	ipv4      = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	ipv6      = regexp.MustCompile(`(?:[0-9A-Fa-f]{0,4}:){2,7}(?:[0-9A-Fa-f]{0,4})(?:%[\w]+)?`)
	mac       = regexp.MustCompile(`\b(?:[0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}\b`)
	version   = regexp.MustCompile(`(?i)(?:version|sürüm|kernel|wslg?|\bv)[^\d\n]{0,14}$`)
	winPath   = regexp.MustCompile(`(?:\b[A-Za-z]:(?:\\{1,2}|/)|\\\\)[^\s"'<>|*?:;,()]+(?: [^\s"'<>|*?:;,()\\/]+[\\/][^\s"'<>|*?:;,()]*)*`)
	nixPath   = regexp.MustCompile(`(?:/mnt/[a-z]|/home|/Users|/host_mnt|/root|~)/[^\s"'<>|*?:;,()]+`)
	rootPath  = regexp.MustCompile(`(?:\.{1,2})?(?:[\\/][^\s"'<>|*?:;,()\\/\]\[={}$]+){2,}|\.{1,2}[\\/][^\s"'<>|*?:;,()\]\[={}$]+`)
	// The owner and repository of a public host's address, and any address' path.
	urlPath   = regexp.MustCompile(`(://[^\s/"'<>]+/)([^\s"'<>?#]+)`)
	dockerAPI = regexp.MustCompile(`(/(?:containers|images|volumes|networks|services|configs|secrets)/)([^\s/?"']+(?:/[^\s?"']+)?)`)
	javaName  = regexp.MustCompile(`\b(?:com|org|net|io|tr|de|eu|co|gov|biz|info)\.[a-z][\w]*(?:\.[\w$]+)+`)
	token     = regexp.MustCompile(`[\pL\pN_](?:[\pL\pN_.-]*[\pL\pN_])?`)
	imageRow  = regexp.MustCompile(`(?m)^\s*["']?image["']?\s*:\s*["']?([^\s"'#]+)`)
)

// Text is text without what belongs to somebody.
func (a *Anon) Text(text string) string {
	if text == "" {
		return text
	}
	text = a.secrets.Redact(text)
	if strings.Contains(text, "@") {
		text = email.ReplaceAllStringFunc(text, func(m string) string {
			name, host, _ := strings.Cut(m, "@")
			if public(host) && name == "git" || moduleVersion.MatchString(host) {
				return m // git@github.com; a module's version, v2@v2.17.2
			}
			return a.standIn("email", m)
		})
	}
	if strings.ContainsAny(text, `/\~`) {
		text = winPath.ReplaceAllStringFunc(text, a.path)
		text = nixPath.ReplaceAllStringFunc(text, a.path)
		if strings.Contains(text, "://") {
			text = urlPath.ReplaceAllStringFunc(text, a.urlPath)
		}
		text = replaceAt(rootPath, text, func(text string, s, e int) string {
			if s > 0 && (isWord(text[s-1]) || strings.IndexByte("/\\.:-}$]", text[s-1]) >= 0) {
				return text[s:e] // the rest of an address or of a path looked at before
			}
			return a.path(text[s:e])
		})
		text = dockerAPI.ReplaceAllStringFunc(text, a.apiPath)
	}
	if strings.Contains(text, ".") {
		text = replaceAt(javaName, text, a.java)
	}
	text = afterHost.ReplaceAllStringFunc(text, func(m string) string {
		g := afterHost.FindStringSubmatch(m)
		return g[1] + a.host(g[2], true)
	})
	if strings.Contains(text, ".") {
		text = replaceAt(ipv4, text, a.ipv4)
		text = replaceAt(hostToken, text, func(line string, s, e int) string { return a.host(line[s:e], false) })
	}
	if strings.Contains(text, ":") {
		text = mac.ReplaceAllStringFunc(text, func(m string) string { return a.standIn("mac", m) })
		text = replaceAt(ipv6, text, a.ipv6)
	}
	a.mu.RLock()
	re, names := a.re, len(a.names)
	a.mu.RUnlock()
	if names > 0 {
		text = token.ReplaceAllStringFunc(text, a.known)
	}
	if re != nil {
		text = re.ReplaceAllStringFunc(text, func(m string) string { return a.standIn("word", m) })
	}
	return text
}

// replaceAt is ReplaceAllStringFunc for a do that looks at what is around the match.
func replaceAt(re *regexp.Regexp, text string, do func(text string, s, e int) string) string {
	at := 0
	var b strings.Builder
	for _, m := range re.FindAllStringIndex(text, -1) {
		b.WriteString(text[at:m[0]])
		b.WriteString(do(text, m[0], m[1]))
		at = m[1]
	}
	if at == 0 {
		return text
	}
	b.WriteString(text[at:])
	return b.String()
}

// known replaces a word that was told of. A container is its service with something around it:
// shop-orders-1, shop_orders_run_3f.
func (a *Anon) known(w string) string {
	if s, ok := a.lookUp(w); ok {
		return s
	}
	if !strings.ContainsAny(w, "-_.") || standInOnly.MatchString(w) {
		return w
	}
	var b strings.Builder
	for len(w) > 0 {
		found := false
		// The longest name this begins with that ends where a word does.
		for e := len(w); e > 1; e-- {
			if e < len(w) && !strings.ContainsRune("-_.", rune(w[e])) {
				continue
			}
			if s, ok := a.lookUp(w[:e]); ok {
				b.WriteString(s)
				w, found = w[e:], true
				break
			}
		}
		if found && w == "" {
			break
		}
		i := strings.IndexAny(w, "-_.")
		if i < 0 {
			b.WriteString(w)
			break
		}
		b.WriteString(w[:i+1])
		w = w[i+1:]
	}
	return b.String()
}

func (a *Anon) lookUp(w string) (string, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	s, ok := a.names[strings.ToLower(w)]
	return s, ok
}

func (a *Anon) host(h string, sure bool) string {
	if ownPage(h) {
		return h
	}
	if standInOnly.MatchString(h) || !isDomain(h, sure) || public(h) {
		return h
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return h // the addresses' own turn
	}
	if !strings.Contains(h, ".") {
		if Everyday(h) || numbers.MatchString(h) {
			return h
		}
		if s, ok := a.lookUp(h); ok { // a service asked by its name
			return s
		}
		return a.standIn("host", h)
	}
	if own, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(h)); err == nil && !strings.EqualFold(own, h) {
		return a.standIn("host", h[:len(h)-len(own)-1]) + "." + a.standIn("domain", own)
	}
	return a.standIn("domain", h)
}

var numbers = regexp.MustCompile(`^[\d.]+$`)

// Last parts that files have as well.
var fileEnds = set(`sh py rs md pl zip mov so cc ps app ai ms map name run java kt go js ts sql conf txt log bat cmd sys lib bin id info now new dev pub`)

var fileKinds = set(`yml yaml json jsonc xml toml ini cfg cnf env properties lock bak tmp tmpl tpl csv xls xlsx doc docx pdf png jpg jpeg gif svg ico html css scss
	jar war class exe dll msi gz tgz tar zst rar 7z crt cer pem p12 pfx jks key pub service sock pid db sqlite log md rst http code-workspace iml sln csproj example local dist
	vue tsx jsx mjs cjs java kt py rb php cs go rs c h cpp gradle dockerfile git d jsonl yamllint`)

// Names an inside network gives itself; no public one ends so.
var insideEnds = set(`local internal corp lan intra intranet home private localdomain yerel ic ad test domain kurum sirket holding office ofis prod cluster`)

// isDomain tells a domain from a file's name, a Java class, a compose label. sure: it stands where only a
// host can.
func isDomain(h string, sure bool) bool {
	h = strings.ToLower(strings.Trim(h, "."))
	i := strings.LastIndexByte(h, '.')
	if i < 0 {
		return sure
	}
	last := h[i+1:]
	if sure {
		return true
	}
	if insideEnds[last] {
		return true
	}
	if fileEnds[last] && (strings.Count(h, ".") == 1 || last != "app" && last != "dev" && last != "ai" && last != "info") {
		return false
	}
	_, icann := publicsuffix.PublicSuffix(h)
	return icann && !strings.Contains(h, "_")
}

// openHosts are everybody's: which of them did not answer is what a fault is about.
var openHosts = strings.Fields(`docker.io docker.com docker.internal localhost localdomain ghcr.io gcr.io quay.io mcr.microsoft.com microsoft.com windows.com
	windows.net azureedge.net github.com githubusercontent.com githubassets.com github.io gitlab.com bitbucket.org google.com googleapis.com golang.org go.dev
	npmjs.org npmjs.com nodejs.org yarnpkg.com maven.org apache.org spring.io gradle.org pypi.org pythonhosted.org debian.org ubuntu.com alpinelinux.org
	k8s.io elastic.co confluent.io redpanda.com traefik.io letsencrypt.org digicert.com cloudflare.com cloudflarestorage.com cloudfront.net amazonaws.com
	postgresql.org redis.io nats.io kafka.apache.org jaegertracing.io w3.org json-schema.org example.com example.org opencontainers.org mozilla.org
	compose.project compose.service cluster.local crates.io jsr.io hashicorp.com packagist.org rubygems.org nuget.org jitpack.io`)

func public(h string) bool {
	h = strings.ToLower(strings.Trim(h, "."))
	for _, o := range openHosts {
		if h == o || strings.HasSuffix(h, "."+o) {
			// A name before one that customers have their own under is somebody's.
			switch o {
			case "localhost":
				return h == o || Everyday(strings.TrimSuffix(h, "."+o))
			case "amazonaws.com", "github.io", "cloudfront.net", "windows.net", "azureedge.net":
				return h == o
			}
			return true
		}
	}
	return false
}

// ipv4: this computer's own and Docker's usual ones stay; of others the network and the address have
// marks of their own, so that two on one network are seen to be.
func (a *Anon) ipv4(text string, s, e int) string {
	v := text[s:e]
	ip, err := netip.ParseAddr(v)
	if err != nil || version.MatchString(text[max(0, s-24):s]) || s > 0 && (text[s-1] == '.' || text[s-1] == '-') || e < len(text)-1 && text[e] == '.' && unicode.IsDigit(rune(text[e+1])) {
		return v
	}
	return a.ip(ip, v)
}

var usual = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("172.17.0.0/16"), netip.MustParsePrefix("192.168.65.0/24"),
	netip.MustParsePrefix("255.0.0.0/8"), netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("8.8.0.0/16"),
	netip.MustParsePrefix("1.1.1.0/24"), netip.MustParsePrefix("::/127"), netip.MustParsePrefix("ff00::/8")}

func (a *Anon) ip(ip netip.Addr, v string) string {
	for _, p := range usual {
		if p.Contains(ip.WithZone("")) {
			return v
		}
	}
	kind, bits := "ip-public", 24
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
		kind = "ip-private"
	}
	if ip.Is6() {
		bits = 64
	}
	net, err := ip.WithZone("").Prefix(bits)
	if err != nil {
		return a.standIn(kind, v)
	}
	last := a.mark(v)
	if ip.Is4() && ip.As4()[3] == 0 {
		last = "0" // the network itself
	}
	return a.standIn(kind, net.String()) + "." + last
}

func (a *Anon) ipv6(text string, s, e int) string {
	v := text[s:e]
	ip, err := netip.ParseAddr(v)
	if err != nil || len(v) < 4 || s > 0 && (isWord(text[s-1]) || text[s-1] == ':') || e < len(text) && isWord(text[e]) {
		return v
	}
	return a.ip(ip, v)
}

func isWord(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// path hides the folders and files of a path that are somebody's own, and keeps what a fault may hang
// on: how deep it is, the file's kind, a space or a letter such as ş in it.
func (a *Anon) path(p string) string {
	var b strings.Builder
	at := 0
	sep := func(i int) bool { return p[i] == '/' || p[i] == '\\' }
	for i := 0; i <= len(p); i++ {
		if i < len(p) && !sep(i) {
			continue
		}
		b.WriteString(a.segment(p[at:i]))
		if i < len(p) {
			b.WriteByte(p[i])
		}
		at = i + 1
	}
	return b.String()
}

func (a *Anon) segment(s string) string {
	if len(s) < 2 || s == ".." || len(s) == 2 && s[1] == ':' || standInOnly.MatchString(s) || Everyday(s) || hexID.MatchString(s) || strings.HasPrefix(s, "[secret") {
		return s
	}
	name, ext := s, ""
	if i := strings.LastIndexByte(s, '.'); i > 0 && (fileKinds[strings.ToLower(s[i+1:])] || fileEnds[strings.ToLower(s[i+1:])]) {
		if Everyday(s[:i]) {
			return s
		}
		name, ext = s[:i], s[i:]
	}
	if known, ok := a.lookUp(s); ok {
		return known
	}
	if known, ok := a.lookUp(name); ok {
		return known + ext
	}
	kind := "folder"
	if ext != "" {
		kind = "file"
	}
	if strings.Contains(name, " ") {
		kind = "spaced-" + kind
	}
	for _, r := range name {
		if r > 127 {
			kind = "nonascii-" + kind
			break
		}
	}
	return a.standIn(kind, name) + ext
}

// ownPage: the address the window's page has.
func ownPage(host string) bool {
	return host == "wails" || host == "wails.localhost" || strings.HasPrefix(host, "wails.localhost:")
}

func (a *Anon) urlPath(m string) string {
	g := urlPath.FindStringSubmatch(m)
	host := strings.ToLower(strings.Trim(g[1], ":/"))
	if ownPage(host) {
		return m // the file and line an error is at
	}
	if public(host) && !strings.Contains(host, "github") && !strings.Contains(host, "gitlab") && !strings.Contains(host, "bitbucket") {
		return m
	}
	return g[1] + a.path(g[2])
}

func (a *Anon) apiPath(m string) string {
	g := dockerAPI.FindStringSubmatch(m)
	parts := strings.Split(g[2], "/")
	for i, p := range parts {
		if p == "json" || p == "start" || p == "stop" || p == "" {
			continue
		}
		name, tag, tagged := strings.Cut(p, ":")
		if tagged && name == "sha256" {
			continue
		}
		if parts[i] = a.segment(name); tagged {
			parts[i] += ":" + tag
		}
	}
	return g[1] + strings.Join(parts, "/")
}

// Whose Java packages say nothing about the company.
var openPackages = regexp.MustCompile(`^(?:org\.(?:springframework|apache|hibernate|postgresql|slf4j|jboss|eclipse|junit|flywaydb|aspectj|keycloak|infinispan|quartz|yaml|xnio|wildfly|elasticsearch|mybatis|jooq|liquibase|codehaus|gradle|bouncycastle|opencontainers|label)|com\.(?:docker|zaxxer|fasterxml|google|mysql|microsoft|oracle|sun|github|amazonaws|mongodb|netflix|p6spy|atomikos|wailsapp|datastax|rabbitmq)|io\.(?:netty|lettuce|micrometer|undertow|projectreactor|swagger|grpc|opentelemetry|confluent|smallrye|quarkus|vertx|jsonwebtoken|github|traefik|nats)|net\.(?:bytebuddy|sf|java|ttddyy|logstash)|tr\.unix)\.`)

// java hides the owner in a class's name: com.acme.orders.OrderService.
func (a *Anon) java(text string, s, e int) string {
	v := text[s:e]
	if openPackages.MatchString(v) || s > 0 && (text[s-1] == '/' || text[s-1] == '@' || text[s-1] == '.' || text[s-1] == '-') || isDomain(v, false) && !strings.ContainsAny(v, "$ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		return v
	}
	parts := strings.Split(v, ".")
	own := 1
	if len(parts) > 2 && set2(parts[0]+"."+parts[1]) {
		own = 2
	}
	if own < len(parts)-1 && !Everyday(parts[own]) {
		parts[own] = a.standIn("company", parts[own])
	}
	for i := own + 1; i < len(parts); i++ {
		if !Everyday(parts[i]) {
			parts[i] = a.standIn("code", parts[i])
		}
	}
	return strings.Join(parts, ".")
}

func set2(s string) bool {
	switch s {
	case "tr.com", "tr.org", "tr.gov", "tr.net", "tr.edu", "com.tr", "tr.gen":
		return true
	}
	return false
}

// JSON is a JSON text (or one JSON a line) with each value judged by its key.
func (a *Anon) JSON(data []byte) string {
	var out []string
	d := json.NewDecoder(strings.NewReader(string(data)))
	d.UseNumber()
	for d.More() {
		var v any
		if d.Decode(&v) != nil {
			return a.Text(string(data))
		}
		b, err := json.Marshal(a.walk("", v))
		if err != nil {
			return ""
		}
		out = append(out, string(b))
	}
	return strings.Join(out, "\n")
}

func (a *Anon) walk(key string, v any) any {
	switch x := v.(type) {
	case string:
		return a.Value(key, x)
	case []any:
		for i := range x {
			x[i] = a.walk(key, x[i])
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, w := range x {
			out[a.Text(k)] = a.walk(k, w)
		}
		return out
	}
	return v
}

// Settings is a file of a workspace as the report shows it. Its shape is what a fault is found by: the
// keys stay, as do numbers, switches, references, and words everybody has; other values become a
// stand-in. Of an env file it tells which values are set.
func (a *Anon) Settings(path, text string) string {
	text = a.secrets.Readable(path, text)
	if len(text) > 200<<10 {
		text = text[:200<<10] + "\n…"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if c := strings.TrimSpace(l); strings.HasPrefix(c, "#") {
			lines[i] = "" // a note says whatever it likes
			continue
		} else if j := strings.Index(l, " #"); j >= 0 {
			l = l[:j]
		}
		m := settingRow.FindStringSubmatch(l)
		if m == nil {
			lines[i] = a.Text(l)
			continue
		}
		lines[i] = m[1] + a.settingKey(m[2]) + m[3] + a.scalar(m[2], m[4])
	}
	return blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n")
}

var (
	settingRow = regexp.MustCompile(`^(\s*(?:- )?)(?:([\w./$ -]+?)(\s*[:=]\s*))?(.*)$`)
	blankLines = regexp.MustCompile(`\n\s*\n+`)
)

func (a *Anon) settingKey(k string) string {
	if k == "" || Everyday(k) {
		return k
	}
	if strings.ContainsAny(k, "/") { // a folder of a list: ./conf/app.yml:/etc/app.yml
		return a.Text(a.path(k))
	}
	return a.Text(k)
}

func (a *Anon) scalar(key, v string) string {
	bare := strings.Trim(strings.TrimSpace(v), `"'`)
	if bare == "" || strings.ContainsAny(bare[:1], "&*{[|>") && len(bare) < 3 {
		return v
	}
	t := a.Text(bare)
	if t != bare || Everyday(bare) || shape.MatchString(bare) || strings.HasPrefix(bare, "(") {
		return t
	}
	if strings.HasPrefix(key, "image") {
		return a.Value("image", bare)
	}
	// Lists, folders and commands: piece by piece.
	return token.ReplaceAllStringFunc(bare, func(w string) string {
		if Everyday(w) || shape.MatchString(w) || standInOnly.MatchString(w) || w == "secret" {
			return w
		}
		return a.name("text", w)
	})
}

var shape = regexp.MustCompile(`^(?:[\d.:/%-]+(?:[a-zA-Z]{1,3})?|\$\{?\w+\}?|\$\{\w+:?[-?][\d]*\}|(?:\$\{\w+\}[:./]?)+[\d:]*)$`)
