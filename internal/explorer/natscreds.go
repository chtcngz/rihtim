package explorer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// A NATS secured with JWTs lets in the holder of a .creds file: a user's JWT and the key it was issued
// for. The file names no server, but the JWT names the account that issued it, and the server's
// configuration the accounts it knows. Where the two meet the file is the server's, and it is used
// without asking; any other file is the developer's to choose.

// CredsFile is a .creds file of a folder on this computer, or of a container.
type CredsFile struct {
	Path string `json:"path"`
	Name string `json:"name"` // from the folder it was looked for in, or "container:path"
	User string `json:"user"`
	// Container is the id of the container it is in, "" on this computer.
	Container string `json:"container"`
	// Known: the server's settings name its account. System: that is the system account.
	Known   bool `json:"known"`
	System  bool `json:"system"`
	Expired bool `json:"expired"`

	account string
	narrow  bool // the user may not use every subject
	text    string
}

// String keeps the login out of logs and messages.
func (f CredsFile) String() string { return f.Name + " [login]" }

// GoString does the same for %#v.
func (f CredsFile) GoString() string { return f.String() }

// What a search for them may take: a project's folder can be large.
const (
	credsDepth   = 8
	credsEntries = 50_000
	credsFiles   = 50
	credsSize    = 64 << 10
	credsWait    = 2 * time.Second

	credsInsideWait = 8 * time.Second // for all the containers
)

// Folders of other people's code and of tools.
var credsSkip = map[string]bool{"node_modules": true, "vendor": true, "target": true, "dist": true, "__pycache__": true, "venv": true}

// FindCreds looks for .creds files in the folders. Links are not followed.
func FindCreds(ctx context.Context, roots ...string) []CredsFile {
	ctx, cancel := context.WithTimeout(ctx, credsWait)
	defer cancel()
	var out []CredsFile
	seen, left := map[string]bool{}, credsEntries
	for _, root := range roots {
		if root = filepath.Clean(root); !filepath.IsAbs(root) || root == filepath.Dir(root) {
			continue // a whole drive is no project
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if left--; left < 0 || ctx.Err() != nil || len(out) >= credsFiles {
				return fs.SkipAll
			}
			if err != nil {
				return nil // a folder that cannot be read
			}
			rel, _ := filepath.Rel(root, p)
			if d.IsDir() {
				if p != root && (credsSkip[d.Name()] || d.Name() == ".git" || strings.Count(rel, string(filepath.Separator)) >= credsDepth) {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(p), ".creds") || seen[p] {
				return nil
			}
			seen[p] = true
			if f, ok := parseCreds(readHead(p, credsSize)); ok {
				f.Path, f.Name = p, filepath.ToSlash(rel)
				out = append(out, f)
			}
			return nil
		})
	}
	return out
}

type fileFinder interface {
	FindFilesAPI(ctx context.Context, id, ext string, folders []string) []string
	ReadTextAPI(ctx context.Context, id, path string, max int64) (string, error)
}

// Folders a container without a find of its own is looked through for them, beside what is mounted.
var credsFolders = []string{"/etc/nats", "/etc/nats-config", "/nats", "/nsc", "/creds", "/run/secrets", "/etc/secrets", "/secrets", "/config", "/app"}

// FindCredsInside looks for .creds files in the workspace's containers, the server's own first. The same
// file in several of them is told once.
func (w Workspace) FindCredsInside(ctx context.Context, eng fileFinder) []CredsFile {
	ctx, cancel := context.WithTimeout(ctx, credsInsideWait)
	defer cancel()
	all := append([]Target{w.Target}, w.Peers...)
	found := make([][]CredsFile, len(all))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, t := range all {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			for _, p := range eng.FindFilesAPI(ctx, t.ID, ".creds", append(append([]string{}, t.Mounts...), credsFolders...)) {
				if len(found[i]) >= credsFiles {
					return
				}
				text, err := eng.ReadTextAPI(ctx, t.ID, p, credsSize)
				if err != nil {
					continue
				}
				if f, ok := parseCreds(text); ok {
					f.Path, f.Name, f.Container = p, t.Name+":"+p, t.ID
					found[i] = append(found[i], f)
				}
			}
		})
	}
	wg.Wait()
	return uniqueCreds(slices.Concat(found...))
}

func uniqueCreds(files []CredsFile) []CredsFile {
	seen := map[string]bool{}
	var out []CredsFile
	for _, f := range files {
		if !seen[f.text] && len(out) < credsFiles {
			seen[f.text] = true
			out = append(out, f)
		}
	}
	return out
}

// CredsText is the content of a .creds file in one of the workspace's containers; "" where it is none.
func (w Workspace) CredsText(containerID, file string) string {
	for _, t := range append([]Target{w.Target}, w.Peers...) {
		if t.ID == containerID && containerID != "" {
			text := w.read(t, file)
			if _, ok := parseCreds(text); ok {
				return text
			}
		}
	}
	return ""
}

