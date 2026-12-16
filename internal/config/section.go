package config

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// A section is one entry of a YAML document's mapping, its key included: services.api, gateway.
// It is cut out and put back as lines, so the rest of the file (comments, order, spacing) stays as
// the developer wrote it.

// ErrNoSection: the document has no such entry.
var ErrNoSection = errors.New("not in the file")

type span struct {
	start, end int // 0-based lines, end exclusive
	indent     int
}

// Section is the entry at path (keys from the document's top), unindented, with its key line.
func Section(data []byte, path ...string) (string, error) {
	lines := splitLines(data)
	sp, err := findSection(data, lines, path)
	if err != nil {
		return "", err
	}
	out := make([]string, 0, sp.end-sp.start)
	for _, l := range lines[sp.start:sp.end] {
		out = append(out, dedent(l, sp.indent))
	}
	return strings.Join(out, "\n") + "\n", nil
}

// ReplaceSection puts text (one entry, key included, as Section gives it) in place of the entry at
// path. An entry missing is added at the end of its parent; a missing top-level parent is not.
func ReplaceSection(data []byte, text string, path ...string) ([]byte, error) {
	if len(path) == 0 {
		return nil, errors.New("no section")
	}
	key := path[len(path)-1]
	node, err := ParseSection(data, text)
	if err != nil {
		return nil, err
	}
	if len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode || len(node.Content[0].Content) != 2 {
		return nil, fmt.Errorf("give one entry: %s: and what is under it", key)
	}
	if got := node.Content[0].Content[0].Value; got != key {
		return nil, fmt.Errorf("the entry is %s: here; it cannot be renamed to %s (rename it in the whole file)", key, got)
	}
	lines := splitLines(data)
	newLines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	sp, err := findSection(data, lines, path)
	if errors.Is(err, ErrNoSection) {
		sp, err = appendPoint(data, lines, path)
		if errors.Is(err, ErrNoSection) && len(path) == 2 && !HasSection(data, path[0]) {
			// services: itself is missing: it goes at the end, with the entry under it.
			if len(strings.TrimSpace(string(data))) == 0 {
				lines = nil
			}
			lines = append(lines, path[0]+":")
			sp, err = span{start: len(lines), end: len(lines), indent: 2}, nil
		}
	}
	if err != nil {
		return nil, err
	}
	pad := strings.Repeat(" ", sp.indent)
	for i, l := range newLines {
		if strings.TrimSpace(l) != "" {
			newLines[i] = pad + l
		}
	}
	out := append(append(append([]string{}, lines[:sp.start]...), newLines...), lines[sp.end:]...)
	return []byte(strings.Join(out, "\n") + "\n"), nil
}

func splitLines(data []byte) []string {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.Split(strings.TrimRight(s, "\n"), "\n")
}

func dedent(l string, n int) string {
	i := 0
	for i < n && i < len(l) && l[i] == ' ' {
		i++
	}
	return l[i:]
}

func root(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the document is not a mapping")
	}
	return doc.Content[0], nil
}

// findSection: the lines of the entry at path, from its key to the line before the next key at
// its level or above; comment and blank lines at its end go with what follows.
func findSection(data []byte, lines []string, path []string) (span, error) {
	m, err := root(data)
	if err != nil {
		return span{}, err
	}
	next := len(lines) + 1 // 1-based line of the first key after the entry, at any level above
	var key *yaml.Node
	for depth, p := range path {
		if m.Kind != yaml.MappingNode {
			return span{}, fmt.Errorf("%s is not a mapping", strings.Join(path[:depth], "."))
		}
		if m.Style&yaml.FlowStyle != 0 {
			return span{}, fmt.Errorf("%s is written on one line ({...}): edit it in the file", strings.Join(path[:depth], "."))
		}
		found := -1
		for i := 0; i < len(m.Content); i += 2 {
			if m.Content[i].Value == p {
				found = i
				break
			}
		}
		if found < 0 {
			return span{}, fmt.Errorf("%s: %w", strings.Join(path[:depth+1], "."), ErrNoSection)
		}
		if found+2 < len(m.Content) {
			next = m.Content[found+2].Line
		}
		key, m = m.Content[found], m.Content[found+1]
	}
	if m.Style&yaml.FlowStyle != 0 && m.Line != key.Line {
		return span{}, fmt.Errorf("%s is written in {...}: edit it in the file", strings.Join(path, "."))
	}
	sp := span{start: key.Line - 1, end: next - 1, indent: key.Column - 1}
	if sp.end > len(lines) {
		sp.end = len(lines)
	}
	for sp.end > sp.start+1 {
		l := lines[sp.end-1]
		t := strings.TrimSpace(l)
		if t == "" || (strings.HasPrefix(t, "#") && len(l)-len(strings.TrimLeft(l, " ")) <= sp.indent) {
			sp.end--
			continue
		}
		break
	}
	return sp, nil
}

