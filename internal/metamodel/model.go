// Package metamodel decodes the official LSP metaModel.json into Go values for
// the Parlando protocol generator. It is the only package that reads metaModel
// JSON and depends only on the standard library.
package metamodel

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"os"
)

// Model is one version of the metaModel.
type Model struct {
	MetaData      MetaData       `json:"metaData"`
	Requests      []Request      `json:"requests"`
	Notifications []Notification `json:"notifications"`
	Structures    []Structure    `json:"structures"`
	Enumerations  []Enumeration  `json:"enumerations"`
	TypeAliases   []TypeAlias    `json:"typeAliases"`
}

// MetaData carries the specification version, for example "3.17.0".
type MetaData struct {
	Version string `json:"version"`
}

// Direction is the messageDirection of a request or notification.
type Direction string

// Message directions.
const (
	ClientToServer Direction = "clientToServer"
	ServerToClient Direction = "serverToClient"
	Both           Direction = "both"
)

// Common holds the metadata shared by every named metaModel entry.
type Common struct {
	Documentation string   `json:"documentation,omitzero"`
	Since         string   `json:"since,omitzero"`
	Deprecated    string   `json:"deprecated,omitzero"`
	SinceTags     []string `json:"sinceTags,omitzero"`
	Proposed      bool     `json:"proposed,omitzero"`
}

// Request is a JSON-RPC request.
type Request struct {
	Params              *Type     `json:"params,omitzero"`
	Result              *Type     `json:"result,omitzero"`
	PartialResult       *Type     `json:"partialResult,omitzero"`
	ErrorData           *Type     `json:"errorData,omitzero"`
	RegistrationOptions *Type     `json:"registrationOptions,omitzero"`
	Method              string    `json:"method"`
	TypeName            string    `json:"typeName,omitzero"`
	MessageDirection    Direction `json:"messageDirection"`
	RegistrationMethod  string    `json:"registrationMethod,omitzero"`
	ClientCapability    string    `json:"clientCapability,omitzero"`
	ServerCapability    string    `json:"serverCapability,omitzero"`
	Common
}

// Notification is a JSON-RPC notification.
type Notification struct {
	Params              *Type     `json:"params,omitzero"`
	RegistrationOptions *Type     `json:"registrationOptions,omitzero"`
	Method              string    `json:"method"`
	TypeName            string    `json:"typeName,omitzero"`
	MessageDirection    Direction `json:"messageDirection"`
	RegistrationMethod  string    `json:"registrationMethod,omitzero"`
	ClientCapability    string    `json:"clientCapability,omitzero"`
	ServerCapability    string    `json:"serverCapability,omitzero"`
	Common
}

// Structure is a named object type.
type Structure struct {
	Name       string     `json:"name"`
	Extends    []Type     `json:"extends,omitzero"`
	Mixins     []Type     `json:"mixins,omitzero"`
	Properties []Property `json:"properties"`
	Common
}

// Property is one member of a structure or structure literal.
type Property struct {
	Name string `json:"name"`
	Type Type   `json:"type"`
	Common
	Optional bool `json:"optional,omitzero"`
}

// Enumeration is a named set of string or integer values.
type Enumeration struct {
	Name   string             `json:"name"`
	Type   Type               `json:"type"`
	Values []EnumerationEntry `json:"values"`
	Common
	SupportsCustomValues bool `json:"supportsCustomValues,omitzero"`
}

// EnumerationEntry is one enumeration value. Value is a string or a number.
type EnumerationEntry struct {
	Value any    `json:"value"`
	Name  string `json:"name"`
	Common
}

// TypeAlias names another type.
type TypeAlias struct {
	Name string `json:"name"`
	Type Type   `json:"type"`
	Common
}

// Kind discriminates the shapes of Type.
type Kind string

// Type kinds.
const (
	KindBase           Kind = "base"
	KindReference      Kind = "reference"
	KindArray          Kind = "array"
	KindMap            Kind = "map"
	KindAnd            Kind = "and"
	KindOr             Kind = "or"
	KindTuple          Kind = "tuple"
	KindLiteral        Kind = "literal"
	KindStringLiteral  Kind = "stringLiteral"
	KindIntegerLiteral Kind = "integerLiteral"
	KindBooleanLiteral Kind = "booleanLiteral"
)

// Base type names.
const (
	BaseURI         = "URI"
	BaseDocumentURI = "DocumentUri"
	BaseInteger     = "integer"
	BaseUinteger    = "uinteger"
	BaseDecimal     = "decimal"
	BaseRegExp      = "RegExp"
	BaseString      = "string"
	BaseBoolean     = "boolean"
	BaseNull        = "null"
)

