package jsonrpc

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/concertalis/jsonetto"
)

const jsonRPCVersion = `"2.0"`

var knownMembers = map[string]struct{}{
	"jsonrpc": {},
	"id":      {},
	"method":  {},
	"params":  {},
	"result":  {},
	"error":   {},
}

var defaultMemberOrder = []string{"jsonrpc", "id", "method", "params", "result", "error"}

// EncodeMessage encodes one message deterministically through Jsonetto. Every
// call for the same message produces identical bytes.
func EncodeMessage(m *Message) ([]byte, error) {
	if m == nil {
		return nil, errors.New("jsonrpc: encode nil message")
	}
	obj, err := m.toObject()
	if err != nil {
		return nil, err
	}
	return json.Marshal(obj)
}

// DecodeMessage decodes one JSON-RPC 2.0 message. Syntax errors return a
// ParseError and malformed message shapes return an InvalidRequest error.
func DecodeMessage(data []byte) (*Message, error) {
	return decodeMessage(data)
}

// MarshalJSONTo writes the message as an ordered JSON object.
func (m Message) MarshalJSONTo(enc *jsontext.Encoder) error {
	obj, err := m.toObject()
	if err != nil {
		return err
	}
	return obj.MarshalJSONTo(enc)
}

// UnmarshalJSONFrom reads one JSON-RPC 2.0 message.
func (m *Message) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return newProtocolError(ParseError, "invalid JSON message")
	}
	decoded, err := decodeMessage(raw)
	if err != nil {
		return err
	}
	*m = *decoded
	return nil
}

// MarshalJSONTo writes the raw id token without changing its lexeme.
func (id ID) MarshalJSONTo(enc *jsontext.Encoder) error {
	if id.IsZero() {
		return errors.New("jsonrpc: cannot encode an empty id")
	}
	return enc.WriteValue(id.Raw())
}

// UnmarshalJSONFrom reads a string, number or null id and preserves its raw
// lexeme.
func (id *ID) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return newProtocolError(ParseError, "invalid JSON id")
	}
	parsed, err := ParseID(raw)
	if err != nil {
		return err
	}
	*id = parsed
	return nil
}

func decodeMessage(data []byte) (*Message, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, newProtocolError(ParseError, "empty JSON message")
	}
	raw := jsontext.Value(trimmed)
	if !raw.IsValid() {
		return nil, newProtocolError(ParseError, "invalid JSON")
	}
	switch raw.Kind() {
	case jsontext.KindBeginArray:
		return nil, invalidRequest("JSON-RPC batch arrays are not supported")
	case jsontext.KindBeginObject:
	default:
		return nil, invalidRequest("JSON-RPC message must be a JSON object")
	}

	var members jsonetto.Object[jsontext.Value]
	if err := json.Unmarshal(trimmed, &members); err != nil {
		return nil, newProtocolError(ParseError, "invalid JSON message")
	}

	msg := &Message{order: members.Keys()}
	rawVersion, ok := members.Get("jsonrpc")
	if !ok {
		return nil, invalidRequest("missing jsonrpc member")
	}
	version, ok := decodeJSONString(rawVersion)
	if !ok || version != "2.0" {
		return nil, invalidRequest(`jsonrpc must be "2.0"`)
	}

	rawID, hasID := members.Get("id")
	rawMethod, hasMethod := members.Get("method")
	rawParams, hasParams := members.Get("params")
	rawResult, hasResult := members.Get("result")
	rawError, hasError := members.Get("error")

	if hasMethod {
		if hasResult || hasError {
			return nil, invalidRequest("message cannot combine method with result or error")
		}
		method, ok := decodeJSONString(rawMethod)
		if !ok || method == "" {
			return nil, invalidRequest("method must be a non-empty string")
		}
		msg.Method = method
		if hasParams {
			if !isStructuredValue(rawParams) {
				return nil, invalidRequest("params must be an object or array")
			}
			msg.Params = cloneTrimmed(rawParams)
		}
		if hasID {
			id, err := parseWireID(rawID, false)
			if err != nil {
				return nil, err
			}
			msg.Kind = KindRequest
			msg.ID = id
		} else {
			msg.Kind = KindNotification
		}
	} else {
		if hasParams {
			return nil, invalidRequest("response must not have params")
		}
		if !hasID {
			return nil, invalidRequest("response is missing id")
		}
		id, err := parseWireID(rawID, true)
		if err != nil {
			return nil, err
		}
		msg.ID = id
		msg.Kind = KindResponse
		switch {
		case hasResult && hasError:
			return nil, invalidRequest("response must not contain both result and error")
		case !hasResult && !hasError:
			return nil, invalidRequest("response must contain either result or error")
		case hasResult:
			msg.Result = cloneTrimmed(rawResult)
		default:
			e, err := decodeErrorValue(rawError)
			if err != nil {
				return nil, err
			}
			msg.Error = e
		}
	}

	for _, name := range msg.order {
		if _, known := knownMembers[name]; known {
			continue
		}
		value, _ := members.Get(name)
		if msg.Extra == nil {
			msg.Extra = jsonetto.NewObject[jsontext.Value]()
		}
		if err := msg.Extra.Set(name, cloneTrimmed(value)); err != nil {
			return nil, invalidRequest("invalid unknown member")
		}
	}
	return msg, nil
}

func parseWireID(raw jsontext.Value, allowNull bool) (ID, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ID{}, invalidRequest("id must be a string or number")
	}
	value := jsontext.Value(trimmed)
	switch value.Kind() {
	case jsontext.KindNull:
		if allowNull {
			return ID{raw: value.Clone()}, nil
		}
		return ID{}, invalidRequest("request id must not be null")
	case jsontext.KindString, jsontext.KindNumber:
		return ID{raw: value.Clone()}, nil
	default:
		return ID{}, invalidRequest("id must be a string or number")
	}
}

