package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/bufbuild/protocompile"
	"github.com/linkedin/goavro/v2"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protopath"
	"google.golang.org/protobuf/reflect/protorange"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// Define a named type only at its first use, leaving subsequent references
// to the name intact. Do not rewrite field names, docs or default values.
// A name without a dot belongs to the enclosing namespace.
func inlineAvro(v any, ns string, refs map[string]any) any {
	switch x := v.(type) {
	case string:
		full := x
		if ns != "" && !strings.Contains(x, ".") {
			if _, ok := refs[ns+"."+x]; ok {
				full = ns + "." + x
			}
		}
		if def, ok := refs[full]; ok {
			delete(refs, full)
			return inlineAvro(def, ns, refs)
		}
	case []any:
		for i := range x {
			x[i] = inlineAvro(x[i], ns, refs)
		}
	case map[string]any:
		if name, ok := x["name"].(string); ok && x["type"] != nil {
			if own, ok := x["namespace"].(string); ok {
				ns = own
			}
			if i := strings.LastIndex(name, "."); i > 0 {
				ns = name[:i]
			}
		}
		for _, k := range []string{"type", "items", "values", "fields"} {
			if child, ok := x[k]; ok {
				x[k] = inlineAvro(child, ns, refs)
			}
		}
	}
	return v
}

func compileSchema(ctx context.Context, s schema) (decoder, error) {
	switch s.SchemaType {
	case "", "AVRO":
		if len(s.Named) > 0 {
			var v any
			if err := json.Unmarshal([]byte(s.Schema), &v); err != nil {
				return nil, err
			}
			v = inlineAvro(v, "", s.Named)
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			s.Schema = string(raw)
		}
		codec, err := goavro.NewCodec(s.Schema)
		if err != nil {
			return nil, err
		}
		var parsed any
		if err := json.Unmarshal([]byte(s.Schema), &parsed); err != nil {
			return nil, err
		}
		rank := map[string]int{}
		fieldRank(parsed, rank)
		return func(b []byte) (string, error) {
			v, rest, err := codec.NativeFromBinary(b)
			if err != nil {
				return "", err
			}
			if len(rest) > 0 {
				return "", errors.New("unexpected trailing Avro bytes")
			}
			out, err := codec.TextualFromNative(nil, v)
			if err != nil {
				return "", err
			}
			return avroJSON(out, v, rank)
		}, nil
	case "JSON":
		return func(b []byte) (string, error) {
			if !json.Valid(b) || !utf8.Valid(b) {
				return "", errors.New("invalid JSON")
			}
			return string(b), nil
		}, nil
	case "PROTOBUF":
		// Restrict imports to the registry response and built-in types.
		if s.Files == nil {
			s.Files = map[string]string{}
		}
		s.Files["record.proto"] = s.Schema
		source := &protocompile.SourceResolver{Accessor: protocompile.SourceAccessorFromMap(s.Files)}
		compiler := protocompile.Compiler{Resolver: protocompile.WithStandardImports(source)}
		files, err := compiler.Compile(ctx, "record.proto")
		if err != nil {
			return nil, err
		}
		return func(data []byte) (string, error) {
			desc, b, err := messageType(files[0].Messages(), data)
			if err != nil {
				return "", err
			}
			msg := dynamicpb.NewMessage(desc)
			if err := proto.Unmarshal(b, msg); err != nil {
				return "", err
			}
			// A field the schema does not know is data that would be missing here.
			if err := protorange.Range(msg, func(v protopath.Values) error {
				if m, ok := v.Index(-1).Value.Interface().(protoreflect.Message); ok && len(m.GetUnknown()) != 0 {
					return errors.New("unknown Protobuf fields; inspect raw bytes")
				}
				return nil
			}); err != nil {
				return "", err
			}
			// Zeros are values too, as in Confluent's own console consumer.
			out, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(msg)
			return string(out), err
		}, nil
	default:
		return nil, fmt.Errorf("unsupported schema type %q", s.SchemaType)
	}
}

// Confluent Protobuf framing encodes nested message indexes as signed
// varints, with the single first descriptor represented by a zero byte.
func messageType(list protoreflect.MessageDescriptors, b []byte) (protoreflect.MessageDescriptor, []byte, error) {
	n, k := binary.Varint(b)
	if k <= 0 || n < 0 || n > 64 {
		return nil, nil, errors.New("invalid Protobuf index count")
	}
	b = b[k:]
	if n == 0 && list.Len() > 0 {
		return list.Get(0), b, nil
	}
	var desc protoreflect.MessageDescriptor
	for i := int64(0); i < n; i++ {
		idx, k := binary.Varint(b)
		if k <= 0 || idx < 0 || idx >= int64(list.Len()) {
			return nil, nil, errors.New("invalid Protobuf message index")
		}
		desc = list.Get(int(idx))
		list = desc.Messages()
		b = b[k:]
	}
	if desc == nil {
		return nil, nil, errors.New("missing Protobuf descriptor")
	}
	return desc, b, nil
}
