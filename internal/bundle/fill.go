package bundle

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	wsfiles "github.com/chtcngz/rihtim/internal/files"
)

func decodeRune(s string) (rune, int) { return utf8.DecodeRuneInString(s) }

func unescapeURL(s string) string {
	if v, err := url.PathUnescape(s); err == nil {
		return v
	}
	return s
}

// ReadManifest is a zip's description of itself; nil: it is no rihtim bundle.
func ReadManifest(zipPath string) (*Manifest, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if path.Base(filepath.ToSlash(f.Name)) != ManifestName || strings.Count(filepath.ToSlash(f.Name), "/") > 1 {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer in.Close()
		data, err := io.ReadAll(io.LimitReader(in, maxLook))
		if err != nil {
			return nil, err
		}
		return parseManifest(data), nil
	}
	return nil, nil
}

// parseManifest reads a manifest, which came from somebody else: only words of ours, and only files
// inside the workspace, are taken from it.
func parseManifest(data []byte) *Manifest {
	m := &Manifest{}
	if json.Unmarshal(data, m) != nil {
		return m
	}
	needs := m.Needs[:0]
	for _, n := range m.Needs {
		if !fillWord.MatchString(n.Name) {
			continue
		}
		places := n.Places[:0]
		for _, p := range n.Places {
			if filepath.IsLocal(filepath.FromSlash(p.File)) {
				places = append(places, p)
			}
		}
		if n.Places = places; len(places) > 0 {
			needs = append(needs, n)
		}
	}
	m.Needs = needs
	return m
}

