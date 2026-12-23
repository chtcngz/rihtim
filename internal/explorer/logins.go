package explorer

import (
	"context"
	"net"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/chtcngz/rihtim/internal/docker"
)

// The login of a Redis, a NATS or a Kafka, looked for where the workspace already says it: the
// service's own command line, environment and configuration file, then the other services of its
// workspace, which connect to it. What is found is tried in that order; the developer is asked only
// where none of it works. A login found here stays in the backend.

// Credential is a login found in the workspace. The zero value is none: an anonymous connection.
type Credential struct {
	User      string
	Password  string
	Token     string // NATS
	Creds     string // NATS: the content of a .creds file
	Mechanism string // Kafka
}

// String keeps the login out of logs and messages.
func (Credential) String() string { return "[login]" }

// GoString does the same for %#v.
func (Credential) GoString() string { return "[login]" }

// maxLogins bounds what is tried on one service.
const maxLogins = 12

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
}

func readContainerFile(ctx context.Context, id, file string) string {
	f, err := docker.ReadFile(ctx, id, file, 256<<10)
	if err != nil {
		return ""
	}
	return f.Content
}

// LoadWorkspace reads what is around a service: the containers of its compose project, else those of
// its own networks. An engine that does not answer leaves the service alone.
func LoadWorkspace(ctx context.Context, eng containerSource, t Target) Workspace {
	w := Workspace{Target: t, Read: func(id, file string) string { return readContainerFile(ctx, id, file) }}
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
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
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
		if f := t.Env[n+"_FILE"]; f != "" {
			if line, _, _ := strings.Cut(w.read(t, f), "\n"); strings.TrimSpace(line) != "" {
				return strings.TrimSpace(line)
			}
		}
	}
	return ""
}

