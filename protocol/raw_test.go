package protocol_test

import (
	"bytes"
	"errors"
	"testing"

	json "encoding/json/v2"

	"github.com/phillarmonic/parlando-lsp/protocol"
)

func TestRawValuePreservesLexemes(t *testing.T) {
	inputs := []string{
		"1.50",
		"9007199254740993",
		"-0.000",
		"1e+100",
		` "text" `,
	}
	for _, input := range inputs {
		var value protocol.RawValue
		if err := json.Unmarshal([]byte(input), &value); err != nil {
			t.Fatalf("Unmarshal(%s): %v", input, err)
		}
		want := string(bytes.TrimSpace([]byte(input)))
		if got := string(value.Bytes()); got != want {
			t.Errorf("Bytes = %q, want %q", got, want)
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if string(encoded) != want {
			t.Errorf("Marshal = %s, want %s", encoded, want)
		}
	}

	if _, err := protocol.ParseRawValue([]byte("not json")); !errors.Is(err, protocol.ErrInvalidRawValue) {
		t.Errorf("ParseRawValue invalid error = %v", err)
	}
	if _, err := json.Marshal(protocol.RawValue{}); !errors.Is(err, protocol.ErrInvalidRawValue) {
		t.Errorf("Marshal zero RawValue error = %v", err)
	}
	if !(protocol.RawValue{}).IsZero() {
		t.Error("zero RawValue IsZero = false")
	}
	parsed, err := protocol.ParseRawValue([]byte("null"))
	if err != nil || !parsed.IsNull() {
		t.Errorf("ParseRawValue(null) = %+v, %v", parsed, err)
	}
	if parsed.Kind() != 0x6e {
		t.Errorf("Kind = %v, want null", parsed.Kind())
	}
}

func TestRawObjectPreservesOrderAndNumbers(t *testing.T) {
	input := `{"z":1.50,"a":9007199254740993,"nested":{"y":2,"x":[1.0,2e3]}}`
	var object protocol.RawObject
	if err := json.Unmarshal([]byte(input), &object); err != nil {
		t.Fatal(err)
	}
	if got := object.Keys(); len(got) != 3 || got[0] != "z" || got[1] != "a" || got[2] != "nested" {
		t.Errorf("Keys = %v", got)
	}
	if object.Len() != 3 {
		t.Errorf("Len = %d, want 3", object.Len())
	}
	number, ok := object.Get("z")
	if !ok || string(number.Bytes()) != "1.50" {
		t.Errorf("Get(z) = %s, %v", number.Bytes(), ok)
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != input {
		t.Errorf("Marshal = %s, want %s", encoded, input)
	}

	if setErr := object.Set("added", mustRaw(t, "7.0")); setErr != nil {
		t.Fatal(setErr)
	}
	if got := object.Keys(); got[3] != "added" {
		t.Errorf("Keys after Set = %v, want added appended", got)
	}
	if _, ok := object.Delete("a"); !ok {
		t.Error("Delete(a) reported absent")
	}
	encoded, err = json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"z":1.50,"nested":{"y":2,"x":[1.0,2e3]},"added":7.0}`
	if string(encoded) != want {
		t.Errorf("Marshal after edits = %s, want %s", encoded, want)
	}
	if setErr := object.Set("bad", protocol.RawValue{}); !errors.Is(setErr, protocol.ErrInvalidRawValue) {
		t.Errorf("Set zero RawValue error = %v", setErr)
	}

	var duplicated protocol.RawObject
	if err := json.Unmarshal([]byte(`{"a":1,"a":2}`), &duplicated); err == nil {
		t.Error("duplicate object member decoded")
	}
}

func TestRawArrayPreservesLexemesAndEmpty(t *testing.T) {
	var array protocol.RawArray
	if err := json.Unmarshal([]byte(`[1.50, 9007199254740993, {"b":2,"a":1}]`), &array); err != nil {
		t.Fatal(err)
	}
	if len(array) != 3 || string(array[0].Bytes()) != "1.50" {
		t.Fatalf("array = %v", array)
	}
	encoded, err := json.Marshal(array)
	if err != nil {
		t.Fatal(err)
	}
	want := `[1.50,9007199254740993,{"b":2,"a":1}]`
	if string(encoded) != want {
		t.Errorf("Marshal = %s, want %s", encoded, want)
	}

	var empty protocol.RawArray
	if decodeErr := json.Unmarshal([]byte("[]"), &empty); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("empty array = %#v, want non-nil empty", empty)
	}
	encoded, err = json.Marshal(empty)
	if err != nil || string(encoded) != "[]" {
		t.Errorf("empty Marshal = %s, %v", encoded, err)
	}
	var null protocol.RawArray
	if err := json.Unmarshal([]byte("null"), &null); err != nil {
		t.Fatal(err)
	}
	if null != nil {
		t.Errorf("null array = %#v, want nil", null)
	}
	if err := json.Unmarshal([]byte("{}"), &array); err == nil {
		t.Error("object decoded into RawArray")
	}
}

func TestDeterministicEncodingWithRawAndNullable(t *testing.T) {
	type payload struct {
		Meta   protocol.RawObject     `json:"meta"`
		Values map[string]int         `json:"values"`
		Extra  protocol.RawValue      `json:"extra"`
		Maybe  protocol.Nullable[int] `json:"maybe,omitzero"`
	}
	var meta protocol.RawObject
	if err := json.Unmarshal([]byte(`{"z":1.50,"a":2}`), &meta); err != nil {
		t.Fatal(err)
	}
	value := payload{
		Meta:   meta,
		Extra:  mustRaw(t, "9007199254740993"),
		Maybe:  protocol.Some(0),
		Values: map[string]int{"z": 1, "a": 2, "m": 3},
	}
	first, err := json.Marshal(value, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	second, err := json.Marshal(value, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Errorf("deterministic encoding differs: %s vs %s", first, second)
	}
	want := `{"meta":{"z":1.50,"a":2},"values":{"a":2,"m":3,"z":1},"extra":9007199254740993,"maybe":0}`
	if string(first) != want {
		t.Errorf("deterministic encoding = %s, want %s", first, want)
	}
}

func mustRaw(t *testing.T, text string) protocol.RawValue {
	t.Helper()
	value, err := protocol.ParseRawValue([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return value
}
