package main

import (
	"encoding/json"
	"math"
	"math/big"
	"reflect"
	"testing"

	"github.com/linkedin/goavro/v2"
)

// What a schema decodes to must be the record's value, not a likeness of it.
func TestAvroValuesAreExact(t *testing.T) {
	for _, tc := range []struct {
		schema string
		value  any
		want   string
	}{
		{`{"type":"bytes","logicalType":"decimal","precision":10,"scale":2}`, big.NewRat(12345, 100), `123.45`},
		{`{"type":"bytes","logicalType":"decimal","precision":10,"scale":2}`, big.NewRat(-12345, 100), `-123.45`},
		{`{"type":"bytes","logicalType":"decimal","precision":30,"scale":3}`, new(big.Rat).SetFrac(big.NewInt(9007199254740993), big.NewInt(1000)), `9007199254740.993`},
		{`["null",{"type":"bytes","logicalType":"decimal","precision":10,"scale":2}]`, goavro.Union("bytes.decimal", big.NewRat(1, 4)), `{"bytes.decimal":0.25}`},
		{`"double"`, math.NaN(), `"NaN"`},
		{`"double"`, math.Inf(-1), `"-Infinity"`},
		{`"long"`, int64(9007199254740993), `9007199254740993`},
		{`"string"`, "ğ<&\"\\\n", `"ğ<&\"\\\n"`},
		{`"bytes"`, []byte{0, 200, 'a'}, `"\u0000Èa"`},
		{`{"type":"record","name":"R","fields":[{"name":"z","type":"long"},{"name":"a","type":{"type":"array","items":"double"}},{"name":"m","type":["null","string"]}]}`,
			map[string]any{"z": int64(1), "a": []any{0.1, math.Inf(1)}, "m": nil}, `{"z":1,"a":[0.1,"Infinity"],"m":null}`},
	} {
		codec, err := goavro.NewCodec(tc.schema)
		if err != nil {
			t.Fatal(err)
		}
		b, err := codec.BinaryFromNative(nil, tc.value)
		if err != nil {
			t.Fatal(tc.schema, err)
		}
		fn, err := compileSchema(t.Context(), schema{Schema: tc.schema})
		if err != nil {
			t.Fatal(err)
		}
		// The same bytes must read the same each time, or equal records differ.
		for range 20 {
			if got, err := fn(b); err != nil || got != tc.want {
				t.Fatalf("%s: got %s %v, want %s", tc.schema, got, err, tc.want)
			}
		}
	}
	fn, err := compileSchema(t.Context(), schema{Schema: `"string"`})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := fn([]byte("\x04\xff\xfe")); err == nil {
		t.Errorf("text that is not UTF-8 was replaced: %s", got)
	}
}

func TestProtobufHidesNothing(t *testing.T) {
	fn, err := compileSchema(t.Context(), schema{SchemaType: "PROTOBUF", Schema: `syntax="proto3";message A{int32 n=1;B b=2;repeated B list=3;map<string,B> m=4;} message B{int32 id=1;}`})
	if err != nil {
		t.Fatal(err)
	}
	// A zero is a value: it must be there to be read.
	if got, err := fn([]byte("\x00\x12\x00")); err != nil || !jsonEqual(got, `{"n":0,"b":{"id":0},"list":[],"m":{}}`) {
		t.Errorf("%s %v", got, err)
	}
	for name, body := range map[string]string{"top": "\x00\x28\x01", "nested": "\x00\x12\x02\x10\x01", "list": "\x00\x1a\x02\x10\x01", "map": "\x00\x22\x07\x0a\x01k\x12\x02\x10\x01"} {
		if got, err := fn([]byte(body)); err == nil {
			t.Errorf("%s: an unknown field was dropped silently: %s", name, got)
		}
	}
}

func TestJSONSchemaRefusesBrokenText(t *testing.T) {
	fn, err := compileSchema(t.Context(), schema{SchemaType: "JSON", Schema: `{}`})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := fn([]byte("\"a\xff\"")); err == nil {
		t.Errorf("text that is not UTF-8 was accepted: %q", got)
	}
}

func jsonEqual(a, b string) bool {
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}