func isStructuredValue(raw jsontext.Value) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	kind := jsontext.Value(trimmed).Kind()
	return kind == jsontext.KindBeginObject || kind == jsontext.KindBeginArray
}

func cloneTrimmed(raw jsontext.Value) jsontext.Value {
	return bytes.Clone(bytes.TrimSpace(raw))
}

func (m *Message) toObject() (*jsonetto.Object[jsontext.Value], error) {
	if m == nil {
		return nil, errors.New("jsonrpc: nil message")
	}
	fields, err := m.activeFields()
	if err != nil {
		return nil, err
	}

	order := m.memberOrder()
	obj := jsonetto.NewObject[jsontext.Value]()
	written := make(map[string]struct{}, len(order))
	for _, name := range order {
		if value, ok := fields[name]; ok {
			if err := obj.Set(name, value); err != nil {
				return nil, err
			}
			written[name] = struct{}{}
			continue
		}
		if _, known := knownMembers[name]; known {
			continue
		}
		if m.Extra != nil {
			if value, ok := m.Extra.Get(name); ok {
				if err := obj.Set(name, cloneTrimmed(value)); err != nil {
					return nil, err
				}
				written[name] = struct{}{}
			}
		}
	}
	for _, name := range defaultMemberOrder {
		value, ok := fields[name]
		if !ok {
			continue
		}
		if _, already := written[name]; already {
			continue
		}
		if err := obj.Set(name, value); err != nil {
			return nil, err
		}
	}
	if m.Extra != nil {
		for name, value := range m.Extra.All() {
			if _, known := knownMembers[name]; known {
				return nil, fmt.Errorf("jsonrpc: extra member %q conflicts with a known member", name)
			}
			if _, already := written[name]; already {
				continue
			}
			if err := obj.Set(name, cloneTrimmed(value)); err != nil {
				return nil, err
			}
		}
	}
	return obj, nil
}

func (m *Message) memberOrder() []string {
	if len(m.order) > 0 {
		return m.order
	}
	return defaultMemberOrder
}

func (m *Message) activeFields() (map[string]jsontext.Value, error) {
	fields := map[string]jsontext.Value{
		"jsonrpc": jsontext.Value(jsonRPCVersion),
	}
	switch m.Kind {
	case KindRequest:
		if err := validateRequestID(m.ID); err != nil {
			return nil, err
		}
		if m.Method == "" {
			return nil, errors.New("jsonrpc: request method must not be empty")
		}
		if len(m.Result) > 0 || m.Error != nil {
			return nil, errors.New("jsonrpc: request must not carry result or error")
		}
		method, err := quoteJSONString(m.Method)
		if err != nil {
			return nil, err
		}
		fields["id"] = m.ID.Raw()
		fields["method"] = method
		if err := addParams(fields, m.Params); err != nil {
			return nil, err
		}
	case KindNotification:
		if !m.ID.IsZero() {
			return nil, errors.New("jsonrpc: notification must not carry an id")
		}
		if m.Method == "" {
			return nil, errors.New("jsonrpc: notification method must not be empty")
		}
		if len(m.Result) > 0 || m.Error != nil {
			return nil, errors.New("jsonrpc: notification must not carry result or error")
		}
		method, err := quoteJSONString(m.Method)
		if err != nil {
			return nil, err
		}
		fields["method"] = method
		if err := addParams(fields, m.Params); err != nil {
			return nil, err
		}
	case KindResponse:
		id, err := responseID(m.ID)
		if err != nil {
			return nil, err
		}
		fields["id"] = id
		hasResult := len(m.Result) > 0
		hasError := m.Error != nil
		if hasResult == hasError {
			return nil, errors.New("jsonrpc: response must carry exactly one of result or error")
		}
		if hasResult {
			result := bytes.TrimSpace(m.Result)
			if len(result) == 0 || !jsontext.Value(result).IsValid() {
				return nil, errors.New("jsonrpc: response result is not valid JSON")
			}
			fields["result"] = bytes.Clone(result)
		} else {
			encoded, err := m.Error.toObject()
			if err != nil {
				return nil, err
			}
			raw, err := json.Marshal(encoded)
			if err != nil {
				return nil, err
			}
			fields["error"] = raw
		}
	default:
		return nil, fmt.Errorf("jsonrpc: cannot encode message kind %s", m.Kind)
	}
	return fields, nil
}

func validateRequestID(id ID) error {
	if id.IsZero() || id.IsNull() {
		return errors.New("jsonrpc: request id must be a string or number")
	}
	if !id.IsString() && !id.IsNumber() {
		return errors.New("jsonrpc: request id must be a string or number")
	}
	if !id.raw.IsValid() {
		return errors.New("jsonrpc: request id is not valid JSON")
	}
	return nil
}

func responseID(id ID) (jsontext.Value, error) {
	if id.IsZero() {
		return jsontext.Value("null"), nil
	}
	raw := bytes.TrimSpace(id.raw)
	if !jsontext.Value(raw).IsValid() {
		return nil, errors.New("jsonrpc: response id is not valid JSON")
	}
	if !id.IsString() && !id.IsNumber() && !id.IsNull() {
		return nil, errors.New("jsonrpc: response id must be a string, number or null")
	}
	return bytes.Clone(raw), nil
}

func addParams(fields map[string]jsontext.Value, params jsontext.Value) error {
	if params == nil {
		return nil
	}
	trimmed := bytes.TrimSpace(params)
	if !isStructuredValue(trimmed) || !jsontext.Value(trimmed).IsValid() {
		return errors.New("jsonrpc: params must be a valid object or array")
	}
	fields["params"] = bytes.Clone(trimmed)
	return nil
}
