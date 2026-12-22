package main

import (
	"strings"
	"testing"
)

func TestWireFormats(t *testing.T) {
	for _, tc := range []struct {
		s            schema
		body, expect string
	}{
		{schema{Schema: `{"type":"record","name":"Record","fields":[{"name":"name","type":"string"}]}`}, "\x06abc", `"abc"`},
		{schema{SchemaType: "PROTOBUF", Schema: `syntax="proto3";message Record { string name = 1; }`}, "\x00\x0a\x03abc", `"abc"`},
		{schema{SchemaType: "PROTOBUF", Schema: `syntax="proto3";message A{} message B {int32 id=1;}`}, "\x02\x02\x08\x2a", "42"},
	} {
		fn, err := compileSchema(t.Context(), tc.s)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fn([]byte(tc.body))
		if err != nil || !strings.Contains(got, tc.expect) {
			t.Errorf("%q %v", got, err)
		}
		if _, err := fn([]byte{255}); err == nil {
			t.Error("accepted truncated record")
		}
	}
}

// The registry shortens a reference inside the same namespace, and one type
// may be used several times.
func TestAvroReferencesInANamespace(t *testing.T) {
	inner := map[string]any{"type": "record", "name": "Inner", "namespace": "lab", "fields": []any{map[string]any{"name": "id", "type": "int"}}}
	for _, outer := range []string{
		`{"type":"record","name":"Outer","namespace":"lab","fields":[{"name":"obj","type":"Inner"},{"name":"again","type":"Inner"}]}`,
		`{"type":"record","name":"lab.Outer","fields":[{"name":"obj","type":["null","Inner"]},{"name":"again","type":"lab.Inner"}]}`,
		`{"type":"record","name":"Outer","namespace":"shop","fields":[{"name":"obj","type":"lab.Inner"},{"name":"again","type":{"type":"array","items":"lab.Inner"}}]}`,
	} {
		if _, err := compileSchema(t.Context(), schema{Schema: outer, Named: map[string]any{"lab.Inner": inner}}); err != nil {
			t.Errorf("%s: %v", outer, err)
		}
	}
	// The same short name in another namespace is another type.
	if _, err := compileSchema(t.Context(), schema{Schema: `{"type":"record","name":"Outer","namespace":"shop","fields":[{"name":"obj","type":"Inner"}]}`, Named: map[string]any{"lab.Inner": inner}}); err == nil {
		t.Error("resolved a type of another namespace")
	}
}
