package explorer

import (
	"path"
	"sort"
	"strings"
	"unicode"
)

// A NATS server's configuration, read only for its logins: maps, lists, quoted and bare values,
// $variables (the file's, then the container's environment) and included files. It is the file as
// the container sees it: nothing is read from this computer.

type natsConf struct {
	s     string
	i     int
	dir   string
	env   map[string]string
	read  func(string) string
	depth int
	scope []map[string]any
}

func (p *natsConf) blank(newlines bool) {
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '#' || strings.HasPrefix(p.s[p.i:], "//") {
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
			continue
		}
		if c == '\n' && !newlines || !unicode.IsSpace(rune(c)) && (!newlines || c != ',' && c != ';') {
			return
		}
		p.i++
	}
}

func (p *natsConf) quoted() (string, bool) {
	if p.i >= len(p.s) || p.s[p.i] != '"' && p.s[p.i] != '\'' {
		return "", false
	}
	q := p.s[p.i]
	var b strings.Builder
	for p.i++; p.i < len(p.s); p.i++ {
		c := p.s[p.i]
		if c == q {
			p.i++
			break
		}
		if q == '"' && c == '\\' && p.i+1 < len(p.s) {
			p.i++
			switch c = p.s[p.i]; c {
			case 'n':
				c = '\n'
			case 't':
				c = '\t'
			}
		}
		b.WriteByte(c)
	}
	return b.String(), true
}

func (p *natsConf) bare(stop string) string {
	from := p.i
	for p.i < len(p.s) && !unicode.IsSpace(rune(p.s[p.i])) && !strings.ContainsRune(stop, rune(p.s[p.i])) {
		p.i++
	}
	return p.s[from:p.i]
}

func (p *natsConf) value(depth int) any {
	p.blank(false)
	if s, ok := p.quoted(); ok {
		return s
	}
	if p.i >= len(p.s) || depth > 32 {
		p.i = len(p.s)
		return ""
	}
	switch p.s[p.i] {
	case '{':
		p.i++
		return p.fields(map[string]any{}, true, depth+1)
	case '[':
		p.i++
		var list []any
		for {
			p.blank(true)
			if p.i >= len(p.s) {
				return list
			}
			if p.s[p.i] == ']' {
				p.i++
				return list
			}
			from := p.i
			list = append(list, p.value(depth+1))
			if p.i == from {
				p.i++ // nothing this reads: leave it out
			}
		}
	}
	v := p.bare(",;]}")
	if name, ok := strings.CutPrefix(v, "$"); ok && !hashedPassword(v) {
		for i := len(p.scope) - 1; i >= 0; i-- {
			if found, ok := p.scope[i][name]; ok {
				return found
			}
		}
		if found, ok := p.env[name]; ok {
			return strings.Trim(found, `"'`)
		}
		return ""
	}
	return v
}

// fields reads keys and values into m, up to the end of the map (closed) or of the file.
func (p *natsConf) fields(m map[string]any, closed bool, depth int) map[string]any {
	p.scope = append(p.scope, m)
	defer func() { p.scope = p.scope[:len(p.scope)-1] }()
	for {
		p.blank(true)
		if p.i >= len(p.s) {
			return m
		}
		if p.s[p.i] == '}' {
			p.i++
			if closed {
				return m
			}
			continue
		}
		from := p.i
		key, ok := p.quoted()
		if !ok {
			key = p.bare("=:{[,;}")
		}
		p.blank(false)
		if key == "include" && p.i < len(p.s) && p.s[p.i] != '=' && p.s[p.i] != ':' {
			if name, ok := p.value(depth).(string); ok {
				p.include(name, m, depth)
			}
			continue
		}
		if p.i < len(p.s) && (p.s[p.i] == '=' || p.s[p.i] == ':') {
			p.i++
		}
		if v := p.value(depth); key != "" {
			m[key] = v
		}
		if p.i == from {
			p.i++
		}
	}
}

func (p *natsConf) include(name string, m map[string]any, depth int) {
	if name == "" || p.depth > 4 {
		return
	}
	if !strings.HasPrefix(name, "/") {
		name = path.Join(p.dir, name)
	}
	in := &natsConf{s: p.read(name), dir: path.Dir(name), env: p.env, read: p.read, depth: p.depth + 1, scope: p.scope}
	in.fields(m, false, depth+1)
}

func natsText(m map[string]any, names ...string) string {
	for _, n := range names {
		for k, v := range m {
			if s, ok := v.(string); ok && s != "" && strings.EqualFold(k, n) {
				return s
			}
		}
	}
	return ""
}

// natsConfigLogins are the logins of a server's configuration file: its own users, then those of
// its accounts, the system account's last (it sees no application's data). A user with narrowed
// permissions comes after the others.
func natsConfigLogins(file string, env map[string]string, read func(string) string) []Credential {
	file = path.Join("/", file)
	p := &natsConf{s: read(file), dir: path.Dir(file), env: env, read: read}
	conf := p.fields(map[string]any{}, false, 0)
	var full, narrow []Credential
	users := func(v any) {
		list, _ := v.([]any)
		for _, u := range list {
			if m, ok := u.(map[string]any); ok {
				c := Credential{User: natsText(m, "user", "username"), Password: natsText(m, "password", "pass")}
				if m["permissions"] != nil || m["permission"] != nil {
					narrow = append(narrow, c)
				} else {
					full = append(full, c)
				}
			}
		}
	}
	if auth, ok := conf["authorization"].(map[string]any); ok {
		full = append(full, Credential{User: natsText(auth, "user", "username"), Password: natsText(auth, "password", "pass")},
			Credential{Token: natsText(auth, "token")})
		users(auth["users"])
	}
	accounts, _ := conf["accounts"].(map[string]any)
	system := natsText(conf, "system_account", "system")
	if system == "" {
		system = "$SYS"
	}
	names := make([]string, 0, len(accounts))
	for name := range accounts {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == system) != (names[j] == system) {
			return names[j] == system
		}
		return names[i] < names[j]
	})
	var last []Credential
	for _, name := range names {
		if account, ok := accounts[name].(map[string]any); ok {
			if name == system {
				keep, kept := full, narrow
				full, narrow = nil, nil
				users(account["users"])
				last = append(full, narrow...)
				full, narrow = keep, kept
			} else {
				users(account["users"])
			}
		}
	}
	return append(append(full, narrow...), last...)
}
