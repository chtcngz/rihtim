package perf

import "strings"

func wordByte(b byte) bool {
	return b == '_' || b == '$' || b >= 0x80 || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func digit(b byte) bool { return b >= '0' && b <= '9' }

// Mask is a query without the values in it: each string and number is a "?", its comments are left out
// (some libraries put values there). A query cut in the middle of a string ends with the "?".
func Mask(q string) string {
	var b strings.Builder
	for i := 0; i < len(q); {
		c, rest := q[i], q[i:]
		switch {
		case strings.HasPrefix(rest, "--"):
			n := strings.IndexByte(rest, '\n')
			if n < 0 {
				n = len(rest)
			}
			i += n
		case strings.HasPrefix(rest, "/*"):
			i += comment(rest)
			b.WriteByte(' ')
		case c == '"':
			n := quoted(rest, '"', false)
			b.WriteString(rest[:n])
			i += n
		case c == '\'':
			b.WriteByte('?')
			i += quoted(rest, '\'', false)
		case c == '$':
			if n := dollar(rest); n > 0 {
				b.WriteByte('?')
				i += n
				break
			}
			// $1: where a value goes, not the value.
			n := 1
			for n < len(rest) && digit(rest[n]) {
				n++
			}
			b.WriteString(rest[:n])
			i += n
		case digit(c) || c == '.' && len(rest) > 1 && digit(rest[1]):
			b.WriteByte('?')
			i += number(rest)
		case wordByte(c):
			n := 1
			for n < len(rest) && wordByte(rest[n]) {
				n++
			}
			// E'…', B'…', X'…', N'…': the letter belongs to the string.
			if n == 1 && len(rest) > 1 && rest[1] == '\'' && strings.IndexByte("eEbBxXnN", c) >= 0 {
				b.WriteByte('?')
				i += 1 + quoted(rest[1:], '\'', c == 'e' || c == 'E')
				break
			}
			b.WriteString(rest[:n])
			i += n
		default:
			b.WriteByte(c)
			i++
		}
	}
	return strings.TrimSpace(b.String())
}

// quoted is the length of the quoted text s starts with; a doubled quote does not end it.
func quoted(s string, quote byte, backslash bool) int {
	for i := 1; i < len(s); i++ {
		switch {
		case backslash && s[i] == '\\':
			i++
		case s[i] != quote:
		case i+1 < len(s) && s[i+1] == quote:
			i++
		default:
			return i + 1
		}
	}
	return len(s)
}

// comment is the length of the comment s starts with; PostgreSQL's may hold others.
func comment(s string) int {
	depth := 0
	for i := 0; i+1 < len(s); i++ {
		switch s[i : i+2] {
		case "/*":
			depth++
			i++
		case "*/":
			depth--
			i++
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

// dollar is the length of the $tag$…$tag$ s starts with, 0 where it starts with none.
func dollar(s string) int {
	n := 1
	for n < len(s) && s[n] != '$' && wordByte(s[n]) && !(n == 1 && digit(s[n])) {
		n++
	}
	if n == len(s) || s[n] != '$' {
		return 0
	}
	tag := s[:n+1]
	end := strings.Index(s[len(tag):], tag)
	if end < 0 {
		return len(s)
	}
	return end + 2*len(tag)
}

// number is the length of the number s starts with: 12, 1.5e-3, 0xff.
func number(s string) int {
	n := 1
	for n < len(s) && (wordByte(s[n]) || s[n] == '.' || (s[n] == '-' || s[n] == '+') && (s[n-1] == 'e' || s[n-1] == 'E') && n+1 < len(s) && digit(s[n+1])) {
		n++
	}
	return n
}
