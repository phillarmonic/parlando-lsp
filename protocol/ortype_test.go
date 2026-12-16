package protocol_test

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol"
)

type sampleEnum string

const sampleEnumOne sampleEnum = "one"

type alpha struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type beta struct {
	Kind  string `json:"kind"`
	Value int    `json:"value"`
}

type nullArm struct{}

func (nullArm) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Null)
}

func (*nullArm) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != jsontext.KindNull {
		return errors.New("expected null")
	}
	_, err := dec.ReadToken()
	return err
}

type sampleOr struct {
	Value any
}

func sampleMatchers() []protocol.Matcher {
	return []protocol.Matcher{
		func(v jsontext.Value) int {
			return protocol.MatchObject(v, &protocol.Shape{
				Required: []string{"kind", "name"},
				Literals: map[string]string{"kind": "alpha"},
			})
		},
		func(v jsontext.Value) int {
			return protocol.MatchObject(v, &protocol.Shape{
				Required: []string{"kind", "value"},
				Literals: map[string]string{"kind": "beta"},
			})
		},
		func(v jsontext.Value) int {
			return protocol.MatchEnum(v, protocol.MatchString, []sampleEnum{sampleEnumOne})
		},
		protocol.MatchInteger,
		func(v jsontext.Value) int {
			return protocol.MatchArray(v, protocol.MatchString)
		},
		protocol.MatchNull,
	}
}

func (o sampleOr) MarshalJSONTo(enc *jsontext.Encoder) error {
	switch o.Value.(type) {
	case alpha, beta, sampleEnum, int, []string, nullArm:
		return json.MarshalEncode(enc, o.Value)
	default:
		return &protocol.VariantError{Type: "sampleOr", Value: o.Value}
	}
}

func (o *sampleOr) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	members := []string{"alpha", "beta", "sampleEnum", "int", "[]string", "nullArm"}
	index, matchErr := protocol.ResolveVariant(raw, "sampleOr", members, sampleMatchers()...)
	if matchErr != nil {
		return matchErr
	}
	switch index {
	case 0:
		var value alpha
		if decodeErr := json.Unmarshal(raw, &value, dec.Options()); decodeErr != nil {
			return &protocol.VariantError{Type: "sampleOr", Member: "alpha", Members: []string{"alpha"}, Cause: decodeErr}
		}
		o.Value = value
	case 1:
		var value beta
		if decodeErr := json.Unmarshal(raw, &value, dec.Options()); decodeErr != nil {
			return &protocol.VariantError{Type: "sampleOr", Member: "beta", Members: []string{"beta"}, Cause: decodeErr}
		}
		o.Value = value
	case 2:
		var value sampleEnum
		if decodeErr := json.Unmarshal(raw, &value, dec.Options()); decodeErr != nil {
			return &protocol.VariantError{Type: "sampleOr", Member: "sampleEnum", Members: []string{"sampleEnum"}, Cause: decodeErr}
		}
		o.Value = value
	case 3:
		var value int
		if decodeErr := json.Unmarshal(raw, &value, dec.Options()); decodeErr != nil {
			return &protocol.VariantError{Type: "sampleOr", Member: "int", Members: []string{"int"}, Cause: decodeErr}
		}
		o.Value = value
	case 4:
		var value []string
		if decodeErr := json.Unmarshal(raw, &value, dec.Options()); decodeErr != nil {
			return &protocol.VariantError{Type: "sampleOr", Member: "[]string", Members: []string{"[]string"}, Cause: decodeErr}
		}
		o.Value = value
	case 5:
		var value nullArm
		if decodeErr := json.Unmarshal(raw, &value, dec.Options()); decodeErr != nil {
			return &protocol.VariantError{Type: "sampleOr", Member: "nullArm", Members: []string{"nullArm"}, Cause: decodeErr}
		}
		o.Value = value
	}
	return nil
}

