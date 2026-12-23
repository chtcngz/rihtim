package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"unicode/utf8"
)

// goavro's JSON has the fields in a new random order each time, a decimal as
// its raw bytes, NaN as null, an infinity as 1e999, and replaces what is not
// UTF-8. Its native values are exact, so those are written, in schema order;
// its JSON only supplies the plain form of dates and bytes.
func avroJSON(textual []byte, native any, rank map[string]int) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(textual))
	dec.UseNumber()
	var plain any
	if err := dec.Decode(&plain); err != nil {
		return "", err
	}
	var out strings.Builder
	if err := writeAvro(&out, plain, native, rank); err != nil {
		return "", err
	}
	return out.String(), nil
}

// fieldRank numbers the field names as the schema first writes them.
func fieldRank(v any, rank map[string]int) {
	switch x := v.(type) {
	case []any:
		for _, child := range x {
			fieldRank(child, rank)
		}
	case map[string]any:
		if fields, ok := x["fields"].([]any); ok {
			for _, f := range fields {
				if field, ok := f.(map[string]any); ok {
					name, _ := field["name"].(string)
					if _, seen := rank[name]; !seen {
						rank[name] = len(rank)
					}
				}
			}
			fieldRank(fields, rank)
		}
		for _, k := range []string{"type", "items", "values"} {
			fieldRank(x[k], rank)
		}
	}
}

var errAvroText = errors.New("Avro value cannot be shown as JSON; inspect raw bytes")

func quoteJSON(out *strings.Builder, s string) error {
	if !utf8.ValidString(s) {
		return errors.New("text is not valid UTF-8; inspect raw bytes")
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	out.Write(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
	return nil
}

func writeAvro(out *strings.Builder, plain, native any, rank map[string]int) error {
	switch v := native.(type) {
	case map[string]any:
		fields, ok := plain.(map[string]any)
		if !ok || len(fields) != len(v) {
			return errAvroText
		}
		names := slices.SortedFunc(maps.Keys(v), func(a, b string) int {
			i, known := rank[a]
			j, other := rank[b]
			switch {
			case known && other:
				return i - j
			case known != other:
				if known {
					return -1
				}
				return 1
			}
			return strings.Compare(a, b)
		})
		out.WriteByte('{')
		for n, name := range names {
			child, ok := fields[name]
			if !ok {
				return errAvroText
			}
			if n > 0 {
				out.WriteByte(',')
			}
			if err := quoteJSON(out, name); err != nil {
				return err
			}
			out.WriteByte(':')
			if err := writeAvro(out, child, v[name], rank); err != nil {
				return err
			}
		}
		out.WriteByte('}')
		return nil
	case []any:
		items, ok := plain.([]any)
		if !ok || len(items) != len(v) {
			return errAvroText
		}
		out.WriteByte('[')
		for n := range v {
			if n > 0 {
				out.WriteByte(',')
			}
			if err := writeAvro(out, items[n], v[n], rank); err != nil {
				return err
			}
		}
		out.WriteByte(']')
		return nil
	}
	switch v := native.(type) {
	case *big.Rat:
		digits, exact := v.FloatPrec()
		if !exact {
			return errAvroText
		}
		out.WriteString(v.FloatString(digits))
		return nil
	case float32:
		if special := notFinite(float64(v)); special != "" {
			return quoteJSON(out, special)
		}
	case float64:
		if special := notFinite(v); special != "" {
			return quoteJSON(out, special)
		}
	case string:
		return quoteJSON(out, v)
	}
	switch v := plain.(type) {
	case json.Number:
		out.WriteString(v.String())
	case string:
		return quoteJSON(out, v)
	case bool:
		if v {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case nil:
		out.WriteString("null")
	default:
		return errAvroText
	}
	return nil
}

func notFinite(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "Infinity"
	case math.IsInf(v, -1):
		return "-Infinity"
	}
	return ""
}