// appendPoint: where a new last entry of path's parent goes (an empty span), at the indentation of
// its siblings.
func appendPoint(data []byte, lines []string, path []string) (span, error) {
	if len(path) == 1 {
		return span{start: len(lines), end: len(lines)}, nil
	}
	parent, err := findSection(data, lines, path[:len(path)-1])
	if err != nil {
		return span{}, err
	}
	m, _ := root(data)
	for _, p := range path[:len(path)-1] {
		for i := 0; i < len(m.Content); i += 2 {
			if m.Content[i].Value == p {
				m = m.Content[i+1]
				break
			}
		}
	}
	indent := parent.indent + 2
	if m.Kind == yaml.MappingNode && len(m.Content) > 0 {
		indent = m.Content[0].Column - 1
	} else if m.Kind == yaml.MappingNode || m.Tag == "!!null" {
		// "services: {}" or "services:" with nothing under it: the key line takes the entries.
		lines[parent.start] = strings.TrimRight(strings.TrimSuffix(strings.TrimSpace(lines[parent.start]), "{}"), " ")
		lines[parent.start] = strings.Repeat(" ", parent.indent) + lines[parent.start]
	}
	return span{start: parent.end, end: parent.end, indent: indent}, nil
}

// HasSection tells whether the document has the entry.
func HasSection(data []byte, path ...string) bool {
	_, err := findSection(data, splitLines(data), path)
	return err == nil
}

// AppendItem adds item to the list under the entry at entry (services.api), at the keys list
// (compose, volumes), making the keys it lacks. The entry is written anew by the YAML encoder (its
// comments kept); the rest of the file stays as it is. An item already there is not added twice.
func AppendItem(data []byte, entry []string, list []string, item string) ([]byte, error) {
	text, err := Section(data, entry...)
	if err != nil {
		return nil, err
	}
	doc, err := ParseSection(data, text)
	if err != nil {
		return nil, err
	}
	m := doc.Content[0].Content[1]
	if m.Kind == yaml.ScalarNode && (m.Tag == "!!null" || m.Value == "") {
		*m = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	for i, key := range list {
		if m.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s is not a mapping", strings.Join(append(entry, list[:i]...), "."))
		}
		var child *yaml.Node
		for j := 0; j < len(m.Content); j += 2 {
			if m.Content[j].Value == key {
				child = m.Content[j+1]
			}
		}
		if child == nil || (child.Kind == yaml.ScalarNode && child.Tag == "!!null") {
			kind, tag := yaml.MappingNode, "!!map"
			if i == len(list)-1 {
				kind, tag = yaml.SequenceNode, "!!seq"
			}
			if child == nil {
				child = &yaml.Node{}
				m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, child)
			}
			*child = yaml.Node{Kind: kind, Tag: tag}
		}
		m = child
	}
	if m.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%s is not a list", strings.Join(append(entry, list...), "."))
	}
	for _, n := range m.Content {
		if n.Value == item {
			return data, nil
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: item})
	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	enc.Close()
	return ReplaceSection(data, buf.String(), entry...)
}

