package config

import (
	"slices"
	"sort"
	"strconv"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/state"
)

// applyLocal puts what the Switch tab set for services over their entries in a rihtim.yaml read into
// doc; the file stays as it is. Given back are the services it had no entry for.
func applyLocal(doc *yaml.Node, local map[string]state.Local) map[string]bool {
	if len(local) == 0 || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	top := doc.Content[0]
	unalias(top, map[*yaml.Node]bool{})
	// Services of rihtim.yaml itself: one that is not there any more has nothing to set.
	own := !hasKey(doc, "compose")
	services := ownMapping(top, "services")
	names := make([]string, 0, len(local))
	for n := range local {
		names = append(names, n)
	}
	sort.Strings(names)
	added := map[string]bool{}
	for _, n := range names {
		if child(services, n) == nil {
			if own {
				continue
			}
			added[n] = true
		}
		applyTo(ownMapping(services, n), local[n])
	}
	return added
}

// applyTo puts l over a service's entry.
func applyTo(entry *yaml.Node, l state.Local) {
	if l.Switch != nil {
		setChild(entry, "switch", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(*l.Switch)})
	}
	if l.Port != nil {
		if *l.Port > 0 {
			setChild(entry, "local_port", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(*l.Port)})
		} else {
			dropChild(entry, "local_port")
		}
	}
	if len(l.Env) == 0 {
		return
	}
	env := ownMapping(entry, "host_env")
	keys := make([]string, 0, len(l.Env))
	for k := range l.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := l.Env[k]; v != nil {
			setChild(env, k, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: *v})
		} else {
			dropChild(env, k)
		}
	}
}

// unalias puts a copy of what each alias stands for in its place, so that a change of one service's
// entry is not one of another's. in are the anchors being copied: one within itself stays an alias,
// which the reader of the file refuses.
func unalias(n *yaml.Node, in map[*yaml.Node]bool) {
	for i, c := range n.Content {
		if c.Kind == yaml.AliasNode && c.Alias != nil && !in[c.Alias] {
			in[c.Alias] = true
			c = cloneNode(c.Alias)
			unalias(c, in)
			delete(in, n.Content[i].Alias)
			c.Anchor = ""
			n.Content[i] = c
			continue
		}
		unalias(c, in)
	}
}

func cloneNode(n *yaml.Node) *yaml.Node {
	out := *n
	out.Content = make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		out.Content[i] = cloneNode(c)
	}
	return &out
}

// ownMapping is the mapping under key, made when it is missing or empty.
func ownMapping(m *yaml.Node, key string) *yaml.Node {
	v := child(m, key)
	if v == nil || v.Tag == "!!null" {
		v = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setChild(m, key, v)
	}
	return v // when it is no mapping, the reader of the file says so
}

func setChild(m *yaml.Node, key string, v *yaml.Node) {
	if m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
}

func dropChild(m *yaml.Node, key string) {
	if m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = slices.Delete(m.Content, i, i+2)
			return
		}
	}
}
