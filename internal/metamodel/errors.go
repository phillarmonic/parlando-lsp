package metamodel

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
)

// Error reports a failure to read or decode a metaModel document. File is the
// path or embedded name of the document. Field is the JSON Pointer of the
// failing member, or "$" when the failure applies to the whole file.
type Error struct {
	Err   error
	File  string
	Field string
}

func (e *Error) Error() string {
	field := e.Field
	if field == "" {
		field = "$"
	}
	if e.Err == nil {
		return fmt.Sprintf("metamodel: %s: field %s", e.File, field)
	}
	return fmt.Sprintf("metamodel: %s: field %s: %v", e.File, field, e.Err)
}

// Unwrap returns the underlying read or decode error.
func (e *Error) Unwrap() error { return e.Err }

func newFieldError(file, field string, err error) *Error {
	return &Error{File: file, Field: field, Err: err}
}

func fieldFromDecodeError(err error) string {
	if semantic, ok := errors.AsType[*json.SemanticError](err); ok && semantic.JSONPointer != "" {
		return string(semantic.JSONPointer)
	}
	if syntactic, ok := errors.AsType[*jsontext.SyntacticError](err); ok && syntactic.JSONPointer != "" {
		return string(syntactic.JSONPointer)
	}
	return "$"
}
