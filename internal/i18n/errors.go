package i18n

import (
	"regexp"
	"sort"
	"strings"
	"sync"
)

// errorPattern reads back the parts an error's English format was filled with.
type errorPattern struct {
	re    *regexp.Regexp
	verbs []string // the format's verbs, in order: %s, %w…
	tr    string
}

var (
	errorVerb     = regexp.MustCompile(`%(?:\[(\d+)\])?(?:\.\d+)?([a-z%])`)
	errorPatterns = sync.OnceValue(func() []errorPattern {
		formats := make([]string, 0, len(trErrors))
		for en := range trErrors {
			if strings.Contains(en, "%") {
				formats = append(formats, en)
			}
		}
		// The one with the most text of its own first: it says the most about the error.
		own := func(s string) int { return len(errorVerb.ReplaceAllString(s, "")) }
		sort.Slice(formats, func(i, j int) bool {
			a, b := own(formats[i]), own(formats[j])
			return a > b || a == b && formats[i] < formats[j]
		})
		out := make([]errorPattern, 0, len(formats))
		for _, en := range formats {
			out = append(out, errorFormat(en, trErrors[en]))
		}
		return out
	})
)

func errorFormat(en, tr string) errorPattern {
	p := errorPattern{tr: tr}
	var re strings.Builder
	re.WriteString(`(?s)^`)
	last := 0
	for _, m := range errorVerb.FindAllStringSubmatchIndex(en, -1) {
		re.WriteString(regexp.QuoteMeta(en[last:m[0]]))
		last = m[1]
		switch verb := en[m[4]:m[5]]; verb {
		case "%":
			re.WriteString("%")
			continue
		case "d":
			re.WriteString(`(-?\d+)`)
		case "q":
			re.WriteString("(\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`)")
		case "w", "v":
			re.WriteString(`(.*?)`)
		default:
			re.WriteString(`([^\n]*?)`)
		}
		p.verbs = append(p.verbs, en[m[4]:m[5]])
	}
	re.WriteString(regexp.QuoteMeta(en[last:]) + `$`)
	p.re = regexp.MustCompile(re.String())
	return p
}

// Error is an error's text in the language in use. The errors stay English in the code (the CLI, the
// logs and the code that reads them take them so); the window and the notices pass them through here.
// The errors one wraps are translated too. What is not known, such as Docker's own answer, stays.
func Error(text string) string {
	if Lang() != Turkish || text == "" {
		return text
	}
	if t, ok := trErrors[text]; ok {
		return t
	}
	for _, p := range errorPatterns() {
		m := p.re.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		args := m[1:]
		for i, verb := range p.verbs {
			// A word alone in %s is a name, even one there is a Turkish for.
			if verb == "w" || verb == "v" || strings.Contains(args[i], " ") {
				args[i] = Error(args[i])
			}
		}
		next := 0
		return errorVerb.ReplaceAllStringFunc(p.tr, func(verb string) string {
			if verb == "%%" {
				return "%"
			}
			i := next
			if n := errorVerb.FindStringSubmatch(verb)[1]; n != "" {
				i = int(n[0] - '1')
			} else {
				next++
			}
			return args[i]
		})
	}
	// Several errors, a line for each.
	if strings.Contains(text, "\n") {
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			said := strings.TrimLeft(line, " ")
			lines[i] = line[:len(line)-len(said)] + Error(said)
		}
		return strings.Join(lines, "\n")
	}
	// "api: the image is gone": what comes before is a name or a step not known here.
	if head, rest, ok := strings.Cut(text, ": "); ok {
		if t, ok := trErrors[head]; ok {
			head = t
		}
		return head + ": " + Error(rest)
	}
	return text
}
