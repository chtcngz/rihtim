package config

import (
	"fmt"
	"strings"
)

// Lookup returns a variable's value and whether it is set at all.
type Lookup func(name string) (string, bool)

// Interpolate expands variables the way docker compose does, so that rihtim.yaml reads like the
// compose file it replaces: $VAR, ${VAR}, ${VAR:-default} (unset or empty), ${VAR-default} (unset),
// ${VAR:?message} / ${VAR?message} (required) and $$ for a literal $. Defaults may nest:
// ${A:-${B:-x}}.
func Interpolate(s string, lookup Lookup) (string, error) {
	var out strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c != '$' {
			out.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(s) {
			out.WriteByte('$')
			i++
			continue
		}
		next := s[i+1]
		switch {
		case next == '$':
			out.WriteByte('$')
			i += 2
		case next == '{':
			end := closingBrace(s, i+2)
			if end < 0 {
				return "", fmt.Errorf("unclosed ${ in %q", s)
			}
			value, err := expandBraced(s[i+2:end], lookup)
			if err != nil {
				return "", err
			}
			out.WriteString(value)
			i = end + 1
		case isNameStart(next):
			j := i + 1
			for j < len(s) && isNameChar(s[j]) {
				j++
			}
			value, _ := lookup(s[i+1 : j])
			out.WriteString(value)
			i = j
		default:
			out.WriteByte('$')
			i++
		}
	}
	return out.String(), nil
}

// closingBrace finds the } that closes a ${ opened before from, skipping nested ${...}.
func closingBrace(s string, from int) int {
	depth := 1
	for i := from; i < len(s); i++ {
		switch {
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '$':
			i++
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '{':
			depth++
			i++
		case s[i] == '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func expandBraced(expr string, lookup Lookup) (string, error) {
	name := expr
	op, arg := "", ""
	for _, candidate := range []string{":-", ":?", "-", "?"} {
		if k := strings.Index(expr, candidate); k > 0 && (op == "" || k < strings.Index(expr, op)) {
			name, op, arg = expr[:k], candidate, expr[k+len(candidate):]
		}
	}
	if !validName(name) {
		return "", fmt.Errorf("invalid variable name in ${%s}", expr)
	}
	value, set := lookup(name)
	switch op {
	case ":-":
		if !set || value == "" {
			return Interpolate(arg, lookup)
		}
	case "-":
		if !set {
			return Interpolate(arg, lookup)
		}
	case ":?":
		if !set || value == "" {
			return "", requiredError(name, arg, lookup)
		}
	case "?":
		if !set {
			return "", requiredError(name, arg, lookup)
		}
	}
	return value, nil
}

func requiredError(name, message string, lookup Lookup) error {
	text, err := Interpolate(message, lookup)
	if err != nil || text == "" {
		text = "required"
	}
	return fmt.Errorf("%s: %s (set it in .env)", name, text)
}

func validName(name string) bool {
	if name == "" || !isNameStart(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isNameChar(name[i]) {
			return false
		}
	}
	return true
}

func isNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isNameChar(c byte) bool {
	return isNameStart(c) || (c >= '0' && c <= '9')
}
