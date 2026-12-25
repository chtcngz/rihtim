package explorer

import (
	"context"
	"crypto/sha256"
	"net"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/chtcngz/rihtim/internal/docker"
)

// The login of a Kafka, a NATS, a Redis or a PostgreSQL, looked for where the workspace already says it: the
// service's own command line, environment and configuration file, then the other services of its
// workspace that connect to it. The developer is asked only where none of it works, and a login
// found here stays in the backend.
//
// Two rules keep a guess from doing harm. A login goes only to the service it is kept for: the
// setting that holds it names that service's address, or stands beside one that does. And few are
// tried (limitLogins, Refusals), as the service may lock an account that is refused too often.

// Credential is a login found in the workspace. The zero value is none: an anonymous connection.
type Credential struct {
	User      string
	Password  string
	Token     string // NATS
	Creds     string // NATS: the content of a .creds file
	Mechanism string // Kafka
	Database  string // PostgreSQL: the one the login is used for
}

// String keeps the login out of logs and messages.
func (Credential) String() string { return "[login]" }

// GoString does the same for %#v.
func (Credential) GoString() string { return "[login]" }

// What is tried on one service at a time, the login its own settings hold included.
const (
	maxLogins        = 3
	maxLoginsPerUser = 2
)

// refusalKept is how long a refused login is not tried again: about as long as accounts are locked
// or their refusals counted for.
const refusalKept = 15 * time.Minute

// limitLogins are the logins worth trying after those tried already: each once, few in all.
func limitLogins(list []Credential, tried ...Credential) []Credential {
	seen, users := map[Credential]bool{{}: true}, map[string]int{}
	for _, c := range tried {
		seen[c] = true
		users[c.User]++
	}
	var out []Credential
	for _, c := range list {
		if seen[c] || len(tried)+len(out) >= maxLogins || c.User != "" && users[c.User] >= maxLoginsPerUser {
			continue
		}
		seen[c] = true
		users[c.User]++
		out = append(out, c)
	}
	return out
}

// Refusals remembers the logins a service refused, so that opening it again and again does not try
// them each time. It keeps only their hashes. The zero value is ready to use.
type Refusals struct {
	mu sync.Mutex
	at map[[sha256.Size]byte]time.Time
}

func refusalKey(containerID string, c Credential) [sha256.Size]byte {
	return sha256.Sum256([]byte(strings.Join([]string{containerID, c.User, c.Password, c.Token, c.Creds, c.Mechanism}, "\x00")))
}

// Add notes that the service refused the login.
func (r *Refusals) Add(containerID string, c Credential) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at == nil {
		r.at = map[[sha256.Size]byte]time.Time{}
	}
	now := time.Now()
	for k, at := range r.at {
		if now.Sub(at) > refusalKept {
			delete(r.at, k)
		}
	}
	r.at[refusalKey(containerID, c)] = now
}

// Without leaves out the logins the service refused a short while ago.
func (r *Refusals) Without(containerID string, list []Credential) []Credential {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Credential
	for _, c := range list {
		if at, ok := r.at[refusalKey(containerID, c)]; !ok || time.Since(at) > refusalKept {
			out = append(out, c)
		}
	}
	return out
}

// Workspace is a service with the containers around it. Read reads a file of a container ("" where
// it cannot be read).
type Workspace struct {
	Target Target
	Peers  []Target
	Read   func(containerID, file string) string
}

type containerSource interface {
	ContainerDetailsAPI(ctx context.Context, id string) (docker.ContainerDetails, error)
	ContainersFilteredAPI(ctx context.Context, withSize bool, filters map[string][]string) ([]docker.Container, error)
	ReadTextAPI(ctx context.Context, id, path string, max int64) (string, error)
}

// aloneWorkspace is a service with no container around it.
func aloneWorkspace(ctx context.Context, eng containerSource, t Target) Workspace {
	return Workspace{Target: t, Read: func(id, file string) string {
		text, err := eng.ReadTextAPI(ctx, id, file, 256<<10)
		if err != nil {
			return ""
		}
		return text
	}}
}

