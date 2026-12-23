package lab

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// What resolving references may write: a small document can refer to itself into a huge one. An
// operation past it is listed with its schemas as the document writes them.
const (
	operationBudget = 256 << 10
	specBudget      = 8 << 20
)

type resolver struct {
	root any
	left int
}

func (r *resolver) pointer(ref string) (any, bool) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	path, err := url.PathUnescape(ref[2:])
	if err != nil {
		return nil, false
	}
	v := r.root
	for part := range strings.SplitSeq(path, "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch x := v.(type) {
		case map[string]any:
			var ok bool
			if v, ok = x[part]; !ok {
				return nil, false
			}
		case []any:
			n, err := strconv.Atoi(part)
			if err != nil || n < 0 || n >= len(x) {
				return nil, false
			}
			v = x[n]
		default:
			return nil, false
		}
	}
	return v, true
}

// deref follows v's own reference, not those inside it.
func (r *resolver) deref(v any) any {
	for range 8 {
		m, _ := v.(map[string]any)
		ref, ok := m["$ref"].(string)
		if !ok {
			return v
		}
		if v, ok = r.pointer(ref); !ok {
			return nil
		}
	}
	return nil
}

var errExpand = errors.New("the reference cannot be resolved, or resolves to too much")

// expand puts what is referred to in the place of each reference; one inside itself stays.
func (r *resolver) expand(v any, active map[string]bool, depth int) (any, error) {
	r.left -= 8
	if depth > 48 || r.left < 0 {
		return nil, errExpand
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
				return nil, errExpand
			}
			active[ref] = true
			resolved, err := r.expand(target, active, depth+1)
			delete(active, ref)
			if err != nil || len(x) == 1 {
				return resolved, err
			}
			if result, ok = resolved.(map[string]any); !ok {
				return nil, errExpand
			}
		}
		for k, item := range x {
			if k == "$ref" && isRef {
				continue
			}
			r.left -= len(k)
			if k == "example" || k == "examples" || k == "default" || k == "enum" {
				b, err := json.Marshal(item) // data: a $ref in it is not one
				if err != nil {
					return nil, err
				}
				r.left -= len(b)
				result[k] = item
				continue
			}
			value, err := r.expand(item, active, depth+1)
			if err != nil {
				return nil, err
			}
			result[k] = value
		}
		return result, nil
	case []any:
		result := make([]any, 0, len(x))
		for _, item := range x {
			value, err := r.expand(item, active, depth+1)
			if err != nil {
				return nil, err
			}
			result = append(result, value)
		}
		return result, nil
	case string:
		r.left -= len(x)
	}
	return v, nil
}

// operation is raw with its references resolved, or only those needed to list it when they cannot
// all be.
func (r *resolver) operation(raw map[string]any) any {
	total := r.left
	r.left = min(operationBudget, total)
	budget := r.left
	full, err := r.expand(raw, map[string]bool{}, 0)
	r.left = total - (budget - max(r.left, 0))
	if err == nil {
		return full
	}
	out := map[string]any{"summary": raw["summary"], "requestBody": r.deref(raw["requestBody"])}
	params, _ := raw["parameters"].([]any)
	list := []any{}
	for _, p := range params {
		if p = r.deref(p); p != nil {
			list = append(list, p)
		}
	}
	out["parameters"] = list
	answers, _ := raw["responses"].(map[string]any)
	responses := map[string]any{}
	for code, a := range answers {
		if a = r.deref(a); a != nil {
			responses[code] = a
		}
	}
	out["responses"] = responses
	return out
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
		if strings.HasSuffix(name, "+json") || name == "*/*" { // springdoc's default is */*
			return string(m.Schema)
		}
	}
	return ""
}

// readSpec lists the operations of an OpenAPI 3 or Swagger 2 document; false when text is not one.
func readSpec(text string) (Spec, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var root map[string]any
	if dec.Decode(&root) != nil {
		return Spec{}, false
	}
	paths, ok := root["paths"].(map[string]any)
	version, _ := root["openapi"].(string)
	base := ""
	if root["swagger"] == "2.0" {
		base, _ = root["basePath"].(string)
		base = strings.TrimSuffix(base, "/")
	} else if !strings.HasPrefix(version, "3.") {
		return Spec{}, false
	}
	if !ok {
		return Spec{}, false
	}
	spec := Spec{Operations: []Endpoint{}}
	r := &resolver{root, specBudget}
	names := make([]string, 0, len(paths))
	for p := range paths {
		names = append(names, p)
	}
	slices.Sort(names)
	for _, p := range names {
		item, _ := r.deref(paths[p]).(map[string]any)
		if !strings.HasPrefix(p, "/") {
			continue
		}
		shared, _ := item["parameters"].([]any)
		for _, method := range methods {
			raw, there := item[strings.ToLower(method)]
			if !there {
				continue
			}
			op, ok := raw.(map[string]any)
			if !ok {
				spec.Skipped++
				continue
			}
			// The path's parameters are the operation's too; its own come first.
			own, _ := op["parameters"].([]any)
			whole := map[string]any{}
			for k, v := range op {
				whole[k] = v
			}
			whole["parameters"] = slices.Concat(own, shared)
			e, err := endpointOf(r.operation(whole))
			if err != nil {
				spec.Skipped++
				continue
			}
			e.Method, e.Path = method, base+p
			spec.Operations = append(spec.Operations, e)
		}
	}
	return spec, true
}

func endpointOf(op any) (Endpoint, error) {
	data, err := json.Marshal(op)
	if err != nil {
		return Endpoint{}, err
	}
	var x struct {
		Summary     string
		Parameters  []Parameter
		RequestBody bodySchema
		Responses   map[string]struct {
			Schema  json.RawMessage
			Content map[string]mediaSchema
		}
	}
	if err := json.Unmarshal(data, &x); err != nil {
		return Endpoint{}, err
	}
	e := Endpoint{Summary: x.Summary, BodySchema: schemaText(nil, x.RequestBody), Responses: map[string]string{}, Parameters: []Parameter{}}
	for code, a := range x.Responses {
		e.Responses[code] = schemaText(a.Schema, bodySchema{a.Content})
	}
	seen := map[string]bool{}
	for _, p := range x.Parameters {
		if p.In == "body" && e.BodySchema == "" { // Swagger 2
			e.BodySchema = string(p.Schema)
		}
		key := p.In + "\x00" + p.Name
		if p.Name == "" || seen[key] || (p.In != "path" && p.In != "query" && p.In != "header") {
			continue
		}
		seen[key] = true
		e.Parameters = append(e.Parameters, p)
	}
	return e, nil
}
