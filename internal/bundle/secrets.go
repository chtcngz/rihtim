package bundle

import (
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// What of a file is a password, a key or a token: by the name it is written under, by its own form
// (a private key, a GitHub token, the password in an address), or, not certain, by looking random.

// hit is a piece of a text that is taken out, or that the person is asked about.
type hit struct {
	start, end int
	// What it is called: the variable, the option.
	name string
	// The value as its program gets it: the same password written in two ways is one.
	value string
	// Why the person is asked (whyName, whyRandom, whyCode); "" when it is certain.
	unsure string
	// In a comment: nothing reads it, so nobody has to fill it in again.
	comment bool
}

// Kinds of text, by how a value is written in them.
const (
	kindEnv     = "env"     // KEY=value
	kindProps   = "props"   // key=value, key: value, [section]
	kindConf    = "conf"    // props, and "key value"
	kindCompose = "compose" // YAML with ${VAR} and $$
	kindYAML    = "yaml"
	kindJSON    = "json"
	kindXML     = "xml"
	kindShell   = "shell"
	kindSQL     = "sql"
	kindText    = "text"
)

var kindOfExt = map[string]string{
	".env": kindEnv, ".properties": kindProps, ".ini": kindProps, ".cfg": kindProps, ".toml": kindProps, ".cnf": kindProps,
	".tfvars": kindProps, ".conf": kindConf, ".acl": kindConf, ".yml": kindYAML, ".yaml": kindYAML, ".json": kindJSON, ".jsonc": kindJSON,
	".xml": kindXML, ".config": kindXML, ".sh": kindShell, ".bash": kindShell, ".ps1": kindShell, ".cmd": kindShell, ".bat": kindShell,
	".sql": kindSQL, ".http": kindText,
}

// kindOf tells how values are written in a file, by its name.
func kindOf(rel string) string {
	base := strings.ToLower(path.Base(rel))
	switch {
	case isEnvName(base):
		return kindEnv
	case base == ".npmrc" || base == ".yarnrc" || base == ".pypirc" || base == "credentials" || base == "pip.conf":
		return kindProps
	case base == "package-lock.json" || strings.HasSuffix(base, ".lock"):
		return kindText
	case strings.HasPrefix(base, "dockerfile") || strings.HasSuffix(base, ".dockerfile") || base == "makefile":
		return kindShell
	}
	if k, ok := kindOfExt[path.Ext(base)]; ok {
		return k
	}
	return kindText
}

// isEnvName tells an env file by its name: .env, .env.local, api.env, envs/db.env.example.
func isEnvName(base string) bool {
	base = strings.ToLower(base)
	return base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".env") || strings.Contains(base, ".env.") || base == ".envrc"
}

// isExample tells a file made to be shared, where a value may be a word that says "yours here".
func isExample(rel string) bool {
	base := strings.ToLower(path.Base(rel))
	for _, w := range []string{"example", "sample", "template", ".dist", "ornek"} {
		if strings.Contains(base, w) {
			return true
		}
	}
	return false
}

// --- names -------------------------------------------------------------------------------------------

var foldTurkish = strings.NewReplacer("ı", "i", "İ", "i", "ş", "s", "Ş", "s", "ğ", "g", "Ğ", "g", "ü", "u", "Ü", "u", "ö", "o", "Ö", "o", "ç", "c", "Ç", "c")

// wordsOf splits a name into its words, in small Latin letters: dbPassword, DB_ŞİFRE, db.sifre.
func wordsOf(name string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			out = append(out, foldTurkish.Replace(strings.ToLower(foldTurkish.Replace(b.String()))))
			b.Reset()
		}
	}
	lower := false
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			lower = false
			continue
		}
		if unicode.IsUpper(r) && lower {
			flush()
		}
		lower = unicode.IsLower(r) || unicode.IsDigit(r)
		b.WriteRune(r)
	}
	flush()
	return out
}

var secretTerms = []string{"password", "passwd", "passphrase", "passcode", "sifre", "parola", "secret", "gizli", "token", "jeton", "credential",
	"apikey", "accesskey", "privatekey", "encryptionkey", "signingkey", "masterkey", "accountkey", "sharedkey", "apianahtar", "ozelanahtar"}

// A name that ends in one of these is about a secret and holds none: TOKEN_TTL, PASSWORD_FILE.
var aboutSecret = wordSet(`file files path dir folder name url uri endpoint issuer ttl expiry expiration expires expire timeout length size
	count limit enabled enable required policy type algorithm alg header prefix suffix interval seconds minutes hours days lifetime validity alias
	version mode location serializer deserializer separator class provider stdin field param parameter label placeholder hint title message
	description dosyasi dosya yolu yol suresi sure adi tipi`)