// LoadWorkspace reads what is around a service: the containers of its compose project, else those of
// its own networks, the running ones first (a service moved to the IDE is stopped, its settings still
// say how it connects). An engine that does not answer leaves the service alone.
func LoadWorkspace(ctx context.Context, eng containerSource, t Target) Workspace {
	w := aloneWorkspace(ctx, eng, t)
	filters := map[string][]string{}
	if project := t.Labels["com.docker.compose.project"]; project != "" {
		filters["label"] = []string{"com.docker.compose.project=" + project}
	} else {
		for name := range t.Networks {
			if name != "bridge" && name != "host" && name != "none" {
				filters["network"] = append(filters["network"], name)
			}
		}
		if len(filters) == 0 {
			return w
		}
	}
	list, err := eng.ContainersFilteredAPI(ctx, false, filters)
	if err != nil {
		return w
	}
	sort.Slice(list, func(i, j int) bool {
		if a, b := list[i].State == "running", list[j].State == "running"; a != b {
			return a
		}
		return list[i].Name < list[j].Name
	})
	for _, c := range list {
		if c.ID == t.ID || len(w.Peers) == 100 {
			continue
		}
		if d, err := eng.ContainerDetailsAPI(ctx, c.ID); err == nil {
			w.Peers = append(w.Peers, d)
		}
	}
	return w
}

func (w Workspace) read(t Target, file string) string {
	if w.Read == nil || file == "" {
		return ""
	}
	return w.Read(t.ID, path.Clean("/"+file))
}

// secret is a setting's value, or the first line of the file its _FILE twin names.
func (w Workspace) secret(t Target, names ...string) string {
	for _, n := range names {
		if v := t.Env[n]; v != "" {
			return v
		}
		if v := w.firstLine(t, t.Env[n+"_FILE"]); v != "" {
			return v
		}
	}
	return ""
}

func (w Workspace) firstLine(t Target, file string) string {
	line, _, _ := strings.Cut(w.read(t, file), "\n")
	return strings.TrimSpace(line)
}

// argWords are the words of the target's command line, a shell's script read as words too.
func argWords(t Target) []string {
	var out []string
	args := append(append([]string{}, t.Entrypoint...), t.Cmd...)
	for i, a := range args {
		if i > 0 && strings.HasPrefix(args[i-1], "-") && strings.HasSuffix(args[i-1], "c") && strings.ContainsAny(a, " \n\t") {
			out = append(out[:len(out)-1], shellWords(a)...) // the shell's -c is no flag of the server's
		} else {
			out = append(out, a)
		}
	}
	return out
}

// shellWords splits a script at its blanks, quotes and $( ) kept together.
func shellWords(s string) []string {
	var out []string
	var word strings.Builder
	var quote rune
	started, depth := false, 0
	flush := func() {
		if started {
			out = append(out, word.String())
		}
		word.Reset()
		started = false
	}
	var last rune
	for _, r := range s {
		switch {
		case depth == 0 && quote != 0 && r == quote:
			quote = 0
		case depth == 0 && quote == 0 && (r == '"' || r == '\''):
			quote, started = r, true
		case r == '(' && (last == '$' || depth > 0):
			depth++
			word.WriteRune(r)
		case r == ')' && depth > 0:
			depth--
			word.WriteRune(r)
		case depth == 0 && quote == 0 && (unicode.IsSpace(r) || r == ';'):
			flush()
		default:
			started = true
			word.WriteRune(r)
		}
		last = r
	}
	flush()
	return out
}

// flagValue is the value of the first of the flags given (-name value, --name value, --name=value).
func flagValue(words []string, names ...string) string {
	for i, word := range words {
		if !strings.HasPrefix(word, "-") {
			continue
		}
		name, value, has := strings.Cut(strings.TrimLeft(word, "-"), "=")
		if !containsStr(names, name) {
			continue
		}
		if has {
			return value
		}
		if i+1 < len(words) {
			return words[i+1]
		}
	}
	return ""
}

var fileInShell = regexp.MustCompile("^(?:\\$\\(|`)\\s*(?:cat\\s+|<\\s*)[\"']?([^\"'`)\\s]+)[\"']?\\s*[`)]$")

// shellValue is what a word of a command line stands for: a variable of the container, or the
// content of a file ($(cat /run/secrets/x)). "" where it cannot be told.
func (w Workspace) shellValue(t Target, v string) string {
	if m := fileInShell.FindStringSubmatch(v); m != nil {
		return strings.TrimSpace(w.read(t, expand(t, m[1])))
	}
	if v = expand(t, v); strings.HasPrefix(v, "$(") || strings.HasPrefix(v, "`") {
		return ""
	}
	return v
}