func uniqueLogins(list []Credential) []Credential {
	var out []Credential
	seen := map[Credential]bool{{}: true}
	for _, c := range list {
		if !seen[c] && len(out) < maxLogins {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// argWords are the words of the target's command line, a shell's script read as words too.
func argWords(t Target) []string {
	var out []string
	args := append(append([]string{}, t.Entrypoint...), t.Cmd...)
	for i, a := range args {
		if i > 0 && strings.HasPrefix(args[i-1], "-") && strings.HasSuffix(args[i-1], "c") && strings.ContainsAny(a, " \n\t") {
			out = append(out, shellWords(a)...)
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

// hostNames are the names and addresses the workspace's services reach the target by.
func hostNames(t Target) map[string]bool {
	out := map[string]bool{}
	add := func(s string) {
		if s != "" {
			out[strings.ToLower(s)] = true
		}
	}
	add(t.Name)
	add(t.Labels["com.docker.compose.service"])
	for _, n := range t.Networks {
		add(n.IP)
		for _, a := range n.Aliases {
			add(a)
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
	for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
		if hosts[addressHost(part)] {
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

// pairLogins are the logins a service keeps beside the target's address, in settings that share
// its prefix (CACHE_HOST with CACHE_PASSWORD), or, where no address is given, under the service's
// own kind (REDIS_PASSWORD).
func (w Workspace) pairLogins(t Target, hosts map[string]bool, kinds ...string) []Credential {
	upper := map[string]string{}
	for _, k := range envKeys(t) {
		upper[strings.ToUpper(k)] = k
	}
	value := func(prefix string, names ...string) string {
		for _, n := range names {
			for _, k := range []string{prefix + n, prefix + n + "_FILE"} {
				if real, ok := upper[k]; ok {
					if v := w.secret(t, strings.TrimSuffix(strings.TrimSuffix(real, "_FILE"), "_file")); v != "" {
						return v
					}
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
		}
	}
	var out []Credential
	elsewhere := map[string]bool{}
	for _, k := range envKeys(t) {
		up := strings.ToUpper(k)
		for _, s := range hostSuffixes {
			prefix, ok := strings.CutSuffix(up, s)
			if !ok {
				continue
			}
			if namesHost(hosts, t.Env[k]) {
				out = append(out, at(prefix))
			} else if t.Env[k] != "" {
				elsewhere[prefix] = true
			}
			break
		}
	}
	for _, kind := range kinds {
		if !elsewhere[kind+"_"] {
			out = append(out, at(kind+"_"))
		}
	}
	return out
}

// --- Redis ------------------------------------------------------------------------------------------

var redisURL = regexp.MustCompile(`(?i)\b(?:rediss?|valkeys?|keydb)://[^\s"'<>]+`)

// RedisLogins are the logins the workspace holds for the Redis, the likeliest first.
func (w Workspace) RedisLogins() []Credential {
	t := w.Target
	var out []Credential
	add := func(user, password string) {
		if password != "" {
			if user == "default" {
				user = ""
			}
			out = append(out, Credential{User: user, Password: password})
		}
	}
	words := argWords(t)
	for _, k := range []string{"REDIS_ARGS", "REDIS_EXTRA_FLAGS", "VALKEY_EXTRA_FLAGS", "KEYDB_ARGS"} {
		words = append(words, shellWords(t.Env[k])...)
	}
	add("", w.shellValue(t, flagValue(words, "requirepass")))
	add("", w.secret(t, "REDIS_PASSWORD", "VALKEY_PASSWORD", "KEYDB_PASSWORD"))
	for _, word := range words {
		if strings.HasSuffix(word, ".conf") && !strings.HasPrefix(word, "-") {
			if !strings.HasPrefix(word, "/") {
				word = "/data/" + word
			}
			w.redisConfig(word, add, 0)
		}
	}
	if f := flagValue(words, "aclfile"); f != "" {
		w.redisConfig(f, add, 0)
	}
	hosts := hostNames(t)
	for _, p := range w.Peers {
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
			if c.User != "" {
				// The name is often another setting's (the application's own user).
				add("", c.Password)
			}
		}
	}
	return uniqueLogins(out)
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
			next := f[1]
			if !strings.HasPrefix(next, "/") {
				next = "/data/" + next
			}
			w.redisConfig(next, add, depth+1)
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
	hosts := hostNames(t)
	for _, p := range w.Peers {
		for _, c := range peerURLs(p, natsURL, hosts) {
			add(c)
		}
		for _, c := range w.pairLogins(p, hosts, "NATS") {
			add(c)
			add(Credential{Token: c.Token})
		}
		for _, k := range envKeys(p) {
			up := strings.ToUpper(k)
			if v := p.Env[k]; strings.HasSuffix(v, ".creds") && (strings.Contains(up, "NATS") || strings.Contains(up, "CRED")) {
				if text := w.read(p, v); strings.Contains(text, "BEGIN NATS USER JWT") {
					out = append(out, Credential{Creds: text})
				}
			}
		}
	}
	return uniqueLogins(out)
}

// hashedPassword: a server's configuration may hold only a password's hash, no use to a client.
func hashedPassword(s string) bool { return bcryptHash.MatchString(s) }

var bcryptHash = regexp.MustCompile(`^\$2[abxy]\$\d\d\$`)

// --- Kafka ------------------------------------------------------------------------------------------

var (
	jaasFile  = regexp.MustCompile(`java\.security\.auth\.login\.config=["']?([^\s"']+)`)
	scramName = regexp.MustCompile(`(?i)SCRAM-SHA-(?:256|512)`)
)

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
		} else if mech == "PLAIN" {
			mech = ""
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

// KafkaLogins are the SASL logins the workspace holds for the broker beside its own settings
// (kafkaSASLLogin reads those): its JAAS file, then its clients' settings. No mechanism is the
// first the listener offers.
func (w Workspace) KafkaLogins() []Credential {
	t := w.Target
	var out []Credential
	for _, k := range envKeys(t) {
		if m := jaasFile.FindStringSubmatch(t.Env[k]); m != nil {
			out = append(out, jaasLogins(w.read(t, m[1]), "")...)
		}
	}
	hosts := hostNames(t)
	for _, p := range w.Peers {
		uses := false
		for _, k := range envKeys(p) {
			uses = uses || namesHost(hosts, p.Env[k])
		}
		for _, a := range argWords(p) {
			uses = uses || namesHost(hosts, a)
		}
		if !uses {
			continue
		}
		mechanism := ""
		for _, k := range envKeys(p) {
			if up := strings.ToUpper(k); strings.Contains(up, "MECHANISM") {
				if m := scramName.FindString(p.Env[k]); m != "" {
					mechanism = strings.ToUpper(m)
				} else if mechanism == "" && strings.EqualFold(strings.TrimSpace(p.Env[k]), "PLAIN") {
					mechanism = "PLAIN"
				}
			}
		}
		for _, k := range envKeys(p) {
			out = append(out, jaasLogins(p.Env[k], mechanism)...)
			if m := jaasFile.FindStringSubmatch(p.Env[k]); m != nil {
				out = append(out, jaasLogins(w.read(p, m[1]), mechanism)...)
			}
		}
		for _, k := range envKeys(p) {
			up := strings.ToUpper(k)
			if !strings.Contains(up, "SASL") && !strings.Contains(up, "KAFKA") {
				continue
			}
			for _, name := range []string{"USERNAME", "USER"} {
				prefix, ok := strings.CutSuffix(up, name)
				if !ok {
					continue
				}
				for _, c := range w.pairLogins(p, nil, strings.TrimSuffix(prefix, "_")) {
					if c.User != "" && c.Password != "" {
						out = append(out, Credential{User: c.User, Password: c.Password, Mechanism: mechanism})
					}
				}
			}
		}
	}
	return uniqueLogins(out)
}
