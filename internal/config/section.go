package config

import (
	"errors"
	"fmt"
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
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(text), &node); err != nil {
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
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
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
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	enc.Close()
	return ReplaceSection(data, buf.String(), entry...)
}
