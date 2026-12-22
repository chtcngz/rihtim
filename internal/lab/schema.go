package lab

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Bound expansion across the entire document, including repeated references.
type resolver struct {
	root any
	left int
}

func (r *resolver) pointer(ref string) (any, bool) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	path, e := url.PathUnescape(ref[2:])
	if e != nil {
		return nil, false
	}
	v := r.root
	for _, part := range strings.Split(path, "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch x := v.(type) {
		case map[string]any:
			var ok bool
			v, ok = x[part]
			if !ok {
				return nil, false
			}
		case []any:
			n, e := strconv.Atoi(part)
			if e != nil || n < 0 || n >= len(x) {
				return nil, false
			}
			v = x[n]
		default:
			return nil, false
		}
	}
	return v, true
}
func (r *resolver) expand(v any, active map[string]bool, depth int) (any, error) {
	r.left -= 8
	if depth > 48 || r.left < 0 {
		return nil, errors.New("OpenAPI schema expansion limit exceeded")
	}
	switch x := v.(type) {
	case map[string]any:
		result := map[string]any{}
		ref, isRef := x["$ref"].(string)
		if isRef {
			if active[ref] {
				return map[string]any{"$ref": ref, "x-rihtim-recursive": true}, nil
			}
			target, ok := r.pointer(ref)
			if !ok {
				return nil, errors.New("unresolved or external OpenAPI reference")
			}
			active[ref] = true
			resolved, e := r.expand(target, active, depth+1)
			delete(active, ref)
			if e != nil {
				return nil, e
			}
			if len(x) == 1 {
				return resolved, nil
			}
			result, ok = resolved.(map[string]any)
			if !ok {
				return nil, errors.New("invalid reference siblings")
			}
		}
		for k, item := range x {
			if k == "$ref" && isRef {
				continue
			}
			r.left -= len(k)
			if k == "example" || k == "examples" || k == "default" || k == "enum" {
				b, e := json.Marshal(item)
				if e != nil {
					return nil, e
				}
				r.left -= len(b)
				result[k] = item
			} else {
				value, e := r.expand(item, active, depth+1)
				if e != nil {
					return nil, e
				}
				result[k] = value
			}
		}
		return result, nil
	case []any:
		result := make([]any, 0, len(x))
		for _, item := range x {
			value, e := r.expand(item, active, depth+1)
			if e != nil {
				return nil, e
			}
			result = append(result, value)
		}
		return result, nil
	case string:
		r.left -= len(x)
	}
	return v, nil
}
func expandPaths(doc string) ([]byte, error) {
	dec := json.NewDecoder(strings.NewReader(doc))
	dec.UseNumber()
	var root map[string]any
	if dec.Decode(&root) != nil {
		return nil, errors.New("invalid OpenAPI JSON")
	}
	r := resolver{root, 4 << 20}
	paths, e := r.expand(root["paths"], map[string]bool{}, 0)
	if e != nil {
		return nil, e
	}
	if r.left < 0 {
		return nil, errors.New("OpenAPI schema too large")
	}
	return json.Marshal(paths)
}

type mediaSchema struct{ Schema json.RawMessage }
type bodySchema struct{ Content map[string]mediaSchema }

func schemaText(schema json.RawMessage, body bodySchema) string {
	if len(schema) > 0 {
		return string(schema)
	}
	if m, ok := body.Content["application/json"]; ok {
		return string(m.Schema)
	}
	for name, m := range body.Content {
		if strings.HasSuffix(name, "+json") {
			return string(m.Schema)
		}
	}
	return ""
}
