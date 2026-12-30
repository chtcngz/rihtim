package askai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/run"
)

// Settings are the CLI's settings file as the window shows and edits it. The keys in Text and Key are
// covered (coverOf) unless they were asked for.
type Settings struct {
	Path      string   `json:"path"` // as told to people, ~ for the home folder
	New       bool     `json:"new"`  // there is no such file yet
	Stamp     string   `json:"stamp"`
	Text      string   `json:"text"`
	URL       string   `json:"url"`
	Key       string   `json:"key"`
	KeyName   string   `json:"keyName"`
	Model     string   `json:"model"`
	ModelName string   `json:"modelName"`
	Helper    bool     `json:"helper"`          // a command gives the key
	Managed   []string `json:"managed"`         // what the company's file sets, whatever is written here: url, key, model
	Error     string   `json:"error,omitempty"` // why Text is no settings file
}

const (
	envURL   = "ANTHROPIC_BASE_URL"
	envToken = "ANTHROPIC_AUTH_TOKEN"
	envKey   = "ANTHROPIC_API_KEY"
	envModel = "ANTHROPIC_MODEL"

	settingsMost = 1 << 20
	backupsKept  = 5
	bullets      = "••••••••••••"
)

var (
	errChanged = errors.New("the Claude CLI's settings file was changed by another program meanwhile: read it again")
	errCovered = errors.New("a covered key was changed only in part: write the whole of it, or show it first")

	// A name and its text, in a file that need not be valid: the names keys go by.
	secretPair  = regexp.MustCompile(`(?i)("(?:[^"\\\n]|\\.)*(?:TOKEN|SECRET|PASSWORD|PASSWD|_KEY|APIKEY|CREDENTIALS?|CUSTOM_HEADERS|AUTHORIZATION|BEARER_TOKEN_BEDROCK)"\s*:\s*")((?:[^"\\\n]|\\.)+)"`)
	coveredPart = regexp.MustCompile(`"[^"\n]*•{3,}[^"\n]*"`)
	plainTail   = regexp.MustCompile(`^[A-Za-z0-9]{4}$`)
)

// Editor reads and writes one settings file.
type Editor struct{ Path, Managed string }

// UserSettings is the editor of the user's own file.
func UserSettings() Editor { return Editor{Path: SettingsPath(), Managed: managedPath(runtime.GOOS)} }

type onDisk struct {
	raw   []byte
	text  string // with \n, without the mark some editors put at the start
	there bool
}

func (d onDisk) stamp() string { return fmt.Sprintf("%t-%x", d.there, sha256.Sum256(d.raw)) }