// hostNames are the names and addresses peer reaches the target by, on the networks both are on.
func hostNames(t, peer Target) map[string]bool {
	out := map[string]bool{}
	for name, n := range t.Networks {
		if _, on := peer.Networks[name]; !on {
			continue
		}
		names := []string{n.IP}
		if name != "bridge" { // Docker resolves no names there
			names = append(append(names, t.Name, t.Labels["com.docker.compose.service"]), n.Aliases...)
		}
		for _, s := range names {
			if s != "" {
				out[strings.ToLower(s)] = true
			}
		}
	}
	return out
}

// addressHost is the host of an address: host, host:port, scheme://…@host:port/….
func addressHost(v string) string {
	v = strings.TrimSpace(v)
	if _, rest, ok := strings.Cut(v, "://"); ok {
		v = rest
	}
	v = v[strings.LastIndex(v, "@")+1:]
	if i := strings.IndexAny(v, "/?"); i >= 0 {
		v = v[:i]
	}
	if h, _, err := net.SplitHostPort(v); err == nil {
		v = h
	}
	return strings.ToLower(strings.Trim(v, "[]"))
}

// namesHost tells whether a setting's value (an address, or a list of them) is the target's.
func namesHost(hosts map[string]bool, v string) bool {
	for _, part := range addressParts(v) {
		if hosts[addressHost(part)] {
			return true
		}
	}
	return false
}

func addressParts(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) })
}

// hostKey splits a setting named as an address (CACHE_HOST) into its prefix (CACHE_).
func hostKey(k string) (prefix string, ok bool) {
	up := strings.ToUpper(k)
	for _, s := range hostSuffixes {
		if prefix, ok = strings.CutSuffix(up, s); ok {
			return prefix, true
		}
	}
	return "", false
}

// connectsTo tells whether a service's settings give the target's address. A bare name counts only
// where the setting is one for an address: CACHE_STORE=redis names a kind, not a server.
func connectsTo(p Target, hosts map[string]bool) bool {
	for k, v := range p.Env {
		if _, ok := hostKey(k); (ok || strings.Contains(v, ":")) && namesHost(hosts, v) {
			return true
		}
	}
	for _, a := range argWords(p) {
		if _, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(a, "-") {
			a = v
		}
		if strings.Contains(a, ":") && namesHost(hosts, a) {
			return true
		}
	}
	return false
}

// urlLogins are the logins of the addresses in s with one of the schemes and the target's host.
func urlLogins(s string, schemes *regexp.Regexp, hosts map[string]bool) []Credential {
	var out []Credential
	for _, raw := range schemes.FindAllString(s, -1) {
		raw = strings.TrimRight(raw, ",;)]}")
		if !hosts[addressHost(raw)] {
			continue
		}
		_, rest, _ := strings.Cut(raw, "://")
		at := strings.LastIndex(rest, "@")
		if at < 0 {
			continue
		}
		user, pass, both := strings.Cut(rest[:at], ":")
		plain := func(v string) string {
			if d, err := url.PathUnescape(v); err == nil {
				return d
			}
			return v
		}
		if both {
			out = append(out, Credential{User: plain(user), Password: plain(pass)})
		} else {
			out = append(out, Credential{Token: plain(user)})
		}
	}
	return out
}

