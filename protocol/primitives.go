package protocol

import (
	"encoding/json/jsontext"
	"errors"
)

// NoParams is the params type of a method the metaModel declares without
// params, such as shutdown and exit.
type NoParams struct{}

// Null is the result type of a request whose only result is JSON null, such
// as shutdown. It encodes as JSON null and accepts only null.
type Null struct{}

// MarshalJSONTo writes null.
func (Null) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Null)
}

// UnmarshalJSONFrom accepts only null.
func (*Null) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if token.Kind() != jsontext.KindNull {
		return errors.New("protocol: expected null")
	}
	return nil
}