// Fill puts values (by a need's name) into an unpacked bundle, in place of the words that stand for
// them. The .env the workspace runs with is made of .env.example, which keeps the words.
func Fill(root string, m *Manifest, values map[string]string) error {
	if m == nil {
		return nil
	}
	envPath := filepath.Join(root, config.EnvFile)
	byFile := map[string][]Need{}
	kind := map[string]string{}
	for _, n := range m.Needs {
		if values[n.Name] == "" {
			continue
		}
		for _, p := range n.Places {
			file := p.File
			if file == config.EnvExample {
				file = config.EnvFile
			}
			byFile[file] = append(byFile[file], n)
			kind[file] = p.Kind
		}
	}
	if len(byFile[config.EnvFile]) > 0 {
		if _, err := os.Stat(envPath); os.IsNotExist(err) {
			data, err := os.ReadFile(filepath.Join(root, config.EnvExample))
			if err != nil {
				return err
			}
			if err := os.WriteFile(envPath, data, 0o600); err != nil {
				return err
			}
		}
	}
	files := make([]string, 0, len(byFile))
	for f := range byFile {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		p := filepath.Join(root, filepath.FromSlash(f))
		data, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		needs := byFile[f]
		// FILL_IN_A_2 before FILL_IN_A.
		sort.Slice(needs, func(i, j int) bool { return len(needs[i].Name) > len(needs[j].Name) })
		text := string(data)
		for _, n := range needs {
			filled := fillText(kind[f], f, text, n.Name, values[n.Name])
			if !stillReads(kind[f], text, filled) {
				return fmt.Errorf("%s: the value of %s cannot be written there", f, n.Name)
			}
			text = filled
		}
		if err := wsfiles.Overwrite(p, []byte(text), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func stillReads(kind, before, after string) bool {
	switch kind {
	case kindCompose, kindYAML:
		return yamlReads(after) || !yamlReads(before)
	case kindJSON:
		return json.Valid([]byte(after)) || !json.Valid([]byte(before))
	}
	return true
}

func yamlReads(text string) bool {
	dec := yaml.NewDecoder(strings.NewReader(text))
	for {
		var n yaml.Node
		if err := dec.Decode(&n); err == io.EOF {
			return true
		} else if err != nil {
			return false
		}
	}
}

var (
	addressBefore = regexp.MustCompile(`://[^\s:/@"']*:$`)
	queryBefore   = regexp.MustCompile(`://[^\s"']*[?&;][^=\s&;]*=$`)
	keyBefore     = regexp.MustCompile(`^\s*(export\s+)?[^\s=#]+\s*=\s*$`)
	nothingAfter  = regexp.MustCompile(`^\s*(#.*)?$`)
	plainEnv      = regexp.MustCompile(`^[^\s"'\\$#` + "`" + `]+$`)
	yamlBefore    = regexp.MustCompile(`(^|[:\-,\[{])\s+$`)
	yamlAfter     = regexp.MustCompile(`^\s*([,\]}].*|#.*)?$`)
)

// fillText puts value where text has word, written as the file and the place need it.
func fillText(kind, file, text, word, value string) string {
	var b strings.Builder
	for {
		i := strings.Index(text, word)
		if i < 0 {
			b.WriteString(text)
			return b.String()
		}
		b.WriteString(text[:i])
		rest := text[i+len(word):]
		done := b.String()
		before := done[strings.LastIndexByte(done, '\n')+1:]
		after := rest
		if j := strings.IndexAny(after, "\r\n"); j >= 0 {
			after = after[:j]
		}
		v := value
		if addressBefore.MatchString(before) && strings.HasPrefix(after, "@") || queryBefore.MatchString(before) {
			v = strings.ReplaceAll(url.QueryEscape(v), "+", "%20")
		}
		quote := byte(0)
		if before != "" && after != "" && before[len(before)-1] == after[0] && (after[0] == '"' || after[0] == '\'') {
			quote = after[0]
		}
		// Replaces the quotes around the word too.
		unquoted := func(s string) {
			b.Reset()
			b.WriteString(done[:len(done)-1] + s)
			rest = rest[1:]
		}
		switch kind {
		case kindEnv:
			if quote != 0 && keyBefore.MatchString(before[:len(before)-1]) {
				unquoted(envValue(v))
			} else if keyBefore.MatchString(before) && nothingAfter.MatchString(after) {
				b.WriteString(envValue(v))
			} else {
				b.WriteString(v)
			}
		case kindCompose, kindYAML:
			if kind == kindCompose {
				v = strings.ReplaceAll(v, "$", "$$")
			}
			switch {
			case quote != 0:
				unquoted(jsonString(v))
			case yamlBefore.MatchString(before) && yamlAfter.MatchString(after) && !strings.HasSuffix(strings.TrimSpace(before), "|"):
				if blockLine(done, before) {
					b.WriteString(indented(v, before))
				} else {
					b.WriteString(jsonString(v))
				}
			case oddQuotes(before, '"'):
				s := jsonString(v)
				b.WriteString(s[1 : len(s)-1])
			case oddQuotes(before, '\''):
				b.WriteString(strings.ReplaceAll(v, "'", "''"))
			default:
				b.WriteString(v)
			}
		case kindJSON:
			s := jsonString(v)
			switch {
			case oddQuotes(before, '"'):
				b.WriteString(s[1 : len(s)-1])
			default:
				b.WriteString(s) // it was a number
			}
		case kindXML:
			b.WriteString(strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(v))
		case kindSQL:
			b.WriteString(strings.ReplaceAll(v, "'", "''"))
		default:
			if strings.EqualFold(path.Ext(file), ".properties") {
				v = strings.ReplaceAll(v, `\`, `\\`)
			}
			b.WriteString(v)
		}
		text = rest
	}
}

// blockLine tells whether the word is alone on a line of a | value, not after a key or a dash.
func blockLine(done, before string) bool {
	if strings.TrimSpace(before) != "" {
		return false
	}
	head := strings.TrimRight(strings.TrimSuffix(done, before), "\r\n")
	head = strings.TrimSpace(head[strings.LastIndexByte(head, '\n')+1:])
	return blockHeader.MatchString(head)
}

var blockHeader = regexp.MustCompile(`[|>][+\-0-9]*(\s+#.*)?$`)

func indented(v, before string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.TrimRight(v, "\r\n"), "\r\n", "\n"), "\n", "\n"+before)
}

func oddQuotes(s string, q byte) bool {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && q == '"' {
			i++
		} else if s[i] == q {
			n++
		}
	}
	return n%2 == 1
}

// jsonString is v in double quotes, as JSON and YAML both read it.
func jsonString(v string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}

// envValue is v as an env file has it: quoted when it must be, a $ kept from being expanded.
func envValue(v string) string {
	switch {
	case plainEnv.MatchString(v):
		return v
	case !strings.ContainsAny(v, "'\r\n"):
		return "'" + v + "'"
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "\r\n", `\n`, "\n", `\n`).Replace(v) + `"`
}

// Unfilled are the values an unpacked bundle still waits for: the needs whose word is in one of
// their files, each with those files only.
func Unfilled(root string) []Need {
	data, err := os.ReadFile(filepath.Join(root, ManifestName))
	if err != nil {
		return nil
	}
	texts := map[string]string{}
	read := func(file string) string {
		if t, ok := texts[file]; ok {
			return t
		}
		data, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		texts[file] = string(data)
		return texts[file]
	}
	needs := parseManifest(data).Needs
	used := map[string]bool{}
	for _, n := range needs {
		used[n.Name] = true
	}
	words := &tokens{used: used}
	var out []Need
	for _, n := range needs {
		var places []Place
		for _, p := range n.Places {
			if p.File == config.EnvExample {
				if _, err := os.Stat(filepath.Join(root, config.EnvFile)); err == nil {
					p.File = config.EnvFile
				}
			}
			for _, w := range fillWords.FindAllString(read(p.File), -1) {
				if words.longest(w) == n.Name {
					places = append(places, p)
					break
				}
			}
		}
		if len(places) > 0 {
			n.Places = places
			out = append(out, n)
		}
	}
	return out
}