// Keys that are no secret: PRIMARY_KEY, parse.key, PUBLIC_KEY.
var plainKey = wordSet(`primary foreign partition sort routing cache parse message record group public object map foreign index unique config settings
	environment translation i18n hot shortcut property host known row column print`)

func wordSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(s) {
		set[w] = true
	}
	return set
}

// secretName tells whether a value under this name is a secret; maybe: only if the value looks it.
func secretName(name string) (yes, maybe bool) {
	words := wordsOf(name)
	if len(words) == 0 {
		return false, false
	}
	last := strings.TrimRight(words[len(words)-1], "0123456789")
	if last == "" && len(words) > 1 {
		words = words[:len(words)-1]
		last = words[len(words)-1]
	}
	if aboutSecret[last] {
		return false, false
	}
	joined := strings.Join(words, "")
	for _, t := range secretTerms {
		if strings.Contains(joined, t) {
			return true, false
		}
	}
	for _, w := range words {
		w = strings.TrimRight(w, "0123456789")
		switch w {
		case "pass", "pwd", "pw", "psw", "pswd":
			return true, false
		case "bypass", "compass":
			continue
		}
		if strings.HasSuffix(w, "pass") || strings.HasSuffix(w, "pwd") {
			return true, false
		}
	}
	if (last == "key" || last == "anahtar" || last == "anahtari") && len(words) > 1 && !plainKey[words[len(words)-2]] {
		return true, false
	}
	if last == "auth" || last == "key" || last == "salt" || last == "dsn" || last == "pin" {
		return false, true
	}
	return false, false
}

// --- values ------------------------------------------------------------------------------------------

// fillPrefix starts the word a bundle has in a secret's place.
const fillPrefix = "FILL_IN_"