// HasCreds tells whether one of the files is known to be the server's and can be used without asking.
func (w Workspace) HasCreds(files []CredsFile) bool {
	return slices.ContainsFunc(w.MatchCreds(files), CredsFile.usable)
}

func (f CredsFile) usable() bool { return f.Known && !f.System && !f.Expired }

func readHead(file string, max int64) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, max))
	return string(b)
}

var natsJWT = regexp.MustCompile(`eyJ[\w-]+\.([\w-]+)\.[\w-]+`)

// jwtClaims reads the claims of the first JWT in a text. Whether it is genuine is the server's to say.
func jwtClaims(text string, claims any) bool {
	m := natsJWT.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(m[1])
	return err == nil && json.Unmarshal(b, claims) == nil
}

func parseCreds(text string) (CredsFile, bool) {
	type subjects struct{ Allow, Deny []string }
	var c struct {
		Iss, Name string
		Exp       int64
		Nats      struct {
			IssuerAccount string `json:"issuer_account"` // where a signing key of the account issued it
			Pub, Sub      subjects
		}
	}
	if !strings.Contains(text, "BEGIN NATS USER JWT") || !strings.Contains(text, "BEGIN USER NKEY SEED") || !jwtClaims(text, &c) {
		return CredsFile{}, false
	}
	f := CredsFile{User: c.Name, account: c.Nats.IssuerAccount, Expired: c.Exp > 0 && time.Now().Unix() >= c.Exp, text: text}
	if f.account == "" {
		f.account = c.Iss
	}
	f.narrow = len(c.Nats.Pub.Allow)+len(c.Nats.Pub.Deny)+len(c.Nats.Sub.Allow)+len(c.Nats.Sub.Deny) > 0
	return f, f.account != ""
}

// natsTrust is what a server's configuration says of JWTs.
type natsTrust struct {
	operator bool // it lets users in by their JWTs
	read     bool // the configuration could be read
	system   string
	accounts map[string]any
	dir      string // the folder it keeps its accounts' JWTs in
}

func (w Workspace) natsTrust() natsTrust {
	t := w.Target
	file := expand(t, flagValue(argWords(t), "c", "config"))
	if file == "" {
		return natsTrust{}
	}
	read := func(f string) string { return w.read(t, f) }
	conf := natsConfig(file, t.Env, read)
	s := natsTrust{read: len(conf) > 0, system: natsText(conf, "system_account", "system")}
	operator := natsText(conf, "operator", "operators")
	if list, _ := conf["operator"].([]any); operator == "" && len(list) > 0 {
		operator, _ = list[0].(string)
	}
	s.operator = operator != ""
	if s.system == "" && s.operator {
		if !strings.HasPrefix(operator, "eyJ") {
			operator = read(path.Join("/", operator))
		}
		var c struct {
			Nats struct {
				System string `json:"system_account"`
			}
		}
		jwtClaims(operator, &c)
		s.system = c.Nats.System
	}
	s.accounts, _ = conf["resolver_preload"].(map[string]any)
	if resolver, ok := conf["resolver"].(map[string]any); ok {
		s.dir = natsText(resolver, "dir")
	}
	return s
}

// MatchCreds tells which of the files are the server's, and puts those first.
func (w Workspace) MatchCreds(files []CredsFile) []CredsFile {
	trust := w.natsTrust()
	out := uniqueCreds(files)
	kept := map[string]bool{}
	for i := range out {
		f := &out[i]
		f.System = f.account == trust.system
		if _, f.Known = trust.accounts[f.account]; f.Known || !trust.operator || trust.dir == "" || !natsAccount.MatchString(f.account) {
			continue
		}
		has, asked := kept[f.account]
		if !asked {
			has = w.read(w.Target, path.Join("/", trust.dir, f.account+".jwt")) != ""
			kept[f.account] = has
		}
		f.Known = has
	}
	rank := func(f CredsFile) int {
		n := 0
		for i, worse := range []bool{f.narrow, f.System, !f.Known, f.Expired} {
			if worse {
				n += 1 << i
			}
		}
		return n
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

var natsAccount = regexp.MustCompile(`^A[A-Z2-7]{55}$`)

// UsesJWT tells whether the server lets users in by their JWTs, so whether a .creds file can be its.
func (w Workspace) UsesJWT() bool { return w.natsTrust().operator }

// RefusesJWT tells that its settings are known and take no JWTs, so that no .creds file is of use.
func (w Workspace) RefusesJWT() bool {
	trust := w.natsTrust()
	return trust.read && !trust.operator
}

// NATSLoginsWith are NATSLogins with those of the .creds files that are the server's, which come first:
// a server that takes JWTs takes nothing else. An expired one and the system account's are left out.
func (w Workspace) NATSLoginsWith(files []CredsFile) []Credential {
	var out []Credential
	for _, f := range w.MatchCreds(files) {
		if f.usable() {
			out = append(out, Credential{Creds: f.text})
		}
	}
	return limitLogins(append(out, w.NATSLogins()...))
}