func envKeys(t Target) []string {
	keys := make([]string, 0, len(t.Env))
	for k := range t.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

var hostSuffixes = []string{"HOSTNAME", "HOST", "SERVERS", "SERVER", "ADDRESS", "ADDR", "ENDPOINT", "URLS", "URL", "URI", "NODES"}

// pairLogins are the logins a service keeps beside the target's address: in settings that share its
// prefix (CACHE_HOST with CACHE_PASSWORD), or under the target's own kind (REDIS_PASSWORD) where the
// service connects to the target and to no other of that kind.
func (w Workspace) pairLogins(t Target, hosts map[string]bool, kinds ...string) []Credential {
	upper := map[string]string{}
	for _, k := range envKeys(t) {
		upper[strings.ToUpper(k)] = k
	}
	value := func(prefix string, names ...string) string {
		for _, n := range names {
			for _, suffix := range []string{"", "_FILE"} {
				real, ok := upper[prefix+n+suffix]
				if !ok {
					continue
				}
				v := t.Env[real]
				if suffix != "" {
					v = w.firstLine(t, v)
				}
				if v != "" && !strings.EqualFold(v, "true") && !strings.EqualFold(v, "false") {
					return v
				}
			}
		}
		return ""
	}
	at := func(prefix string) Credential {
		return Credential{
			User:     value(prefix, "USERNAME", "USER"),
			Password: value(prefix, "PASSWORD", "PASS", "PWD", "AUTH"),
			Token:    value(prefix, "TOKEN"),
			Database: value(prefix, "DATABASE", "DBNAME", "DB", "DATABASE_NAME", "NAME"),
		}
	}
	var out []Credential
	var elsewhere []string
	for _, k := range envKeys(t) {
		prefix, ok := hostKey(k)
		if !ok || t.Env[k] == "" {
			continue
		}
		if !namesHost(hosts, t.Env[k]) {
			elsewhere = append(elsewhere, prefix)
		} else if prefix != "" { // a bare PASSWORD may be anything's
			out = append(out, at(prefix))
		}
	}
	if !connectsTo(t, hosts) {
		return out
	}
	for _, kind := range kinds {
		if !slices.ContainsFunc(elsewhere, func(prefix string) bool { return strings.HasPrefix(prefix, kind) }) {
			out = append(out, at(kind+"_"))
		}
	}
	return out
}

// --- Redis ------------------------------------------------------------------------------------------

var redisURL = regexp.MustCompile(`(?i)\b(?:rediss?|valkeys?|keydb)://[^\s"'<>]+`)

// redisOwnPassword is the password the Redis' command line or environment gives, read from the file
// it names where it is kept in one.
func (w Workspace) redisOwnPassword() string {
	if v := w.shellValue(w.Target, flagValue(redisWords(w.Target), "requirepass")); v != "" {
		return v
	}
	return w.secret(w.Target, "REDIS_PASSWORD", "VALKEY_PASSWORD", "KEYDB_PASSWORD")
}

func redisWords(t Target) []string {
	words := argWords(t)
	for _, k := range []string{"REDIS_ARGS", "REDIS_EXTRA_FLAGS", "VALKEY_EXTRA_FLAGS", "KEYDB_ARGS"} {
		words = append(words, shellWords(t.Env[k])...)
	}
	return words
}

// RedisLogins are the logins the workspace holds for the Redis beside its own password
// (redisOwnPassword), the likeliest first: its configuration's, then its clients'.
func (w Workspace) RedisLogins() []Credential {
	var out []Credential
	add := func(user, password string) {
		if password != "" && !strings.HasPrefix(user, "-") {
			if user == "default" {
				user = ""
			}
			out = append(out, Credential{User: user, Password: password})
		}
	}
	words := redisWords(w.Target)
	for _, word := range words {
		if strings.HasSuffix(word, ".conf") && !strings.HasPrefix(word, "-") {
			w.redisConfig(word, add, 0)
		}
	}
	if f := flagValue(words, "aclfile"); f != "" {
		w.redisConfig(f, add, 0)
	}
	for _, p := range w.Peers {
		hosts := hostNames(w.Target, p)
		for _, c := range peerURLs(p, redisURL, hosts) {
			add(c.User, c.Password)
		}
		for _, k := range envKeys(p) {
			// StackExchange.Redis: host:port,user=…,password=…
			parts := strings.Split(p.Env[k], ",")
			if len(parts) < 2 || !hosts[addressHost(parts[0])] {
				continue
			}
			user, pass := "", ""
			for _, part := range parts[1:] {
				name, v, _ := strings.Cut(part, "=")
				switch strings.ToLower(strings.TrimSpace(name)) {
				case "user":
					user = strings.TrimSpace(v)
				case "password":
					pass = strings.TrimSpace(v)
				}
			}
			add(user, pass)
		}
		for _, c := range w.pairLogins(p, hosts, "REDIS", "VALKEY", "KEYDB") {
			add(c.User, c.Password)
		}
	}
	return limitLogins(out)
}

func peerURLs(t Target, schemes *regexp.Regexp, hosts map[string]bool) []Credential {
	var out []Credential
	for _, k := range envKeys(t) {
		// A list of addresses, each with its own login.
		for _, part := range strings.Split(t.Env[k], ",") {
			out = append(out, urlLogins(part, schemes, hosts)...)
		}
	}
	for _, a := range argWords(t) {
		out = append(out, urlLogins(a, schemes, hosts)...)
	}
	return out
}

// redisConfig reads the logins of a redis.conf or an ACL file.
func (w Workspace) redisConfig(file string, add func(user, password string), depth int) {
	if depth > 4 {
		return
	}
	if !strings.HasPrefix(file, "/") {
		file = "/data/" + file // the images' working folder
	}
	for _, line := range strings.Split(w.read(w.Target, file), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		f := shellWords(line)
		if len(f) < 2 {
			continue
		}
		switch strings.ToLower(f[0]) {
		case "requirepass":
			add("", f[1])
		case "include", "aclfile":
			w.redisConfig(f[1], add, depth+1)
		case "user":
			if containsStr(f, "off") && !containsStr(f, "on") {
				continue
			}
			for _, rule := range f[2:] {
				if pw, ok := strings.CutPrefix(rule, ">"); ok {
					add(f[1], pw)
				}
			}
		}
	}
}

// --- NATS -------------------------------------------------------------------------------------------

var natsURL = regexp.MustCompile(`(?i)\b(?:nats|tls|wss?)://[^\s"'<>]+`)

// NATSLogins are the logins the workspace holds for the NATS server, the likeliest first.
func (w Workspace) NATSLogins() []Credential {
	t := w.Target
	var out []Credential
	add := func(c Credential) {
		switch {
		case c.User != "" && c.Password != "" && !hashedPassword(c.Password):
			out = append(out, Credential{User: c.User, Password: c.Password})
		case c.Token != "" && !hashedPassword(c.Token):
			out = append(out, Credential{Token: c.Token})
		}
	}
	words := argWords(t)
	value := func(names ...string) string { return w.shellValue(t, flagValue(words, names...)) }
	add(Credential{User: value("user"), Password: value("pass")})
	add(Credential{Token: value("auth")})
	add(Credential{User: w.secret(t, "NATS_USERNAME", "NATS_USER"), Password: w.secret(t, "NATS_PASSWORD")})
	add(Credential{Token: w.secret(t, "NATS_TOKEN")})
	if file := expand(t, flagValue(words, "c", "config")); file != "" {
		for _, c := range natsConfigLogins(file, t.Env, func(f string) string { return w.read(t, f) }) {
			add(c)
		}
	}
	system := w.natsTrust().system
	for _, p := range w.Peers {
		hosts := hostNames(t, p)
		for _, c := range peerURLs(p, natsURL, hosts) {
			add(c)
		}
		for _, c := range w.pairLogins(p, hosts, "NATS") {
			add(c)
			add(Credential{Token: c.Token})
		}
		if !connectsTo(p, hosts) {
			continue
		}
		for _, k := range envKeys(p) {
			up := strings.ToUpper(k)
			if v := p.Env[k]; strings.HasSuffix(v, ".creds") && (strings.Contains(up, "NATS") || strings.Contains(up, "CRED")) {
				// The system account sees no application's data, and is for the developer to choose.
				text := w.read(p, v)
				if f, ok := parseCreds(text); strings.Contains(text, "BEGIN NATS USER JWT") && (!ok || f.account != system) {
					out = append(out, Credential{Creds: text})
				}
			}
		}
	}
	return limitLogins(out)
}

// hashedPassword: a server's configuration may hold only a password's hash, no use to a client.
func hashedPassword(s string) bool { return bcryptHash.MatchString(s) }

var bcryptHash = regexp.MustCompile(`^\$2[abxy]\$\d\d\$`)

// --- Kafka ------------------------------------------------------------------------------------------

var (
	jaasFile  = regexp.MustCompile(`java\.security\.auth\.login\.config=["']?([^\s"']+)`)
	scramName = regexp.MustCompile(`(?i)SCRAM-SHA-(?:256|512)`)
	// A setting that gives a Kafka's address, and what its name starts with.
	kafkaAddress = regexp.MustCompile(`^(.*?)(?:BOOTSTRAP|BROKER|KAFKA_?(?:URL|HOST|SERVER|ADDR|ENDPOINT))`)
	// What the name of a Kafka client's user starts with (KAFKA_SASL_USERNAME, KAFKA_USER).
	kafkaUser = regexp.MustCompile(`^(.*(?:SASL.*|KAFKA_|KAFKA_CLIENT_))(?:USERNAME|USER)$`)
)

// anySCRAM is the mechanism of a SCRAM login whose settings do not say which of the two.
const anySCRAM = "SCRAM"

// jaasLogins reads the logins of a JAAS configuration (a file's sections, or a client's one line).
func jaasLogins(cfg, mechanism string) []Credential {
	cfg = strings.ReplaceAll(cfg, `\"`, `"`)
	var out []Credential
	for _, part := range strings.Split(cfg, ";") {
		mech := mechanism
		if strings.Contains(part, "PlainLoginModule") {
			mech = "PLAIN"
		} else if !strings.Contains(part, "ScramLoginModule") {
			continue
		} else if !strings.HasPrefix(mech, "SCRAM-") {
			mech = anySCRAM
		}
		user, pass := jaasUser.FindStringSubmatch(part), jaasPass.FindStringSubmatch(part)
		if user != nil && pass != nil {
			out = append(out, Credential{User: user[1], Password: pass[1], Mechanism: mech})
		}
		for _, m := range jaasUsers.FindAllStringSubmatch(part, -1) {
			out = append(out, Credential{User: m[1], Password: m[2], Mechanism: mech})
		}
	}
	return out
}

// kafkaSettings tells which of a service's settings are of its connection to the target: all of them,
// or, where it connects to another Kafka too (a UI of several clusters, a mirror), those named like
// the target's address (KAFKA_CLUSTERS_0_…).
func kafkaSettings(p Target, hosts map[string]bool) func(key string) bool {
	var ours, others []string
	for k, v := range p.Env {
		m := kafkaAddress.FindStringSubmatch(strings.ToUpper(k))
		if m == nil || !strings.Contains(v, ":") {
			continue
		}
		if namesHost(hosts, v) {
			ours = append(ours, m[1])
		} else {
			others = append(others, m[1])
		}
	}
	longest := func(prefixes []string, k string) int {
		n := 0
		for _, p := range prefixes {
			if strings.HasPrefix(k, p) {
				n = max(n, len(p))
			}
		}
		return n
	}
	return func(k string) bool {
		k = strings.ToUpper(k)
		return !strings.Contains(k, "REGISTRY") && (len(others) == 0 || longest(ours, k) > longest(others, k))
	}
}

// KafkaLogins are the SASL logins the workspace holds for the broker beside its own settings
// (kafkaSASLLogin reads those): its JAAS file, then its clients' settings. Tried are the logins it
// was given already. No mechanism is the first the listener offers.
func (w Workspace) KafkaLogins(offered []string, tried ...Credential) []Credential {
	var out []Credential
	for _, k := range envKeys(w.Target) {
		if m := jaasFile.FindStringSubmatch(w.Target.Env[k]); m != nil {
			out = append(out, jaasLogins(w.read(w.Target, m[1]), "")...)
		}
	}
	for _, p := range w.Peers {
		hosts := hostNames(w.Target, p)
		if !connectsTo(p, hosts) {
			continue
		}
		ours := kafkaSettings(p, hosts)
		var keys []string
		mechanism := ""
		for _, k := range envKeys(p) {
			if !ours(k) {
				continue
			}
			keys = append(keys, k)
			if strings.Contains(strings.ToUpper(k), "MECHANISM") {
				if m := scramName.FindString(p.Env[k]); m != "" {
					mechanism = strings.ToUpper(m)
				} else if mechanism == "" && strings.EqualFold(strings.TrimSpace(p.Env[k]), "PLAIN") {
					mechanism = "PLAIN"
				}
			}
		}
		for _, k := range keys {
			out = append(out, jaasLogins(p.Env[k], mechanism)...)
			if m := jaasFile.FindStringSubmatch(p.Env[k]); m != nil {
				out = append(out, jaasLogins(w.read(p, m[1]), mechanism)...)
			}
		}
		for _, k := range keys {
			m := kafkaUser.FindStringSubmatch(strings.ToUpper(k))
			if m == nil || p.Env[k] == "" {
				continue
			}
			for _, pk := range keys {
				rest, ok := strings.CutPrefix(strings.ToUpper(pk), m[1])
				password := ""
				switch {
				case !ok:
				case rest == "PASSWORD", rest == "PASS":
					password = p.Env[pk]
				case rest == "PASSWORD_FILE":
					password = w.firstLine(p, p.Env[pk])
				}
				if password != "" {
					out = append(out, Credential{User: p.Env[k], Password: password, Mechanism: mechanism})
				}
			}
		}
	}
	var usable []Credential
	for _, c := range out {
		if c.Mechanism == anySCRAM {
			c.Mechanism = "SCRAM-SHA-512"
			if containsStr(offered, "SCRAM-SHA-256") && !containsStr(offered, c.Mechanism) {
				c.Mechanism = "SCRAM-SHA-256"
			}
		}
		if len(offered) == 0 || c.Mechanism == "" || containsStr(offered, c.Mechanism) {
			usable = append(usable, c)
		}
	}
	return limitLogins(usable, tried...)
}