func TestOrTypeDecodesEveryRegisteredShape(t *testing.T) {
	tests := []struct {
		check func(t *testing.T, value any)
		name  string
		input string
	}{
		{
			name:  "alpha object",
			input: `{"kind":"alpha","name":"n"}`,
			check: func(t *testing.T, value any) {
				if got, ok := value.(alpha); !ok || got.Name != "n" {
					t.Errorf("value = %#v, want alpha", value)
				}
			},
		},
		{
			name:  "beta object",
			input: `{"kind":"beta","value":7}`,
			check: func(t *testing.T, value any) {
				if got, ok := value.(beta); !ok || got.Value != 7 {
					t.Errorf("value = %#v, want beta", value)
				}
			},
		},
		{
			name:  "known enum",
			input: `"one"`,
			check: func(t *testing.T, value any) {
				if got, ok := value.(sampleEnum); !ok || got != sampleEnumOne {
					t.Errorf("value = %#v, want sampleEnumOne", value)
				}
			},
		},
		{
			name:  "custom enum",
			input: `"custom"`,
			check: func(t *testing.T, value any) {
				if got, ok := value.(sampleEnum); !ok || got != sampleEnum("custom") {
					t.Errorf("value = %#v, want custom enum", value)
				}
			},
		},
		{
			name:  "integer",
			input: `42`,
			check: func(t *testing.T, value any) {
				if got, ok := value.(int); !ok || got != 42 {
					t.Errorf("value = %#v, want int 42", value)
				}
			},
		},
		{
			name:  "array",
			input: `["a","b"]`,
			check: func(t *testing.T, value any) {
				got, ok := value.([]string)
				if !ok || len(got) != 2 || got[0] != "a" || got[1] != "b" {
					t.Errorf("value = %#v, want [a b]", value)
				}
			},
		},
		{
			name:  "null",
			input: `null`,
			check: func(t *testing.T, value any) {
				if _, ok := value.(nullArm); !ok {
					t.Errorf("value = %#v, want nullArm", value)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var union sampleOr
			if err := json.Unmarshal([]byte(tt.input), &union); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			tt.check(t, union.Value)
		})
	}
}

func TestOrTypeRejectsWrongShapesAndEncodesCanonically(t *testing.T) {
	for _, input := range []string{`true`, `{"kind":"alpha"}`, `{"kind":"other","name":"n"}`} {
		var union sampleOr
		err := json.Unmarshal([]byte(input), &union)
		variant, ok := errors.AsType[*protocol.VariantError](err)
		if !ok {
			t.Errorf("Unmarshal(%s) error = %v, want VariantError", input, err)
			continue
		}
		if variant.Type != "sampleOr" {
			t.Errorf("VariantError.Type = %q", variant.Type)
		}
	}

	var union sampleOr
	if err := json.Unmarshal([]byte(`{ "kind" : "alpha", "name" : "n" }`), &union); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(union)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"kind":"alpha","name":"n"}` {
		t.Errorf("canonical re-encode = %s", encoded)
	}

	_, err = json.Marshal(sampleOr{Value: 3.5})
	variant, ok := errors.AsType[*protocol.VariantError](err)
	if !ok || variant.Type != "sampleOr" {
		t.Errorf("Marshal disallowed variant error = %v", err)
	}
	if _, err := json.Marshal(sampleOr{}); err == nil {
		t.Error("Marshal empty union succeeded")
	}
}

func TestResolveVariantReportsAmbiguousAndMissingMembers(t *testing.T) {
	ambiguousError := func(jsontext.Value) int { return protocol.KindMatch }
	otherError := func(jsontext.Value) int { return protocol.KindMatch }
	index, err := protocol.ResolveVariant(jsontext.Value(`true`), "AmbiguousType", []string{"First", "Second"}, ambiguousError, otherError)
	if index != -1 {
		t.Fatalf("ResolveVariant index = %d, want -1", index)
	}
	variant, ok := errors.AsType[*protocol.VariantError](err)
	if !ok {
		t.Fatalf("ResolveVariant error = %v, want *protocol.VariantError", err)
	}
	if variant.Type != "AmbiguousType" || !variant.Ambiguous || len(variant.Members) != 2 {
		t.Fatalf("ambiguous VariantError = %+v", variant)
	}
	if variant.Member != "First, Second" {
		t.Errorf("ambiguous Member = %q, want both members", variant.Member)
	}
	for _, want := range []string{"AmbiguousType", "First", "Second"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ambiguous error %q does not name %q", err, want)
		}
	}

	index, err = protocol.ResolveVariant(jsontext.Value(`true`), "MissingType", []string{"Text", "Number"}, protocol.MatchString, protocol.MatchInteger)
	if index != -1 {
		t.Fatalf("no-match ResolveVariant index = %d, want -1", index)
	}
	variant, ok = errors.AsType[*protocol.VariantError](err)
	if !ok {
		t.Fatalf("no-match error = %v, want *protocol.VariantError", err)
	}
	if variant.Type != "MissingType" || variant.Kind != jsontext.KindTrue || variant.Ambiguous {
		t.Fatalf("no-match VariantError = %+v", variant)
	}
	for _, want := range []string{"MissingType", "Text", "Number"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("no-match error %q does not name %q", err, want)
		}
	}

	cause := errors.New("bad member")
	wrapErr := &protocol.VariantError{Type: "sampleOr", Member: "alpha", Members: []string{"alpha"}, Cause: cause}
	if !errors.Is(wrapErr, cause) {
		t.Error("VariantError does not unwrap its cause")
	}
	if !strings.Contains(wrapErr.Error(), "sampleOr") || !strings.Contains(wrapErr.Error(), "alpha") {
		t.Errorf("wrapped VariantError = %q, want type and member", wrapErr)
	}
}

func TestMatcherHelpers(t *testing.T) {
	object := jsontext.Value(`{"kind":"beta","value":1,"extra":true}`)
	shape := &protocol.Shape{
		Required: []string{"kind", "value"},
		Literals: map[string]string{"kind": "beta"},
	}
	if got := protocol.MatchObject(object, shape); got != protocol.KindMatch {
		t.Errorf("MatchObject with extra member = %d, want KindMatch", got)
	}
	if got := protocol.MatchObject(jsontext.Value(`{"kind":"beta","value":1}`), shape); got <= protocol.KindMatch {
		t.Errorf("MatchObject exact = %d, want score above KindMatch", got)
	}
	if got := protocol.MatchObject(jsontext.Value(`{"kind":"alpha","value":1}`), shape); got != protocol.NoMatch {
		t.Errorf("MatchObject wrong literal = %d, want NoMatch", got)
	}
	if got := protocol.MatchArray(jsontext.Value(`[1,2]`), protocol.MatchInteger); got != protocol.KindMatch {
		t.Errorf("MatchArray integers = %d, want KindMatch", got)
	}
	if got := protocol.MatchArray(jsontext.Value(`[1,"x"]`), protocol.MatchInteger); got != protocol.NoMatch {
		t.Errorf("MatchArray mixed = %d, want NoMatch", got)
	}
	if got := protocol.MatchTuple(jsontext.Value(`["x",2]`), protocol.MatchString, protocol.MatchUinteger); got != protocol.KindMatch {
		t.Errorf("MatchTuple = %d, want KindMatch", got)
	}
	if got := protocol.MatchTuple(jsontext.Value(`["x"]`), protocol.MatchString, protocol.MatchInteger); got != protocol.NoMatch {
		t.Errorf("MatchTuple short = %d, want NoMatch", got)
	}
	if got := protocol.MatchMap(jsontext.Value(`{"a":"x","b":"y"}`), protocol.MatchString); got != protocol.KindMatch {
		t.Errorf("MatchMap = %d, want KindMatch", got)
	}
	if got := protocol.MatchOr(jsontext.Value(`"x"`), protocol.MatchNull, protocol.MatchString); got != protocol.KindMatch {
		t.Errorf("MatchOr = %d, want KindMatch", got)
	}
	if got := protocol.Best(jsontext.Value(`-1.5`), protocol.MatchInteger, protocol.MatchDecimal); got != 1 {
		t.Errorf("Best decimal = %d, want 1", got)
	}
	if got := protocol.Best(jsontext.Value(`true`), protocol.MatchNull, protocol.MatchString); got != -1 {
		t.Errorf("Best unmatched = %d, want -1", got)
	}
	if got := protocol.MatchUinteger(jsontext.Value(`-1`)); got != protocol.NoMatch {
		t.Errorf("MatchUinteger(-1) = %d, want NoMatch", got)
	}
	if got := protocol.MatchInteger(jsontext.Value(`2147483648`)); got != protocol.NoMatch {
		t.Errorf("MatchInteger out of range = %d, want NoMatch", got)
	}
	if got := protocol.MatchBool(jsontext.Value(`false`)); got != protocol.KindMatch {
		t.Errorf("MatchBool(false) = %d, want KindMatch", got)
	}
	if got := protocol.MatchAny(jsontext.Value(`{}`)); got != protocol.KindMatch {
		t.Errorf("MatchAny = %d, want KindMatch", got)
	}
}
