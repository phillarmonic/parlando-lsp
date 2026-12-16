package protocol

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"

	"github.com/concertalis/jsonetto"
)

// ErrInvalidRawValue reports an empty, malformed or otherwise unencodable raw
// JSON value.
var ErrInvalidRawValue = errors.New("protocol: invalid raw JSON value")

// RawValue wraps one arbitrary JSON value and preserves its exact bytes,
// including member order and number lexemes.
type RawValue struct {
	raw jsontext.Value
}

// ParseRawValue validates and wraps one JSON value.
func ParseRawValue(data []byte) (RawValue, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return RawValue{}, fmt.Errorf("%w: empty value", ErrInvalidRawValue)
	}
	value := jsontext.Value(trimmed)
	if !value.IsValid() {
		return RawValue{}, fmt.Errorf("%w: malformed JSON", ErrInvalidRawValue)
	}
	return RawValue{raw: bytes.Clone(trimmed)}, nil
}

// IsZero reports whether r is unset.
func (r RawValue) IsZero() bool { return len(r.raw) == 0 }

// IsNull reports whether r is a valid JSON null token.
func (r RawValue) IsNull() bool {
	return len(r.raw) > 0 && bytes.Equal(bytes.TrimSpace(r.raw), []byte("null"))
}

// Kind returns the kind of the first JSON token, or jsontext.KindInvalid when
// r is unset or malformed.
func (r RawValue) Kind() jsontext.Kind { return r.raw.Kind() }

// Bytes returns a copy of the raw JSON bytes.
func (r RawValue) Bytes() []byte {
	if len(r.raw) == 0 {
		return nil
	}
	return bytes.Clone(r.raw)
}

// Clone returns an independent copy of r.
func (r RawValue) Clone() RawValue {
	if len(r.raw) == 0 {
		return RawValue{}
	}
	return RawValue{raw: bytes.Clone(r.raw)}
}

// MarshalJSONTo writes the raw JSON value unchanged.
func (r RawValue) MarshalJSONTo(enc *jsontext.Encoder) error {
	if len(r.raw) == 0 || !r.raw.IsValid() {
		return fmt.Errorf("%w: cannot encode", ErrInvalidRawValue)
	}
	return enc.WriteValue(r.raw)
}

// UnmarshalJSONFrom reads one JSON value and preserves its exact bytes.
func (r *RawValue) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	parsed, err := ParseRawValue(raw)
	if err != nil {
		return err
	}
	*r = parsed
	return nil
}

// RawObject is an ordered JSON object whose member values remain raw JSON.
type RawObject struct {
	object jsonetto.Object[jsontext.Value]
}

// NewRawObject returns an empty ordered object.
func NewRawObject() RawObject {
	return RawObject{object: *jsonetto.NewObject[jsontext.Value]()}
}

// Len returns the number of members.
func (o RawObject) Len() int { return o.object.Len() }

// Keys returns the member names in insertion order.
func (o RawObject) Keys() []string { return o.object.Keys() }

// Get returns the member value and whether name is present.
func (o RawObject) Get(name string) (RawValue, bool) {
	raw, ok := o.object.Get(name)
	if !ok {
		return RawValue{}, false
	}
	return RawValue{raw: bytes.Clone(raw)}, true
}

// Set replaces an existing member in place or appends a new one.
func (o *RawObject) Set(name string, value RawValue) error {
	if len(value.raw) == 0 || !value.raw.IsValid() {
		return fmt.Errorf("%w: member %q", ErrInvalidRawValue, name)
	}
	return o.object.Set(name, value.raw.Clone())
}

// Delete removes name and returns its old value.
func (o *RawObject) Delete(name string) (RawValue, bool) {
	raw, ok := o.object.Delete(name)
	if !ok {
		return RawValue{}, false
	}
	return RawValue{raw: raw}, true
}

// Clone returns a deep copy of o.
func (o RawObject) Clone() RawObject {
	cloned := NewRawObject()
	for name, raw := range o.object.All() {
		_ = cloned.object.Set(name, raw.Clone())
	}
	return cloned
}

// MarshalJSONTo writes the object in member order with each value unchanged.
func (o RawObject) MarshalJSONTo(enc *jsontext.Encoder) error {
	return o.object.MarshalJSONTo(enc)
}

// UnmarshalJSONFrom reads one JSON object preserving member order and value
// lexemes. Duplicate member names are rejected by Jsonetto.
func (o *RawObject) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var object jsonetto.Object[jsontext.Value]
	if err := object.UnmarshalJSONFrom(dec); err != nil {
		return err
	}
	*o = RawObject{object: object}
	return nil
}

// RawArray is a JSON array whose elements remain raw JSON values.
type RawArray []RawValue

// MarshalJSONTo writes each element unchanged in array order.
func (a RawArray) MarshalJSONTo(enc *jsontext.Encoder) error {
	if a == nil {
		return enc.WriteToken(jsontext.Null)
	}
	if err := enc.WriteToken(jsontext.BeginArray); err != nil {
		return err
	}
	for _, value := range a {
		if err := value.MarshalJSONTo(enc); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndArray)
}

// UnmarshalJSONFrom reads one JSON array preserving element order and lexemes.
func (a *RawArray) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == jsontext.KindNull {
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		*a = nil
		return nil
	}
	if dec.PeekKind() != jsontext.KindBeginArray {
		return errors.New("protocol: raw array requires a JSON array")
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	values := make(RawArray, 0)
	for dec.PeekKind() != jsontext.KindEndArray {
		if dec.PeekKind() == jsontext.KindInvalid {
			return errors.New("protocol: malformed JSON array")
		}
		var value RawValue
		if err := json.UnmarshalDecode(dec, &value); err != nil {
			return err
		}
		values = append(values, value)
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	*a = values
	return nil
}