// Type is any metaModel type expression. Which fields are set depends on Kind.
type Type struct {
	// Value is the literal value of string, integer, and boolean literals.
	Value any `json:"-"`
	// Element is set for array types.
	Element *Type `json:"element,omitzero"`
	// Key and MapValue are set for map types.
	Key      *Type `json:"key,omitzero"`
	MapValue *Type `json:"-"`
	// Literal is set for structure literals.
	Literal *StructureLiteral `json:"-"`
	Kind    Kind              `json:"kind"`
	// Name is set for base and reference types.
	Name string `json:"name,omitzero"`
	// Items is set for and, or, and tuple types.
	Items []Type `json:"items,omitzero"`
}

// StructureLiteral is an anonymous object type.
type StructureLiteral struct {
	Properties []Property `json:"properties"`
	Common
}

// IsNull reports whether t is the base type null.
func (t *Type) IsNull() bool { return t.Kind == KindBase && t.Name == BaseNull }

// Load decodes the vendored metaModel for version.
func Load(version string) (*Model, error) {
	file, ok := modelFile(version)
	if !ok {
		return nil, unsupportedVersionError(version)
	}
	data, err := Bytes(version)
	if err != nil {
		return nil, err
	}
	return Parse(file, data)
}

// LoadFile decodes a metaModel JSON document from path.
func LoadFile(path string) (*Model, error) {
	//nolint:gosec // LoadFile reads a caller-supplied metaModel path.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &Error{File: path, Field: "$", Err: err}
	}
	return Parse(path, data)
}

// Parse decodes a metaModel JSON document. File is used in errors to identify
// the document that failed. Unknown members, missing required members and
// malformed type expressions fail with a typed *Error naming the file and the
// failing JSON Pointer.
func Parse(file string, data []byte) (*Model, error) {
	if file == "" {
		file = "metaModel.json"
	}
	var model Model
	if err := json.Unmarshal(data, &model, json.RejectUnknownMembers(true)); err != nil {
		return nil, newFieldError(file, fieldFromDecodeError(err), err)
	}
	if err := validateTopLevel(file, data); err != nil {
		return nil, err
	}
	if err := validateModel(file, &model); err != nil {
		return nil, err
	}
	return &model, nil
}

var requiredTopLevel = []string{
	"metaData",
	"requests",
	"notifications",
	"structures",
	"enumerations",
	"typeAliases",
}

func validateTopLevel(file string, data []byte) error {
	var members map[string]jsontext.Value
	if err := json.Unmarshal(data, &members); err != nil {
		return newFieldError(file, fieldFromDecodeError(err), err)
	}
	for _, name := range requiredTopLevel {
		if _, ok := members[name]; !ok {
			return newFieldError(file, "/"+name, errors.New("missing required member"))
		}
	}
	return nil
}

func validateModel(file string, m *Model) error {
	if err := requireString(file, "/metaData/version", m.MetaData.Version); err != nil {
		return err
	}
	for i := range m.Structures {
		s := &m.Structures[i]
		base := fmt.Sprintf("/structures/%d", i)
		if err := requireString(file, base+"/name", s.Name); err != nil {
			return err
		}
		for j := range s.Extends {
			if err := validateType(file, fmt.Sprintf("%s/extends/%d", base, j), &s.Extends[j]); err != nil {
				return err
			}
		}
		for j := range s.Mixins {
			if err := validateType(file, fmt.Sprintf("%s/mixins/%d", base, j), &s.Mixins[j]); err != nil {
				return err
			}
		}
		if err := validateProperties(file, base+"/properties", s.Properties); err != nil {
			return err
		}
	}
	for i := range m.Enumerations {
		e := &m.Enumerations[i]
		base := fmt.Sprintf("/enumerations/%d", i)
		if err := requireString(file, base+"/name", e.Name); err != nil {
			return err
		}
		if err := validateType(file, base+"/type", &e.Type); err != nil {
			return err
		}
		if len(e.Values) == 0 {
			return newFieldError(file, base+"/values", errors.New("must not be empty"))
		}
		for j := range e.Values {
			v := &e.Values[j]
			vbase := fmt.Sprintf("%s/values/%d", base, j)
			if err := requireString(file, vbase+"/name", v.Name); err != nil {
				return err
			}
			if v.Value == nil {
				return newFieldError(file, vbase+"/value", errors.New("missing required member"))
			}
		}
	}
	for i := range m.TypeAliases {
		a := &m.TypeAliases[i]
		base := fmt.Sprintf("/typeAliases/%d", i)
		if err := requireString(file, base+"/name", a.Name); err != nil {
			return err
		}
		if err := validateType(file, base+"/type", &a.Type); err != nil {
			return err
		}
	}
	for i := range m.Requests {
		r := &m.Requests[i]
		base := fmt.Sprintf("/requests/%d", i)
		if err := requireString(file, base+"/method", r.Method); err != nil {
			return err
		}
		if err := validateDirection(file, base+"/messageDirection", r.MessageDirection); err != nil {
			return err
		}
		if err := validateOptionalType(file, base+"/params", r.Params); err != nil {
			return err
		}
		if err := validateOptionalType(file, base+"/result", r.Result); err != nil {
			return err
		}
		if err := validateOptionalType(file, base+"/partialResult", r.PartialResult); err != nil {
			return err
		}
		if err := validateOptionalType(file, base+"/errorData", r.ErrorData); err != nil {
			return err
		}
		if err := validateOptionalType(file, base+"/registrationOptions", r.RegistrationOptions); err != nil {
			return err
		}
	}
	for i := range m.Notifications {
		n := &m.Notifications[i]
		base := fmt.Sprintf("/notifications/%d", i)
		if err := requireString(file, base+"/method", n.Method); err != nil {
			return err
		}
		if err := validateDirection(file, base+"/messageDirection", n.MessageDirection); err != nil {
			return err
		}
		if err := validateOptionalType(file, base+"/params", n.Params); err != nil {
			return err
		}
		if err := validateOptionalType(file, base+"/registrationOptions", n.RegistrationOptions); err != nil {
			return err
		}
	}
	return nil
}