var (
	fillWord   = regexp.MustCompile(`^FILL_IN_[A-Z0-9_]+$`)
	pureRef    = regexp.MustCompile(`^(\$?\$\{[\w.]+\}|\$?\$[A-Z_][A-Z0-9_]*|\$\(.*\)|\{\{.*\}\}|%[A-Za-z_]\w*%|\$?\$\d)$`)
	refDefault = regexp.MustCompile(`\$\{([\w.]+)(?::-|-|:=|:)([^{}]*)\}`)
	anyRef     = regexp.MustCompile(`\$\{[^{}]*\}`)
	pathValue  = regexp.MustCompile(`^(\.{1,2}/|~/|file:|classpath:|/(run|etc|var|opt|usr|home|app|certs?|secrets?|mnt|data|tmp|root|config|conf|work|workspace|srv)(/|$)|[A-Za-z]:\\)`)
	yoursHere  = regexp.MustCompile(`(?i)^(change.?me.*|change.?it|your[-_ ].*|<.*>|x{3,}|\*{3,}|\.{3}|todo|example|secret|password|pass|passwd|pwd|user|token|sifre|parola|degistir.*|replace.*|dummy|placeholder)$`)
	numberOnly = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// noValue tells a value that keeps nothing: empty, a switch, a reference, a file's path.
func noValue(v string) bool {
	switch strings.ToLower(v) {
	case "", "true", "false", "yes", "no", "on", "off", "none", "null", "nil", "~", "undefined", "basic", "md5", "scram-sha-256", "trust", "plain", "required", "optional", "disabled", "enabled":
		return true
	}
	return pureRef.MatchString(v) || pathValue.MatchString(v)
}

// random tells a value that looks made by a machine: long, letters and digits, no word or address.
func random(v string) bool {
	if len(v) < 20 || len(v) > 512 || strings.ContainsAny(v, " \t:,;<>(){}[]|@$") || strings.HasPrefix(v, "/") || strings.HasPrefix(v, ".") {
		return false
	}
	if uuidValue.MatchString(v) || strings.Count(v, ".") > 0 || strings.Count(v, "/") > 2 {
		return false
	}
	digits, letters := 0, 0
	freq := map[rune]float64{}
	for _, r := range v {
		freq[r]++
		if unicode.IsDigit(r) {
			digits++
		} else if unicode.IsLetter(r) {
			letters++
		}
	}
	if digits < 2 || letters < 4 {
		return false
	}
	h := 0.0
	n := float64(len(v))
	for _, c := range freq {
		h -= c / n * math.Log2(c/n)
	}
	return h >= 3.2
}

var (
	uuidValue = regexp.MustCompile(`^[0-9a-fA-F]{8}-([0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}$`)
	// Names whose random-looking values are no secrets.
	plainRandom = wordSet(`id version tag digest commit sha hash image ref revision checksum integrity build uid guid etag`)
)

// scanValue finds the secrets in a value as it is written in its file. sure: the file is one that
// sets the workspace up, so a secret's name is enough.
func scanValue(name, raw string, sure bool) []hit {
	if noValue(raw) {
		return nil
	}
	whole := func(why string) []hit {
		return []hit{{start: 0, end: len(raw), name: name, value: raw, unsure: why}}
	}
	if fillWord.MatchString(raw) {
		return whole("")
	}
	yes, maybe := secretName(name)
	if yes && !strings.ContainsAny(raw, "0123456789") {
		// S3's access key is a user's name; one that is a plain word is the same as the server's.
		if n := strings.Join(wordsOf(name), ""); strings.Contains(n, "accesskey") && !strings.Contains(n, "secret") && !strings.Contains(n, "shared") {
			yes = false
		}
	}
	var hits []hit
	// ${DB_PASSWORD:-hunter2}: the default is the secret.
	for _, m := range refDefault.FindAllStringSubmatchIndex(raw, -1) {
		inner := raw[m[2]:m[3]]
		if w := lastWord(inner); w == "user" || w == "username" {
			continue // S3_ACCESS_KEY: ${MINIO_ROOT_USER:-minioadmin}: a user's name
		}
		if innerYes, _ := secretName(inner); (innerYes || yes && m[0] == 0 && m[1] == len(raw)) && !noValue(raw[m[4]:m[5]]) {
			hits = append(hits, hit{start: m[4], end: m[5], name: inner, value: raw[m[4]:m[5]], unsure: unsureUnless(sure)})
		}
	}
	hits = append(hits, scanText(raw, name, sure)...)
	if len(hits) > 0 && !(yes && !anyRef.MatchString(raw) && !strings.Contains(raw, "://") && !strings.Contains(raw, "=")) {
		return hits
	}
	switch {
	case yes && strings.Contains(raw, "://"):
		return hits // an address: its password, if it has one, was looked for
	case yes && anyRef.MatchString(raw):
		if rest := anyRef.ReplaceAllString(raw, ""); len(strings.Trim(rest, " -_:/.")) >= 8 && !strings.HasPrefix(strings.ToLower(raw), "bearer ") {
			return whole(whyName)
		}
		return hits
	case yes && numberOnly.MatchString(raw) && strings.Contains(strings.Join(wordsOf(name), ""), "token"):
		return hits // MAX_TOKENS=4096
	case yes && !sure:
		if prose(raw) {
			return hits
		}
		return whole(whyName)
	case yes:
		return whole("")
	case maybe && (random(raw) || strings.Contains(raw, "/") && strings.EqualFold(lastWord(name), "auth")):
		return whole(whyRandom)
	case sure && random(raw) && !plainRandom[lastWord(name)]:
		return whole(whyRandom)
	}
	return hits
}

func lastWord(name string) string {
	if w := wordsOf(name); len(w) > 0 {
		return w[len(w)-1]
	}
	return ""
}

func unsureUnless(sure bool) string {
	if sure {
		return ""
	}
	return whyName
}

// prose tells a text for people under a secret's name, as a translation file has: "password": "Şifre".
func prose(v string) bool {
	if strings.ContainsAny(v, " \t") {
		return true
	}
	letters := true
	for _, r := range v {
		letters = letters && unicode.IsLetter(r)
	}
	if !letters {
		return false
	}
	first := []rune(v)[0]
	return unicode.IsUpper(first) || first > 127
}

// form is a secret known by its own form: group 1, or the whole match. has: a text without it needs
// no look.
type form struct {
	has  []string
	re   *regexp.Regexp
	name string
}

var forms = []form{
	{[]string{"PRIVATE KEY"}, regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----(?s:.*?)(?:-----END [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----|\z)`), "PRIVATE_KEY"},
	{[]string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}, regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`), "GITHUB_TOKEN"},
	{[]string{"glpat-"}, regexp.MustCompile(`\bglpat-[\w-]{16,}`), "GITLAB_TOKEN"},
	{[]string{"AKIA", "ASIA"}, regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), "AWS_ACCESS_KEY_ID"},
	{[]string{"xox"}, regexp.MustCompile(`\bxox[abeoprs]-[\w-]{10,}`), "SLACK_TOKEN"},
	{[]string{"hooks.slack.com"}, regexp.MustCompile(`hooks\.slack\.com/services/([\w/]{20,})`), "SLACK_WEBHOOK"},
	{[]string{"sk-", "sk_live_", "rk_live_"}, regexp.MustCompile(`\b(?:sk-(?:ant-|proj-)?[A-Za-z0-9_-]{20,}|[sr]k_live_[A-Za-z0-9]{16,})`), "API_KEY"},
	{[]string{"AIza"}, regexp.MustCompile(`\bAIza[\w-]{35}`), "GOOGLE_API_KEY"},
	{[]string{"npm_"}, regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}`), "NPM_TOKEN"},
	{[]string{"dckr_pat_"}, regexp.MustCompile(`\bdckr_pat_[\w-]{20,}`), "DOCKER_TOKEN"},
	{[]string{"hf_"}, regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}`), "HF_TOKEN"},
	{[]string{"AGE-SECRET-KEY-"}, regexp.MustCompile(`AGE-SECRET-KEY-[0-9A-Z]{20,}`), "AGE_SECRET_KEY"},
	{[]string{"eyJ"}, regexp.MustCompile(`\beyJ[\w-]{8,}\.eyJ[\w-]{8,}\.[\w-]{8,}`), "TOKEN"},
	{[]string{"earer "}, regexp.MustCompile(`\b[Bb]earer +([A-Za-z0-9._~+/-]{16,}=*)`), "BEARER_TOKEN"},
	{[]string{"asic "}, regexp.MustCompile(`\bBasic +([A-Za-z0-9+/]{12,}=*)`), "BASIC_AUTH"},
	{[]string{"$apr1$", "$2a$", "$2b$", "$2y$", "$5$", "$6$", "$1$", "$$"}, regexp.MustCompile(`:(\$\$?(?:apr1|2[aby]|1|5|6)\$\$?[^\s,"'|]{8,})`), "PASSWORD_HASH"},
	{[]string{"{SHA}"}, regexp.MustCompile(`:(\{SHA\}[A-Za-z0-9+/=]{20,})`), "PASSWORD_HASH"},
}

