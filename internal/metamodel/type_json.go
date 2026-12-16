package metamodel

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
)

// rawType mirrors the JSON form of Type, where "value" changes meaning with
// the kind: a Type for maps, a structure literal for literals, and a scalar
// for string, integer, and boolean literals.
type rawType struct {
	Kind    Kind           `json:"kind"`
	Name    string         `json:"name,omitzero"`
	Element *Type          `json:"element,omitzero"`
	Key     *Type          `json:"key,omitzero"`
	Value   jsontext.Value `json:"value,omitzero"`
	Items   []Type         `json:"items,omitzero"`
}

func semanticError(err error) error {
	return &json.SemanticError{Err: err}
}

// UnmarshalJSONFrom decodes a type expression, resolving the polymorphic
// "value" member by kind.
func (t *Type) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var raw rawType
	if err := json.UnmarshalDecode(dec, &raw, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	*t = Type{Kind: raw.Kind, Name: raw.Name, Element: raw.Element, Key: raw.Key, Items: raw.Items}
	switch raw.Kind {
	case KindMap:
		if len(raw.Value) == 0 {
			return semanticError(fmt.Errorf("missing value for type kind %q", raw.Kind))
		}
		t.MapValue = new(Type)
		if err := json.Unmarshal(raw.Value, t.MapValue, json.RejectUnknownMembers(true)); err != nil {
			return semanticError(err)
		}
	case KindLiteral:
		if len(raw.Value) == 0 {
			return semanticError(fmt.Errorf("missing value for type kind %q", raw.Kind))
		}
		t.Literal = new(StructureLiteral)
		if err := json.Unmarshal(raw.Value, t.Literal, json.RejectUnknownMembers(true)); err != nil {
			return semanticError(err)
		}
	case KindStringLiteral:
		if len(raw.Value) == 0 {
			return semanticError(fmt.Errorf("missing value for type kind %q", raw.Kind))
		}
		var s string
		if err := json.Unmarshal(raw.Value, &s); err != nil {
			return semanticError(err)
		}
		t.Value = s
	case KindIntegerLiteral:
		if len(raw.Value) == 0 {
			return semanticError(fmt.Errorf("missing value for type kind %q", raw.Kind))
		}
		var n int64
		if err := json.Unmarshal(raw.Value, &n); err != nil {
			return semanticError(err)
		}
		t.Value = n
	case KindBooleanLiteral:
		if len(raw.Value) == 0 {
			return semanticError(fmt.Errorf("missing value for type kind %q", raw.Kind))
		}
		var b bool
		if err := json.Unmarshal(raw.Value, &b); err != nil {
			return semanticError(err)
		}
		t.Value = b
	case KindBase, KindReference, KindArray, KindAnd, KindOr, KindTuple:
		return nil
	default:
		return semanticError(fmt.Errorf("unknown type kind %q", raw.Kind))
	}
	return nil
}
