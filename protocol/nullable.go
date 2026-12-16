package protocol

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
)

// NullableState identifies which of the three Nullable states a value holds.
type NullableState uint8

// Nullable states. The zero state is absent.
const (
	NullableAbsent NullableState = iota
	NullableNull
	NullableValue
)

// Nullable is a metaModel "T | null" field. It distinguishes three states:
//
//   - absent: the zero value; omitted from an omitzero field and encoded as
//     null where the field is required;
//   - null: built with NullOf;
//   - a value: built with Some, including a present zero value such as 0 or "".
type Nullable[T any] struct {
	value T
	state NullableState
}

// Some returns a Nullable holding value.
func Some[T any](value T) Nullable[T] {
	return Nullable[T]{value: value, state: NullableValue}
}

// NullOf returns an explicit JSON null.
func NullOf[T any]() Nullable[T] {
	return Nullable[T]{state: NullableNull}
}

// State returns the state held by n.
func (n Nullable[T]) State() NullableState { return n.state }

// Get returns the held value and whether n holds one.
func (n Nullable[T]) Get() (T, bool) { return n.value, n.state == NullableValue }

// IsAbsent reports whether n is the zero, absent state.
func (n Nullable[T]) IsAbsent() bool { return n.state == NullableAbsent }

// IsNull reports whether n is an explicit JSON null.
func (n Nullable[T]) IsNull() bool { return n.state == NullableNull }

// IsZero reports whether n is absent, which omitzero fields omit.
func (n Nullable[T]) IsZero() bool { return n.state == NullableAbsent }

// MarshalJSONTo writes the held value, or null when the state is null or
// absent.
func (n Nullable[T]) MarshalJSONTo(enc *jsontext.Encoder) error {
	if n.state != NullableValue {
		return enc.WriteToken(jsontext.Null)
	}
	return json.MarshalEncode(enc, n.value)
}

// UnmarshalJSONFrom reads an explicit null or a value into n. A missing member
// never invokes this method and leaves n in its absent zero state.
func (n *Nullable[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == jsontext.KindNull {
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		*n = NullOf[T]()
		return nil
	}
	var value T
	if err := json.UnmarshalDecode(dec, &value); err != nil {
		return err
	}
	*n = Some(value)
	return nil
}