var (
	addressToken = regexp.MustCompile(`://([A-Za-z0-9_-]{20,})@`)
	assignment   = regexp.MustCompile(`([\pL_][\pL\pN_.-]*)\s*=\s*(?:\\?"([^"\\]*)\\?"|'([^']*)'|(\$\{[^}]*\}|[^\s&;,"'|)\]}\\]+))`)
	option       = regexp.MustCompile(`(?:^|[\s"'])--?([A-Za-z][\w-]*)[ \t]+(?:"([^"]*)"|'([^']*)'|(\$\{[^}]*\}|[^\s"'-][^\s"';|&]*))`)
	redisAuth    = regexp.MustCompile(`\bredis-cli\b[^\n|;&]*?\s-a\s+["']?([^\s"']+)`)
	mysqlAuth    = regexp.MustCompile(`\b(?:mysql|mysqladmin|mysqldump|mariadb[\w-]*)\b[^\n|;&]*?\s-p([^\s"']+)`)
	curlAuth     = regexp.MustCompile(`\bcurl\b[^\n|;]*?\s(?:-u|--user)\s+["']?[^\s:"']+:([^\s"']+)`)
	sqlPassword  = regexp.MustCompile(`(?i)\b(?:PASSWORD|IDENTIFIED\s+BY)\s+'((?:[^']|'')+)'`)
)

