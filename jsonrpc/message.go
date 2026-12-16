// Package jsonrpc implements the JSON-RPC 2.0 message envelope, error values,
// Content-Length framing and connection correlation for Parlando.
package jsonrpc

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/concertalis/jsonetto"
)

// MessageKind identifies which JSON-RPC 2.0 envelope shape a Message carries.
type MessageKind uint8

const (
	// KindUnknown is the zero MessageKind and is not encodable.
	KindUnknown MessageKind = iota
	// KindRequest is a request with an id and a method.
	KindRequest
	// KindNotification is a notification with a method and no id.
	KindNotification
	// KindResponse is a response carrying exactly one of result or error.
	KindResponse
)

// String returns the wire-neutral name of the message kind.
func (k MessageKind) String() string {
	switch k {
	case KindRequest:
		return "request"
	case KindNotification:
		return "notification"
	case KindResponse:
		return "response"
	default:
		return "unknown"
	}
}

// ID is a JSON-RPC request identifier. It stores the raw JSON token so a
// string id stays a string and a numeric id keeps its exact lexeme.
type ID struct {
	raw jsontext.Value
}

// NullID returns the JSON null identifier. It is valid in error responses
// whose request id could not be determined, never in a request.
func NullID() ID {
	return ID{raw: jsontext.Value("null")}
}

// StringID returns an identifier whose JSON representation is the quoted
// string value.
func StringID(value string) ID {
	quoted, err := jsontext.AppendQuote(nil, strings.ToValidUTF8(value, "\uFFFD"))
	if err != nil {
		return ID{raw: jsontext.Value(`""`)}
	}
	return ID{raw: quoted}
}

// IntegerID returns an identifier holding the decimal integer.
func IntegerID(number int64) ID {
	return ID{raw: jsontext.Value(strconv.AppendInt(nil, number, 10))}
}

// NumberID returns an identifier preserving the given JSON number lexeme. It
// rejects strings that are not a single valid JSON number.
func NumberID(lexeme string) (ID, error) {
	trimmed := strings.TrimSpace(lexeme)
	if trimmed == "" || trimmed != lexeme {
		return ID{}, errors.New("jsonrpc: number id lexeme must not be empty or padded")
	}
	raw := jsontext.Value(trimmed)
	if !raw.IsValid() || raw.Kind() != jsontext.KindNumber {
		return ID{}, fmt.Errorf("jsonrpc: id %q is not a JSON number", lexeme)
	}
	return ID{raw: bytes.Clone([]byte(trimmed))}, nil
}

// ParseID parses one JSON string, number or null token as an ID. Request and
// notification validation rejects null separately.
func ParseID(data []byte) (ID, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return ID{}, errors.New("jsonrpc: empty id")
	}
	raw := jsontext.Value(trimmed)
	if !raw.IsValid() {
		return ID{}, errors.New("jsonrpc: invalid id JSON")
	}
	switch raw.Kind() {
	case jsontext.KindNull:
		return ID{raw: raw.Clone()}, nil
	case jsontext.KindString, jsontext.KindNumber:
		return ID{raw: raw.Clone()}, nil
	default:
		return ID{}, errors.New("jsonrpc: id must be a string, number or null")
	}
}

// IsZero reports whether the ID is unset.
func (id ID) IsZero() bool { return len(id.raw) == 0 }

// IsNull reports whether the ID is the JSON null token.
func (id ID) IsNull() bool {
	return len(id.raw) > 0 && bytes.Equal(bytes.TrimSpace(id.raw), []byte("null"))
}

// IsString reports whether the ID is a JSON string.
func (id ID) IsString() bool {
	return len(id.raw) > 0 && bytes.TrimSpace(id.raw)[0] == '"'
}

// IsNumber reports whether the ID is a JSON number.
func (id ID) IsNumber() bool {
	return len(id.raw) > 0 && bytes.TrimSpace(id.raw)[0] != '"' && !id.IsNull()
}

// StringValue returns the decoded string when the ID is a JSON string.
func (id ID) StringValue() (string, bool) {
	if !id.IsString() {
		return "", false
	}
	var value string
	if err := json.Unmarshal(id.raw, &value); err != nil {
		return "", false
	}
	return value, true
}

// Raw returns a copy of the original JSON token bytes.
func (id ID) Raw() jsontext.Value {
	if id.IsZero() {
		return nil
	}
	return bytes.Clone(id.raw)
}

// Equal reports whether two IDs carry the same raw JSON token.
func (id ID) Equal(other ID) bool {
	return bytes.Equal(bytes.TrimSpace(id.raw), bytes.TrimSpace(other.raw))
}

// Message is one JSON-RPC 2.0 request, notification or response. Unknown
// top-level members decoded from the wire are retained in Extra in source
// order and written back on encode.
type Message struct {
	Error  *Error
	Extra  *jsonetto.Object[jsontext.Value]
	Method string
	ID     ID
	Params jsontext.Value
	Result jsontext.Value
	order  []string
	Kind   MessageKind
}

// NewRequest constructs a request with the given id, method and optional
// params. A nil params leaves the member absent.
func NewRequest(id ID, method string, params jsontext.Value) *Message {
	return &Message{Kind: KindRequest, ID: id, Method: method, Params: cloneValue(params)}
}

// NewNotification constructs a notification with the given method and
// optional params. A nil params leaves the member absent.
func NewNotification(method string, params jsontext.Value) *Message {
	return &Message{Kind: KindNotification, Method: method, Params: cloneValue(params)}
}

// NewResponse constructs a success response. A nil result encodes as JSON
// null, which is a present result value.
func NewResponse(id ID, result jsontext.Value) *Message {
	if result == nil {
		result = jsontext.Value("null")
	}
	return &Message{Kind: KindResponse, ID: id, Result: cloneValue(result)}
}

// NewErrorResponse constructs an error response carrying err.
func NewErrorResponse(id ID, err *Error) *Message {
	return &Message{Kind: KindResponse, ID: id, Error: err}
}

// IsRequest reports whether the message is a request.
func (m *Message) IsRequest() bool { return m != nil && m.Kind == KindRequest }

// IsNotification reports whether the message is a notification.
func (m *Message) IsNotification() bool { return m != nil && m.Kind == KindNotification }

// IsResponse reports whether the message is a response.
func (m *Message) IsResponse() bool { return m != nil && m.Kind == KindResponse }

func cloneValue(value jsontext.Value) jsontext.Value {
	if value == nil {
		return nil
	}
	return bytes.Clone(bytes.TrimSpace(value))
}