func validateProperties(file, base string, properties []Property) error {
	for i := range properties {
		p := &properties[i]
		pbase := fmt.Sprintf("%s/%d", base, i)
		if err := requireString(file, pbase+"/name", p.Name); err != nil {
			return err
		}
		if err := validateType(file, pbase+"/type", &p.Type); err != nil {
			return err
		}
	}
	return nil
}

func validateOptionalType(file, base string, t *Type) error {
	if t == nil {
		return nil
	}
	return validateType(file, base, t)
}

func validateDirection(file, base string, direction Direction) error {
	switch direction {
	case ClientToServer, ServerToClient, Both:
		return nil
	default:
		return newFieldError(file, base, fmt.Errorf("invalid message direction %q", direction))
	}
}

var knownBaseTypes = map[string]struct{}{
	BaseURI:         {},
	BaseDocumentURI: {},
	BaseInteger:     {},
	BaseUinteger:    {},
	BaseDecimal:     {},
	BaseRegExp:      {},
	BaseString:      {},
	BaseBoolean:     {},
	BaseNull:        {},
}

func validateType(file, base string, t *Type) error {
	switch t.Kind {
	case KindBase:
		if err := requireString(file, base+"/name", t.Name); err != nil {
			return err
		}
		if _, ok := knownBaseTypes[t.Name]; !ok {
			return newFieldError(file, base+"/name", fmt.Errorf("unknown base type %q", t.Name))
		}
	case KindReference:
		return requireString(file, base+"/name", t.Name)
	case KindArray:
		if t.Element == nil {
			return newFieldError(file, base+"/element", errors.New("missing required member"))
		}
		return validateType(file, base+"/element", t.Element)
	case KindMap:
		if t.Key == nil {
			return newFieldError(file, base+"/key", errors.New("missing required member"))
		}
		if t.MapValue == nil {
			return newFieldError(file, base+"/value", errors.New("missing required member"))
		}
		if err := validateType(file, base+"/key", t.Key); err != nil {
			return err
		}
		return validateType(file, base+"/value", t.MapValue)
	case KindAnd, KindOr, KindTuple:
		if len(t.Items) == 0 {
			return newFieldError(file, base+"/items", errors.New("must not be empty"))
		}
		for i := range t.Items {
			if err := validateType(file, fmt.Sprintf("%s/items/%d", base, i), &t.Items[i]); err != nil {
				return err
			}
		}
	case KindLiteral:
		if t.Literal == nil {
			return newFieldError(file, base+"/value", errors.New("missing required member"))
		}
		return validateProperties(file, base+"/value/properties", t.Literal.Properties)
	case KindStringLiteral:
		if _, ok := t.Value.(string); !ok {
			return newFieldError(file, base+"/value", errors.New("missing or non-string literal value"))
		}
	case KindIntegerLiteral:
		if _, ok := t.Value.(int64); !ok {
			return newFieldError(file, base+"/value", errors.New("missing or non-integer literal value"))
		}
	case KindBooleanLiteral:
		if _, ok := t.Value.(bool); !ok {
			return newFieldError(file, base+"/value", errors.New("missing or non-boolean literal value"))
		}
	default:
		return newFieldError(file, base+"/kind", fmt.Errorf("unknown type kind %q", t.Kind))
	}
	return nil
}

func requireString(file, field, value string) error {
	if value == "" {
		return newFieldError(file, field, errors.New("missing required member"))
	}
	return nil
}