func hasAny(text string, any []string) bool {
	for _, s := range any {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// addressPasswords are the places after the user's name in the addresses of a text: scheme://user:
func addressPasswords(text string) []int {
	var out []int
	for at := 0; ; {
		i := strings.Index(text[at:], "://")
		if i < 0 {
			return out
		}
		start := at + i
		at = start + 3
		if start == 0 || !wordByte(text[start-1]) {
			continue
		}
		if end := strings.IndexAny(text[at:], " \t\r\n:/@\"'<>[]{}$"); end >= 0 && text[at+end] == ':' {
			out = append(out, at+end+1)
		}
	}
}

// scanForms finds the secrets a text shows by their form alone, whatever the text is.
func scanForms(text, name string) []hit {
	var hits []hit
	for _, f := range forms {
		if !hasAny(text, f.has) {
			continue
		}
		for _, m := range f.re.FindAllStringSubmatchIndex(text, -1) {
			s, e := m[0], m[1]
			if len(m) > 2 && m[2] >= 0 {
				s, e = m[2], m[3]
			}
			label := f.name
			if yes, _ := secretName(name); yes {
				label = name
			}
			hits = append(hits, hit{start: s, end: e, name: label, value: text[s:e]})
		}
	}
	if !strings.Contains(text, "://") {
		return hits
	}
	label := "URL_PASSWORD"
	if name != "" {
		label = name + "_PASSWORD"
	}
	for _, s := range addressPasswords(text) {
		seg := text[s:]
		if i := strings.IndexAny(seg, " \t\r\n\"'<>`"); i >= 0 {
			seg = seg[:i]
		}
		at := strings.IndexByte(seg, '@')
		if at <= 0 {
			continue
		}
		if slash := strings.IndexByte(seg[:at], '/'); slash >= 0 && strings.Trim(seg[:slash], "0123456789") == "" {
			continue // host:80/path@...
		}
		if strings.Contains(seg[:at], "://") {
			continue
		}
		// A password with an @ of its own goes on to the last one before the host.
		for {
			rest := seg[at+1:]
			if i := strings.IndexAny(rest, "/,?#"); i >= 0 {
				rest = rest[:i]
			}
			i := strings.LastIndexByte(rest, '@')
			if i < 0 {
				break
			}
			at += 1 + i
		}
		pass := seg[:at]
		if d := refDefault.FindStringSubmatchIndex(pass); d != nil && d[0] == 0 && d[1] == len(pass) {
			if !noValue(pass[d[4]:d[5]]) {
				hits = append(hits, hit{start: s + d[4], end: s + d[5], name: pass[d[2]:d[3]], value: pass[d[4]:d[5]]})
			}
			continue
		}
		if !noValue(pass) && !strings.HasPrefix(pass, "${") {
			hits = append(hits, hit{start: s, end: s + at, name: label, value: unescapeURL(pass)})
		}
	}
	for _, m := range addressToken.FindAllStringSubmatchIndex(text, -1) {
		if random(text[m[2]:m[3]]) {
			hits = append(hits, hit{start: m[2], end: m[3], name: label, value: text[m[2]:m[3]]})
		}
	}
	return hits
}

// secretPairs are re's matches (group 1 a name, then its value) with a secret's name. The value of
// another name is looked through too: JAVA_OPTS=-Ddb.password=x.
func secretPairs(re *regexp.Regexp, text string) [][]int {
	var out [][]int
	for at := 0; at < len(text); {
		m := re.FindStringSubmatchIndex(text[at:])
		if m == nil {
			break
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += at
			}
		}
		if yes, _ := secretName(text[m[2]:m[3]]); yes {
			out = append(out, m)
			at = m[1]
		} else {
			at = m[3]
		}
	}
	return out
}

// scanText is scanForms, and the secrets written in a command or a connection string:
// password=x, --requirepass x, redis-cli -a x.
func scanText(text, name string, sure bool) []hit {
	hits := scanForms(text, name)
	add := func(label string, s, e int) {
		if v := text[s:e]; s >= 0 && !noValue(v) {
			if d := refDefault.FindStringSubmatchIndex(v); d != nil && d[0] == 0 && d[1] == len(v) {
				if noValue(v[d[4]:d[5]]) {
					return
				}
				label = v[d[2]:d[3]]
				s, e = s+d[4], s+d[5]
				v = text[s:e]
			} else if strings.HasPrefix(v, "${") {
				return
			}
			hits = append(hits, hit{start: s, end: e, name: label, value: v, unsure: unsureUnless(sure)})
		}
	}
	for _, re := range []*regexp.Regexp{assignment, option} {
		for _, m := range secretPairs(re, text) {
			label := text[m[2]:m[3]]
			for g := 4; g < 10; g += 2 {
				if m[g] >= 0 {
					if v := text[m[g]:m[g+1]]; !(numberOnly.MatchString(v) && strings.Contains(strings.ToLower(label), "token")) && !strings.Contains(v, "://") {
						add(label, m[g], m[g+1])
					}
				}
			}
		}
	}
	if strings.Contains(text, " -") {
		for _, re := range []*regexp.Regexp{redisAuth, mysqlAuth, curlAuth} {
			for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
				add("PASSWORD", m[2], m[3])
			}
		}
	}
	for _, m := range sqlPassword.FindAllStringSubmatchIndex(text, -1) {
		add("SQL_PASSWORD", m[2], m[3])
	}
	return hits
}

// --- files -------------------------------------------------------------------------------------------

// scanFile finds the secrets of a text of the given kind. broken: a secret is in it that cannot be
// told apart in the text, so the file cannot go as it is.
func scanFile(kind, text string, sure bool) (hits []hit, broken bool) {
	switch kind {
	case kindCompose, kindYAML:
		var ok bool
		if hits, broken, ok = scanYAML(text, kind, sure); !ok {
			hits, broken = scanLines(kindProps, text, sure), false
		}
	case kindEnv, kindProps, kindConf:
		hits = scanLines(kind, text, sure)
	case kindJSON:
		hits = scanPairs(text, jsonPair, sure)
		for _, m := range jsonCredential.FindAllStringSubmatchIndex(text, -1) {
			hits = append(hits, hit{start: m[2], end: m[3], name: "PASSWORD", value: text[m[2]:m[3]], unsure: unsureUnless(sure)})
		}
	case kindXML:
		hits = scanPairs(text, xmlPair, sure)
	case kindShell, kindSQL:
		hits = scanText(text, "", sure)
	default:
		hits = scanCode(text)
	}
	// Whatever the file is, a private key or a token in it is one.
	for _, h := range scanForms(text, "") {
		if (kind == kindText || kind == kindShell) && yoursHere.MatchString(h.value) {
			continue
		}
		hits = append(hits, h)
	}
	return apart(hits), broken
}

