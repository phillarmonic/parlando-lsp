package server

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
)

// encodeValue encodes one outbound value in the session's protocol profile
// using deterministic JSON and the generated profile marshalers installed when
// the session negotiated capabilities.
func (s *Session) encodeValue(value any) (jsontext.Value, error) {
	s.mu.Lock()
	marshalers := s.marshalers
	s.mu.Unlock()
	options := []json.Options{json.Deterministic(true)}
	if marshalers != nil {
		options = append(options, json.WithMarshalers(marshalers))
	}
	encoded, err := json.Marshal(value, options...)
	if err != nil {
		return nil, err
	}
	return jsontext.Value(bytes.TrimSpace(encoded)), nil
}

func encodeResult[R any](session *Session, result R) (jsontext.Value, error) {
	return session.encodeValue(result)
}
