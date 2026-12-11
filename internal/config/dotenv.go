package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
)

// ReadDotenv parses a .env file: KEY=value lines, # comments, an optional "export " prefix, and
// values in single quotes (literal) or double quotes (\n, \" and \\ escapes). Keys are what docker
// compose takes: letters, digits, _ . - [ ] (my-key=1). In an unquoted value a # after a
// space or tab starts a comment (KEY=a # note, KEY= # note); one right after = is the value's
// (KEY=#fff). A missing file is an empty one.
func ReadDotenv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	values, err := ParseDotenv(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return values, nil
}

func ParseDotenv(r io.Reader) (map[string]string, error) {
	pairs, err := ParseDotenvPairs(r)
	if err != nil {
		return nil, err
	}
	values := make(map[string]string, len(pairs))
	for _, p := range pairs {
		values[p.Key] = p.Value
	}
	return values, nil
}

// ParseDotenvPairs is ParseDotenv in the file's order: an env file shown as it is written. A key
// given twice keeps its last value, at its first place.
func ParseDotenvPairs(r io.Reader) (Pairs, error) {
	var values Pairs
	index := map[string]int{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(text, "export"); ok && rest != "" && isBlank(rest[0]) {
			text = strings.TrimLeft(rest, " \t")
		}
		key, value, found := strings.Cut(text, "=")
		key = strings.TrimSpace(key)
		if !found {
			return nil, fmt.Errorf("line %d: expected KEY=value", line)
		}
		if !dotenvKey(key) {
			return nil, fmt.Errorf("line %d: %q is not a variable name (letters, digits and _ . - [ ])", line, key)
		}
		value, err := dotenvValue(value)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		if i, seen := index[key]; seen {
			values[i].Value = value
			continue
		}
		index[key] = len(values)
		values = append(values, Pair{Key: key, Value: value})
	}
	return values, scanner.Err()
}

// dotenvKey tells whether key is a name docker compose takes in an env file.
func dotenvKey(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		switch {
		case r == '_' || r == '.' || r == '-' || r == '[' || r == ']':
		case unicode.IsLetter(r) || unicode.IsNumber(r):
		default:
			return false
		}
	}
	return true
}

func isBlank(c byte) bool { return c == ' ' || c == '\t' }

// dotenvValue is the value of a line: raw is what follows its =, the line already trimmed.
func dotenvValue(raw string) (string, error) {
	v := strings.TrimLeft(raw, " \t")
	if v == "" {
		return "", nil
	}
	switch v[0] {
	case '\'':
		end := strings.IndexByte(v[1:], '\'')
		if end < 0 {
			return "", fmt.Errorf("unclosed single quote")
		}
		return v[1 : end+1], nil
	case '"':
		var b strings.Builder
		for i := 1; i < len(v); i++ {
			switch c := v[i]; {
			case c == '"':
				return b.String(), nil
			case c == '\\' && i+1 < len(v):
				i++
				switch v[i] {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				default:
					b.WriteByte(v[i])
				}
			default:
				b.WriteByte(c)
			}
		}
		return "", fmt.Errorf("unclosed double quote")
	}
	// Unquoted: a # after a space or tab starts a comment, KEY= # note included.
	if v[0] == '#' && len(v) < len(raw) {
		return "", nil
	}
	for i := 1; i < len(v); i++ {
		if v[i] == '#' && isBlank(v[i-1]) {
			v = v[:i]
			break
		}
	}
	return strings.TrimRight(v, " \t"), nil
}