// scanCode finds the passwords written out in code: password = "x". The value may be in the line
// after the name's. Most lines name nothing secret and are passed over at once.
func scanCode(text string) []hit {
	var hits []hit
	for start := 0; start < len(text); {
		end := len(text)
		if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
			end = start + i + 1
		}
		if hasAny(strings.ToLower(text[start:end]), secretStems) {
			next := len(text)
			if i := strings.IndexByte(text[end:], '\n'); i >= 0 {
				next = end + i
			}
			for _, m := range codeLiteral.FindAllStringSubmatchIndex(text[start:next], -1) {
				if start+m[2] >= end {
					break
				}
				name, v := text[start+m[2]:start+m[3]], text[start+m[4]:start+m[5]]
				if yes, _ := secretName(name); yes && !noValue(v) && !prose(v) && !yoursHere.MatchString(v) {
					hits = append(hits, hit{start: start + m[4], end: start + m[5], name: name, value: v, unsure: whyCode})
				}
			}
		}
		start = end
	}
	return hits
}

// secretStems: one of them is in every secret's name (secretName), in small letters
// ("fre" for şifre: a capital İ has a small form of two letters).
var secretStems = []string{"pass", "pwd", "pw", "psw", "secret", "token", "credential", "key", "fre", "parola", "gizli", "jeton", "anahtar"}

var (
	jsonPair       = regexp.MustCompile(`"([^"\\\n]+)"\s*:\s*(?:"((?:[^"\\]|\\.)*)"|([0-9]+))`)
	jsonCredential = regexp.MustCompile(`"type"\s*:\s*"password"[^{}]*?"value"\s*:\s*"((?:[^"\\]|\\.)+)"`)
	xmlPair        = regexp.MustCompile(`<([\pL_][\pL\pN_.:-]*)(?:\s[^<>]*)?>([^<>]+)</`)
	codeLiteral    = regexp.MustCompile(`([\pL_][\pL\pN_.-]*)["']?\s*(?::=|=>|=|:)\s*["'\x60]([^"'\x60\s]{4,})["'\x60]`)
	envLine        = regexp.MustCompile(`^[ \t\x{feff}]*(?:export[ \t]+)?([^\s=#;'"]+)[ \t]*=[ \t]*(.*)$`)
	propsLine      = regexp.MustCompile(`^[ \t\x{feff}]*(?:-[ \t]+)?(?:export[ \t]+)?["']?([^\s=:#;'"\[]*(?::_\w+)?)["']?[ \t]*[=:][ \t]*(.*)$`)
	npmLine        = regexp.MustCompile(`^[ \t]*(//[^\s=]+)[ \t]*=[ \t]*(.*)$`)
	confLine       = regexp.MustCompile(`^[ \t]*([A-Za-z][\w.-]*)[ \t]+(.*)$`)
	aclPassword    = regexp.MustCompile(`[ \t]([>#])([^\s]+)`)
	commentPair    = regexp.MustCompile(`([\pL_][\pL\pN_.-]*)["']?\s*[:=]\s*["']?([^\s"',]+)`)
)

// apart sorts the hits and drops those within another; of two over the same piece the certain one
// stays.
func apart(hits []hit) []hit {
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.start != b.start {
			return a.start < b.start
		}
		if (a.unsure == "") != (b.unsure == "") {
			return a.unsure == ""
		}
		return a.end > b.end
	})
	out := hits[:0]
	for _, h := range hits {
		if h.start >= h.end {
			continue
		}
		if n := len(out); n > 0 && h.start < out[n-1].end {
			last := &out[n-1]
			if h.end > last.end || last.unsure != "" && h.unsure == "" {
				// Together they are one piece, as certain as the more certain of them.
				if h.unsure == "" {
					last.unsure = ""
				}
				if h.end > last.end {
					last.end = h.end
					last.value += "\x00" // no longer a value of its own
				}
			}
			continue
		}
		out = append(out, h)
	}
	return out
}

func shift(hits []hit, by int) []hit {
	for i := range hits {
		hits[i].start += by
		hits[i].end += by
	}
	return hits
}

func scanPairs(text string, re *regexp.Regexp, sure bool) []hit {
	var hits []hit
	for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
		s, e := m[4], m[5]
		if s < 0 {
			s, e = m[6], m[7]
			if yes, _ := secretName(text[m[2]:m[3]]); !yes || e-s < 4 {
				continue
			}
			hits = append(hits, scanNumber(text[m[2]:m[3]], text[s:e], s, sure)...)
			continue
		}
		hits = append(hits, shift(scanValue(text[m[2]:m[3]], text[s:e], sure), s)...)
	}
	return hits
}

