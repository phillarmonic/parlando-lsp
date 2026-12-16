package server

import "fmt"

// RequestError is a handler error that is safe to expose to the client as a
// JSON-RPC error response. Code is the JSON-RPC or LSP error code; a zero Code
// defaults to RequestFailed (-32803). Message is the user-facing error text; it
// falls back to Cause when empty. Cause is wrapped for logs and errors.Is/As.
type RequestError struct {
	Cause   error
	Message string
	Code    int32
}

// Error returns the user-facing message, or the wrapped cause when no message
// is set.
func (e *RequestError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return fmt.Sprintf("request failed (%d)", e.Code)
}

// Unwrap returns the wrapped cause.
func (e *RequestError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}
