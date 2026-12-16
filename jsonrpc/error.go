package jsonrpc

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"

	"github.com/concertalis/jsonetto"
)

// ErrorCode is a JSON-RPC or LSP error code.
type ErrorCode int

// Error codes defined by JSON-RPC 2.0, LSP and Parlando.
const (
	ParseError           ErrorCode = -32700
	InvalidRequest       ErrorCode = -32600
	MethodNotFound       ErrorCode = -32601
	InvalidParams        ErrorCode = -32602
	InternalError        ErrorCode = -32603
	ServerNotInitialized ErrorCode = -32002
	RequestFailed        ErrorCode = -32803
	ServerCancelled      ErrorCode = -32802
	ContentModified      ErrorCode = -32801
	RequestCancelled     ErrorCode = -32800
)

// ApplicationErrorMin and ApplicationErrorMax bound the application error
// range, below the ranges reserved by JSON-RPC and LSP.
const (
	ApplicationErrorMin ErrorCode = -33999
	ApplicationErrorMax ErrorCode = -32900
)

// IsApplication reports whether the code is inside the application error
// range.
func (c ErrorCode) IsApplication() bool {
	return c >= ApplicationErrorMin && c <= ApplicationErrorMax
}

// String returns the decimal error code.
func (c ErrorCode) String() string { return strconv.Itoa(int(c)) }

// Error is a typed JSON-RPC error value carrying an integer code, a non-empty
// message and optional raw JSON data.
type Error struct {
	Message string
	Data    jsontext.Value
	Code    ErrorCode
}

// NewError constructs an error value. A nil data or an empty data slice omits
// the optional data member; callers that need JSON null pass jsontext.Value("null").
func NewError(code ErrorCode, message string, data jsontext.Value) *Error {
	return &Error{Code: code, Message: message, Data: cloneValue(data)}
}

// Error returns the human-readable error message. Data is deliberately left
// out because it may carry caller or document content.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return "jsonrpc error " + e.Code.String()
}

// toObject renders the error as an ordered Jsonetto object.
func (e *Error) toObject() (*jsonetto.Object[jsontext.Value], error) {
	if e == nil {
		return nil, errors.New("jsonrpc: nil error value")
	}
	if e.Message == "" {
		return nil, errors.New("jsonrpc: error message must not be empty")
	}
	data := bytes.TrimSpace(e.Data)
	if len(data) > 0 && !jsontext.Value(data).IsValid() {
		return nil, errors.New("jsonrpc: error data is not valid JSON")
	}

	obj := jsonetto.NewObject[jsontext.Value]()
	if err := obj.Set("code", jsontext.Value(strconv.Itoa(int(e.Code)))); err != nil {
		return nil, err
	}
	message, err := quoteJSONString(e.Message)
	if err != nil {
		return nil, err
	}
	if err := obj.Set("message", message); err != nil {
		return nil, err
	}
	if len(data) > 0 {
		if err := obj.Set("data", bytes.Clone(data)); err != nil {
			return nil, err
		}
	}
	return obj, nil
}

// MarshalJSONTo writes the error object in code, message, data order.
func (e Error) MarshalJSONTo(enc *jsontext.Encoder) error {
	obj, err := e.toObject()
	if err != nil {
		return err
	}
	return obj.MarshalJSONTo(enc)
}

// UnmarshalJSONFrom reads and validates one JSON-RPC error object.
func (e *Error) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return newProtocolError(ParseError, "invalid JSON error object")
	}
	decoded, err := decodeErrorValue(raw)
	if err != nil {
		return err
	}
	*e = *decoded
	return nil
}

func decodeErrorValue(raw jsontext.Value) (*Error, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || jsontext.Value(trimmed).Kind() != jsontext.KindBeginObject {
		return nil, invalidRequest("error must be an object")
	}
	var members jsonetto.Object[jsontext.Value]
	if err := json.Unmarshal(trimmed, &members); err != nil {
		return nil, invalidRequest("error must be an object")
	}
	return decodeErrorMembers(members)
}

func decodeErrorMembers(members jsonetto.Object[jsontext.Value]) (*Error, error) {
	rawCode, ok := members.Get("code")
	if !ok {
		return nil, invalidRequest("error is missing code")
	}
	code, err := decodeInteger(rawCode)
	if err != nil {
		return nil, invalidRequest("error code must be an integer")
	}
	rawMessage, ok := members.Get("message")
	if !ok {
		return nil, invalidRequest("error is missing message")
	}
	message, ok := decodeJSONString(rawMessage)
	if !ok || message == "" {
		return nil, invalidRequest("error message must be a non-empty string")
	}
	e := &Error{Code: ErrorCode(code), Message: message}
	if rawData, ok := members.Get("data"); ok {
		data := bytes.TrimSpace(rawData)
		if !jsontext.Value(data).IsValid() {
			return nil, invalidRequest("error data is not valid JSON")
		}
		e.Data = bytes.Clone(data)
	}
	return e, nil
}

func decodeInteger(raw jsontext.Value) (int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || jsontext.Value(trimmed).Kind() != jsontext.KindNumber {
		return 0, errors.New("not a JSON number")
	}
	var value int
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return 0, fmt.Errorf("not an integer: %w", err)
	}
	return value, nil
}

func decodeJSONString(raw jsontext.Value) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || jsontext.Value(trimmed).Kind() != jsontext.KindString {
		return "", false
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", false
	}
	return value, true
}

func quoteJSONString(value string) (jsontext.Value, error) {
	quoted, err := jsontext.AppendQuote(nil, value)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc: quote string: %w", err)
	}
	return jsontext.Value(quoted), nil
}

func newProtocolError(code ErrorCode, message string) *Error {
	return &Error{Code: code, Message: message}
}

func invalidRequest(message string) *Error {
	return newProtocolError(InvalidRequest, message)
}