// scanNumber: a password of digits alone ("password": 123456); a token's lifetime is one too, so
// only a password's name counts.
func scanNumber(name, raw string, at int, sure bool) []hit {
	joined := strings.Join(wordsOf(name), "")
	for _, t := range []string{"token", "key"} {
		if strings.Contains(joined, t) {
			return nil
		}
	}
	return shift(scanValue(name, raw, sure), at)
}

// commentHits: a password left in a comment.
func commentHits(comment string, at int) []hit {
	var hits []hit
	for _, m := range secretPairs(commentPair, comment) {
		name, v := comment[m[2]:m[3]], comment[m[4]:m[5]]
		if !noValue(v) && !strings.HasPrefix(v, "${") && !strings.Contains(v, "://") && !prose(v) && !yoursHere.MatchString(v) {
			hits = append(hits, hit{start: at + m[4], end: at + m[5], name: name, value: v, comment: true})
		}
	}
	for _, h := range shift(scanForms(comment, ""), at) {
		h.comment = true
		hits = append(hits, h)
	}
	return hits
}

// scanLines reads KEY=value lines (and for props and conf the other ways they are written).
func scanLines(kind, text string, sure bool) []hit {
	var hits []hit
	for at := 0; at < len(text); {
		end := strings.IndexByte(text[at:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += at
		}
		line := strings.TrimRight(text[at:end], "\r")
		start := at
		at = end + 1
		trimmed := strings.TrimLeft(line, " \t\ufeff")
		if trimmed == "" {
			continue
		}
		if trimmed[0] == '#' || trimmed[0] == ';' || trimmed[0] == '!' {
			hits = append(hits, commentHits(line, start)...)
			continue
		}
		if kind == kindConf && strings.HasPrefix(trimmed, "user ") {
			// Redis's ACL: user app on >password #hash
			for _, m := range aclPassword.FindAllStringSubmatchIndex(line, -1) {
				hits = append(hits, hit{start: start + m[4], end: start + m[5], name: "REDIS_PASSWORD", value: line[m[4]:m[5]]})
			}
			continue
		}
		var m []int
		if kind == kindEnv {
			m = envLine.FindStringSubmatchIndex(line)
		} else {
			if m = npmLine.FindStringSubmatchIndex(line); m == nil {
				m = propsLine.FindStringSubmatchIndex(line)
			}
			if m == nil && kind == kindConf {
				m = confLine.FindStringSubmatchIndex(line)
			}
		}
		if m == nil {
			hits = append(hits, shift(scanText(line, "", sure), start)...)
			continue
		}
		name, s, e := line[m[2]:m[3]], m[4], m[5]
		if strings.HasPrefix(name, "//") {
			name = name[strings.LastIndexByte(name, ':')+1:] // .npmrc: //registry/:_authToken
		}
		raw := line[s:e]
		comment := -1
		if raw != "" && (raw[0] == '"' || raw[0] == '\'') {
			if q := closing(raw); q > 0 {
				if i := strings.IndexByte(raw[q:], '#'); i >= 0 {
					comment = s + q + i
				}
				s, e = s+1, s+q
			} else {
				s++ // goes on in the next lines: a private key, found by its form
			}
		} else {
			for i := 0; i < len(raw); i++ {
				if raw[i] == '#' && (i == 0 && s > 0 && (line[s-1] == ' ' || line[s-1] == '\t') || i > 0 && (raw[i-1] == ' ' || raw[i-1] == '\t')) {
					comment, e = s+i, s+i
					break
				}
			}
			if kind == kindConf {
				e = s + len(strings.TrimRight(line[s:e], " \t;"))
			}
			e = s + len(strings.TrimRight(line[s:e], " \t"))
		}
		hits = append(hits, shift(scanValue(name, line[s:e], sure), start+s)...)
		if comment >= 0 {
			hits = append(hits, commentHits(line[comment:], start+comment)...)
		}
	}
	return hits
}

// closing is the place of the quote that ends a quoted text; 0: none.
func closing(s string) int {
	for i := 1; i < len(s); i++ {
		switch {
		case s[i] == '\\' && s[0] == '"':
			i++
		case s[i] == s[0]:
			if s[0] == '\'' && i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			return i
		}
	}
	return 0
}

// --- YAML --------------------------------------------------------------------------------------------

var (
	envItem = regexp.MustCompile(`^([\pL_][\pL\pN_.-]*)=`)
	bareOpt = regexp.MustCompile(`^--?([A-Za-z][\w-]*)$`)
)

type yamlScan struct {
	text   string
	lines  []int // where each line starts
	kind   string
	sure   bool
	hits   []hit
	broken bool
	seen   map[*yaml.Node]bool
}

// scanYAML finds the secrets of a YAML text by its values' places in it, so that the rest of the
// text (comments, order, anchors) stays as it is. ok false: it is not YAML.
func scanYAML(text, kind string, sure bool) (hits []hit, broken, ok bool) {
	s := &yamlScan{text: text, kind: kind, sure: sure, lines: []int{0}, seen: map[*yaml.Node]bool{}}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			s.lines = append(s.lines, i+1)
		}
	}
	dec := yaml.NewDecoder(strings.NewReader(text))
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if err != nil {
			if err.Error() != "EOF" {
				return nil, false, false
			}
			break
		}
		s.walk(&doc, "")
	}
	for i, start := range s.lines {
		end := len(text)
		if i+1 < len(s.lines) {
			end = s.lines[i+1]
		}
		line := text[start:end]
		if t := strings.TrimLeft(line, " \t"); strings.HasPrefix(t, "#") {
			s.hits = append(s.hits, commentHits(line, start)...)
		} else if c := strings.LastIndex(line, " #"); c >= 0 {
			s.hits = append(s.hits, commentHits(line[c:], start+c)...)
		}
	}
	return s.hits, s.broken, true
}