func (e Editor) disk() (onDisk, error) {
	fi, err := os.Stat(e.Path)
	if errors.Is(err, os.ErrNotExist) {
		return onDisk{text: "{\n}\n"}, nil
	}
	if err != nil {
		return onDisk{}, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > settingsMost {
		return onDisk{}, errors.New("the Claude CLI's settings file is not one that can be edited here")
	}
	b, err := os.ReadFile(e.Path)
	if err != nil {
		return onDisk{}, err
	}
	return onDisk{raw: b, there: true, text: strings.ReplaceAll(strings.TrimPrefix(string(b), "\ufeff"), "\r\n", "\n")}, nil
}

// covers gives each key of the file what is shown in its place.
func covers(text string) (list [][2]string) {
	for _, m := range secretPair.FindAllStringSubmatch(text, -1) {
		if slices.ContainsFunc(list, func(c [2]string) bool { return c[0] == m[2] }) {
			continue
		}
		cover := bullets
		// The end tells one key from another; of a short one it would tell too much.
		if tail := m[2][max(0, len(m[2])-4):]; len(m[2]) >= 16 && plainTail.MatchString(tail) {
			cover += " " + tail
		}
		for slices.ContainsFunc(list, func(c [2]string) bool { return c[1] == cover }) {
			cover = "•" + cover
		}
		list = append(list, [2]string{m[2], cover})
	}
	return list
}

func cover(text string, list [][2]string) string {
	return secretPair.ReplaceAllStringFunc(text, func(pair string) string {
		m := secretPair.FindStringSubmatch(pair)
		for _, c := range list {
			if c[0] == m[2] {
				return m[1] + c[1] + `"`
			}
		}
		return pair // written just now: nothing could bring it back
	})
}

func uncover(text string, list [][2]string) string {
	for _, c := range list {
		text = strings.ReplaceAll(text, `"`+c[1]+`"`, `"`+c[0]+`"`)
	}
	return text
}

// Read is the file as it is.
func (e Editor) Read(show bool) (Settings, error) {
	d, err := e.disk()
	if err != nil {
		return Settings{}, err
	}
	return e.view(d, d.text, show), nil
}

// Edit puts the fields (url, key, model; "" takes one out) into a draft that was made of the file at
// stamp, and gives it back with its keys covered or not. Nothing is written.
func (e Editor) Edit(draft, stamp string, fields map[string]string, show bool) (Settings, error) {
	d, err := e.disk()
	if err != nil {
		return Settings{}, err
	}
	if d.stamp() != stamp {
		return Settings{}, errChanged
	}
	text, err := withFields(uncover(draft, covers(d.text)), fields)
	if err != nil {
		return Settings{}, err
	}
	return e.view(d, uncover(text, covers(d.text)), show), nil
}

// Save writes a draft made of the file at stamp, after a copy of the old file was put beside it; backup is
// the copy's name, "" where there was nothing to copy.
func (e Editor) Save(draft, stamp string) (backup string, err error) {
	d, err := e.disk()
	if err != nil {
		return "", err
	}
	if d.stamp() != stamp {
		return "", errChanged
	}
	text, err := complete(draft, d)
	if err != nil {
		return "", err
	}
	if d.there && text == d.text {
		return "", nil
	}
	if bytes.Contains(d.raw, []byte("\r\n")) {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	// A link (dotfiles kept elsewhere) stays one: what it leads to is written.
	path, perm := e.Path, os.FileMode(0o600)
	if d.there {
		if path, err = filepath.EvalSymlinks(e.Path); err != nil {
			return "", err
		}
		fi, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		perm = fi.Mode().Perm()
		if perm&0o200 == 0 {
			return "", errors.New("the Claude CLI's settings file is read-only")
		}
		if backup, err = e.backup(d.raw); err != nil {
			return "", fmt.Errorf("the old settings could not be backed up, nothing was changed: %w", err)
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return backup, files.Replace(path, []byte(text), perm)
}

// complete is the draft as it would be written, or why it cannot be.
func complete(draft string, d onDisk) (string, error) {
	text := uncover(draft, covers(d.text))
	if coveredPart.MatchString(text) && !coveredPart.MatchString(d.text) {
		return "", errCovered
	}
	return text, check(text)
}

const backupMark = ".rihtim-"

func (e Editor) backup(old []byte) (string, error) {
	name := filepath.Base(e.Path) + backupMark + time.Now().Format("20060102-150405.000") + ".bak"
	dir := filepath.Dir(e.Path)
	if err := files.Replace(filepath.Join(dir, name), old, 0o600); err != nil { // the key is in it
		return "", err
	}
	all, _ := filepath.Glob(filepath.Join(dir, filepath.Base(e.Path)+backupMark+"*.bak"))
	slices.Sort(all)
	for _, f := range all[:max(0, len(all)-backupsKept)] {
		_ = os.Remove(f)
	}
	return name, nil
}

// Try lists the models with a draft's address and key, before it is saved. They go to that address only.
func (e Editor) Try(ctx context.Context, draft, stamp string) (Models, error) {
	d, err := e.disk()
	if err != nil {
		return Models{}, err
	}
	if d.stamp() != stamp {
		return Models{}, errChanged
	}
	text, err := complete(draft, d)
	if err != nil {
		return Models{}, err
	}
	s := setupOf(os.Environ())
	if err := s.take([]byte(text), e.Path); err != nil {
		return Models{}, err
	}
	if err := s.takeFile(e.Managed); err != nil {
		return Models{}, err
	}
	return ListModels(ctx, s.done())
}

// check: what the CLI would not take as its settings.
func check(text string) error {
	var top any
	if err := json.Unmarshal([]byte(text), &top); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) {
			at := min(max(int(se.Offset)-1, 0), len(text))
			return fmt.Errorf("the settings are not valid JSON, look at line %d", 1+strings.Count(text[:at], "\n"))
		}
		return errors.New("the settings are not valid JSON")
	}
	obj, ok := top.(map[string]any)
	if !ok {
		return errors.New("the settings have to be in { }")
	}
	if env, there := obj["env"]; there {
		if _, ok := env.(map[string]any); !ok {
			return errors.New(`"env" of the settings has to be in { }`)
		}
	}
	return nil
}

func (e Editor) view(d onDisk, text string, show bool) Settings {
	s := Settings{Path: homely(e.Path), New: !d.there, Stamp: d.stamp(), Text: text, KeyName: envToken, ModelName: "model", Managed: e.managed()}
	list := covers(d.text)
	if !show {
		s.Text = cover(text, list)
	}
	if err := check(text); err != nil {
		s.Error = err.Error()
		return s
	}
	var got struct {
		Env    map[string]any `json:"env"`
		Model  any            `json:"model"`
		Helper any            `json:"apiKeyHelper"`
	}
	_ = json.Unmarshal([]byte(s.Text), &got)
	word := func(v any) string {
		if v == nil {
			return ""
		}
		return fmt.Sprint(v)
	}
	if _, ok := got.Env[envToken]; !ok && got.Env[envKey] != nil {
		s.KeyName = envKey
	}
	s.URL, s.Key, s.Model, s.Helper = word(got.Env[envURL]), word(got.Env[s.KeyName]), word(got.Model), word(got.Helper) != ""
	if m := word(got.Env[envModel]); m != "" {
		s.Model, s.ModelName = m, envModel
	}
	return s
}

func (e Editor) managed() []string {
	out := []string{}
	s := setupOf(nil)
	if s.takeFile(e.Managed) != nil {
		return out
	}
	s = s.done()
	if s.Env[envURL] != "" {
		out = append(out, "url")
	}
	if s.Env[envToken] != "" || s.Env[envKey] != "" || s.Helper {
		out = append(out, "key")
	}
	if s.Default != "" {
		out = append(out, "model")
	}
	return out
}

func homely(path string) string {
	if home, _ := os.UserHomeDir(); home != "" {
		if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
			return "~" + string(filepath.Separator) + rest
		}
	}
	return path
}

// --- single settings, changed in the text: all else stays as it was written

func withFields(text string, fields map[string]string) (string, error) {
	if len(fields) == 0 {
		return text, nil
	}
	if err := check(text); err != nil {
		return "", err
	}
	now := Editor{}.view(onDisk{}, text, true)
	if v, ok := fields["url"]; ok {
		v = strings.TrimSpace(v)
		if u, err := url.Parse(v); v != "" && (err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https")) {
			return "", errors.New("the server's address has to start with http:// or https://")
		}
		text = setEnv(text, envURL, v)
	}
	if v, ok := fields["key"]; ok {
		v = strings.TrimSpace(v)
		if strings.ContainsAny(v, "\r\n\t ") && !strings.Contains(v, "•") {
			return "", errors.New("a key has no spaces in it")
		}
		text = setEnv(text, now.KeyName, v)
	}
	if v, ok := fields["model"]; ok {
		v = strings.TrimSpace(v)
		if v != "" && !ValidModel(v) {
			return "", errors.New("this is not a name a model can have")
		}
		if now.ModelName == envModel {
			text = setEnv(text, envModel, v)
		} else {
			text = setMember(text, 0, "model", v)
		}
	}
	return text, nil
}

func setEnv(text, name, value string) string {
	for _, m := range slices.Backward(membersAt(text, 0)) {
		if m.name == "env" {
			return setMember(text, m.value, name, value)
		}
	}
	if value == "" {
		return text
	}
	text = putRaw(text, 0, "env", "{}")
	return setEnv(text, name, value)
}

type member struct {
	name            string
	key, value, end int // where its name, its value and what follows it are in the text
}

// membersAt lists the members of the object at (or after spaces at) from, of a text that is valid.
func membersAt(text string, from int) (list []member) {
	dec := json.NewDecoder(strings.NewReader(text[from:]))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	skip := func(at int, chars string) int {
		for at < len(text) && strings.IndexByte(chars, text[at]) >= 0 {
			at++
		}
		return at
	}
	for dec.More() {
		var m member
		m.key = skip(from+int(dec.InputOffset()), " \t\r\n,")
		name, err := dec.Token()
		if err != nil {
			return list
		}
		m.name, _ = name.(string)
		m.value = skip(from+int(dec.InputOffset()), " \t\r\n:")
		var v json.RawMessage
		if dec.Decode(&v) != nil {
			return list
		}
		m.end = from + int(dec.InputOffset())
		list = append(list, m)
	}
	return list
}

func setMember(text string, from int, name, value string) string {
	if value == "" {
		return dropMember(text, from, name)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(value)
	return putRaw(text, from, name, strings.TrimSpace(b.String()))
}

func putRaw(text string, from int, name, raw string) string {
	list := membersAt(text, from)
	for _, m := range slices.Backward(list) { // of two by one name the last counts
		if m.name == name {
			return text[:m.value] + raw + text[m.end:]
		}
	}
	pair := `"` + name + `": ` + raw
	if len(list) > 0 {
		last := list[len(list)-1]
		// As the one before it stands: on its own line at its place, or on the same line.
		between := " "
		if at := strings.LastIndexByte(text[:last.key], '\n'); at >= 0 && strings.TrimSpace(text[at:last.key]) == "" {
			between = text[at:last.key]
		}
		return text[:last.end] + "," + between + pair + text[last.end:]
	}
	open := from + strings.IndexByte(text[from:], '{')
	end := open + 1 + strings.IndexByte(text[open+1:], '}')
	line := text[strings.LastIndexByte(text[:open], '\n')+1 : open]
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	return text[:open+1] + "\n" + indent + "  " + pair + "\n" + indent + text[end:]
}

func dropMember(text string, from int, name string) string {
	for {
		list := membersAt(text, from)
		i := slices.IndexFunc(list, func(m member) bool { return m.name == name })
		switch {
		case i < 0:
			return text
		case i > 0: // with the comma before it
			text = text[:list[i-1].end] + text[list[i].end:]
		case len(list) > 1:
			text = text[:list[0].key] + text[list[1].key:]
		default:
			open := from + strings.IndexByte(text[from:], '{')
			end := list[0].end + strings.IndexByte(text[list[0].end:], '}')
			text = text[:open+1] + text[end:]
		}
	}
}

// Version is the CLI's version, "" when it does not tell.
func Version(ctx context.Context, cli string) string {
	out, err := run.Output(ctx, "", cli, "--version")
	if err != nil {
		log.Warn("the version is not known", "err", err)
		return ""
	}
	return regexp.MustCompile(`\d+(?:\.\d+)+[\w.-]*`).FindString(out)
}