// AppendServiceItem adds item to the list key (volumes, env_file) of the service's entry of a
// compose file, as lines: the rest of the file stays as it is, anchors and comments included. A
// key the service lacks is added at its end; a single value (env_file: x) becomes a list.
func AppendServiceItem(data []byte, service, key, item string) ([]byte, error) {
	lines := splitLines(data)
	sp, err := findSection(data, lines, []string{"services", service})
	if err != nil {
		return nil, err
	}
	m, err := root(data)
	if err != nil {
		return nil, err
	}
	svc := child(child(m, "services"), service)
	if svc == nil || (svc.Kind != yaml.MappingNode && svc.Tag != "!!null") {
		return nil, fmt.Errorf("services.%s is not a mapping", service)
	}
	if svc.Style&yaml.FlowStyle != 0 {
		return nil, fmt.Errorf("services.%s is written in {...}: edit it in the file", service)
	}
	quoted := yamlScalar(item)
	insert := func(at int, add ...string) []byte {
		out := append(append(append([]string{}, lines[:at]...), add...), lines[at:]...)
		return []byte(strings.Join(out, "\n") + "\n")
	}
	indent := sp.indent + 2
	if svc.Kind == yaml.MappingNode && len(svc.Content) > 0 {
		indent = svc.Content[0].Column - 1
	}
	pad := strings.Repeat(" ", indent)
	var keyNode, val *yaml.Node
	next := sp.end // the line after the key's value: the next key of the service, or its end
	if svc.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(svc.Content); i += 2 {
			if svc.Content[i].Value == key {
				keyNode, val = svc.Content[i], svc.Content[i+1]
				if i+2 < len(svc.Content) {
					next = svc.Content[i+2].Line - 1
				}
			}
		}
	}
	if keyNode == nil {
		if svc.Kind != yaml.MappingNode {
			// "api:" with nothing under it.
			lines[sp.start] = strings.TrimRight(lines[sp.start], " ")
		}
		return insert(sp.end, pad+key+":", pad+"  - "+quoted), nil
	}
	if val.Kind == yaml.AliasNode {
		return nil, fmt.Errorf("services.%s.%s is an alias (*%s): edit it in the file", service, key, val.Value)
	}
	switch val.Kind {
	case yaml.SequenceNode:
		for _, x := range val.Content {
			if x.Value == item {
				return data, nil
			}
		}
		if val.Style&yaml.FlowStyle != 0 {
			if val.Line != keyNode.Line {
				return nil, fmt.Errorf("services.%s.%s is written in [...] over lines: edit it in the file", service, key)
			}
			l := lines[val.Line-1]
			end := strings.LastIndex(l, "]")
			if end < 0 {
				return nil, fmt.Errorf("services.%s.%s: no ] on its line", service, key)
			}
			sep := ", "
			if len(val.Content) == 0 {
				sep = ""
			}
			lines[val.Line-1] = l[:end] + sep + quoted + l[end:]
			return []byte(strings.Join(lines, "\n") + "\n"), nil
		}
		if len(val.Content) == 0 {
			return nil, fmt.Errorf("services.%s.%s is empty in an unusual way: edit it in the file", service, key)
		}
		dash := strings.Repeat(" ", val.Content[0].Column-3)
		// After the list's last line: before the next key, blank and comment lines at its end left after.
		at := next
		for at > val.Content[len(val.Content)-1].Line {
			t := strings.TrimSpace(lines[at-1])
			if t == "" || strings.HasPrefix(t, "#") {
				at--
				continue
			}
			break
		}
		return insert(at, dash+"- "+quoted), nil
	case yaml.ScalarNode:
		if val.Tag == "!!null" {
			lines[keyNode.Line-1] = strings.Repeat(" ", keyNode.Column-1) + key + ":"
			return insert(keyNode.Line, pad+"  - "+quoted), nil
		}
		if val.Line != keyNode.Line {
			return nil, fmt.Errorf("services.%s.%s: edit it in the file", service, key)
		}
		lines[keyNode.Line-1] = strings.Repeat(" ", keyNode.Column-1) + key + ":"
		return insert(keyNode.Line, pad+"  - "+yamlScalar(val.Value), pad+"  - "+quoted), nil
	}
	return nil, fmt.Errorf("services.%s.%s is not a list", service, key)
}

func child(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// yamlScalar is s as a YAML scalar, quoted only when it has to be.
func yamlScalar(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil {
		return strconvQuote(s)
	}
	return strings.TrimSpace(string(out))
}

func strconvQuote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

// anchorsKey holds, at the top of a section's text, the anchors of the file it comes from.
const anchorsKey = "__rihtim_file_anchors__"

// ParseSection reads text, an entry cut out of data (as Section gives it), with the anchors data
// defines in reach: an entry may use one written elsewhere in its file (<<: *infra-env), which the
// entry alone does not have. The node is text's document, its aliases resolved.
func ParseSection(data []byte, text string) (*yaml.Node, error) {
	var doc yaml.Node
	err := yaml.Unmarshal([]byte(text), &doc)
	if err == nil || !strings.Contains(err.Error(), "unknown anchor") {
		return &doc, err
	}
	var file yaml.Node
	if yaml.Unmarshal(data, &file) != nil {
		return nil, err
	}
	var anchored []*yaml.Node
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n == nil || n.Kind == yaml.AliasNode {
			return
		}
		if n.Anchor != "" {
			anchored = append(anchored, n)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(&file)
	if len(anchored) == 0 {
		return nil, err
	}
	pre := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: anchorsKey},
		{Kind: yaml.SequenceNode, Tag: "!!seq", Content: anchored},
	}}
	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if enc.Encode(pre) != nil || enc.Close() != nil {
		return nil, err
	}
	prefix := buf.String()
	var with yaml.Node
	if werr := yaml.Unmarshal([]byte(prefix+text), &with); werr != nil {
		if strings.Contains(werr.Error(), "unknown anchor") {
			return nil, err // one the file does not have either: said with text's own line numbers
		}
		return nil, shiftLines(werr, strings.Count(prefix, "\n"))
	}
	if len(with.Content) != 1 || with.Content[0].Kind != yaml.MappingNode || len(with.Content[0].Content) < 2 {
		return nil, err
	}
	m := with.Content[0]
	m.Content = m.Content[2:]
	return &with, nil
}

var lineRe = regexp.MustCompile(`line (\d+)`)

// shiftLines takes n off the line numbers of a YAML error.
func shiftLines(err error, n int) error {
	msg := lineRe.ReplaceAllStringFunc(err.Error(), func(s string) string {
		v, _ := strconv.Atoi(strings.TrimPrefix(s, "line "))
		if v > n {
			v -= n
		}
		return "line " + strconv.Itoa(v)
	})
	return errors.New(msg)
}