func (s *yamlScan) walk(n *yaml.Node, name string) {
	if n == nil || s.seen[n] {
		return
	}
	s.seen[n] = true
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			s.walk(c, "")
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			s.walk(n.Content[i+1], n.Content[i].Value)
		}
	case yaml.SequenceNode:
		command := false
		for i, c := range n.Content {
			if c.Kind != yaml.ScalarNode {
				s.walk(c, "")
				continue
			}
			command = command || strings.Contains(c.Value, "redis-cli")
			var before string
			if i > 0 && n.Content[i-1].Kind == yaml.ScalarNode {
				before = n.Content[i-1].Value
			}
			if m := bareOpt.FindStringSubmatch(before); m != nil {
				if yes, _ := secretName(m[1]); yes {
					s.scalar(c, m[1])
					continue
				}
				if command && before == "-a" {
					s.scalar(c, "REDIS_PASSWORD")
					continue
				}
			}
			s.scalar(c, "")
		}
	case yaml.ScalarNode:
		s.scalar(n, name)
	}
}

func (s *yamlScan) scalar(n *yaml.Node, name string) {
	if n.Tag == "!!null" || n.Tag == "!!bool" {
		return
	}
	start, end, ok := s.place(n)
	if !ok {
		if len(s.of(name, n.Value)) > 0 {
			s.broken = true
		}
		return
	}
	s.hits = append(s.hits, shift(s.of(name, s.text[start:end]), start)...)
}

func (s *yamlScan) of(name, raw string) []hit {
	at := 0
	if name == "" {
		if m := envItem.FindStringSubmatch(raw); m != nil {
			name, at = m[1], len(m[0])
		}
	}
	return shift(scanValue(name, raw[at:], s.sure), at)
}

// place is where a value is written in the text, its quotes not counted.
func (s *yamlScan) place(n *yaml.Node) (int, int, bool) {
	if n.Line < 1 || n.Line > len(s.lines) {
		return 0, 0, false
	}
	at := s.lines[n.Line-1]
	for i := 1; i < n.Column && at < len(s.text); i++ {
		_, size := decodeRune(s.text[at:])
		at += size
	}
	// An anchor or a tag comes before the value.
	for at < len(s.text) && (s.text[at] == '&' || s.text[at] == '!') {
		i := strings.IndexAny(s.text[at:], " \t\r\n")
		if i < 0 {
			return 0, 0, false
		}
		at += i
		at += len(s.text[at:]) - len(strings.TrimLeft(s.text[at:], " \t"))
	}
	if at >= len(s.text) {
		return 0, 0, false
	}
	switch {
	case s.text[at] == '"' || s.text[at] == '\'':
		if q := closing(s.text[at:]); q > 0 {
			return at + 1, at + q, true
		}
		return 0, 0, false
	case n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return s.block(at)
	case strings.HasPrefix(s.text[at:], n.Value):
		return at, at + len(n.Value), true
	}
	return 0, 0, false
}

// block is the text of a | or > value, whose header is at at.
func (s *yamlScan) block(at int) (int, int, bool) {
	line := sort.SearchInts(s.lines, at+1)
	start, end, indent := -1, -1, 0
	for ; line < len(s.lines); line++ {
		stop := len(s.text)
		if line+1 < len(s.lines) {
			stop = s.lines[line+1]
		}
		text := s.text[s.lines[line]:stop]
		body := strings.TrimLeft(text, " ")
		if strings.TrimSpace(body) == "" {
			continue
		}
		in := len(text) - len(body)
		if start < 0 {
			if in == 0 {
				break
			}
			start, indent = s.lines[line]+in, in
		} else if in < indent {
			break
		}
		end = s.lines[line] + len(strings.TrimRight(text, " \t\r\n"))
	}
	return start, end, start >= 0
}
