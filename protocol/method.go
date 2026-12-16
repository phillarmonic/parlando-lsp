package protocol

import "reflect"

// Direction is who may send an LSP method, as the metaModel spells it.
type Direction string

// Message directions.
const (
	ClientToServer Direction = "clientToServer"
	ServerToClient Direction = "serverToClient"
	Both           Direction = "both"
)

// String returns the metaModel spelling of d.
func (d Direction) String() string { return string(d) }

// Valid reports whether d is a metaModel direction.
func (d Direction) Valid() bool {
	return d == ClientToServer || d == ServerToClient || d == Both
}

// MethodMeta carries the metaModel metadata shared by request and notification
// descriptors. The reflect.Type fields may be nil when the metaModel declares
// the corresponding type absent.
type MethodMeta struct {
	RegistrationOptions     reflect.Type
	PartialResult           reflect.Type
	ErrorData               reflect.Type
	Method                  string
	Direction               Direction
	ServerCapability        string
	ClientCapability        string
	RegistrationMethod      string
	RuntimeOwned            bool
	DynamicRegistrationOnly bool
}

func (m MethodMeta) registrationOptionsType() reflect.Type { return m.RegistrationOptions }

// Request is an immutable typed descriptor for one LSP request method. The
// params and result Go types travel in the type arguments P and R. Generated
// protocol packages declare one Request variable per request method.
type Request[P, R any] struct {
	meta MethodMeta
}

// Notification is an immutable typed descriptor for one LSP notification
// method. The params Go type travels in the type argument P.
type Notification[P any] struct {
	meta MethodMeta
}

// NewRequest constructs a request descriptor carrying meta.
func NewRequest[P, R any](meta MethodMeta) Request[P, R] {
	return Request[P, R]{meta: meta}
}

// NewNotification constructs a notification descriptor carrying meta.
func NewNotification[P any](meta MethodMeta) Notification[P] {
	return Notification[P]{meta: meta}
}

// Method returns the LSP method name.
func (r Request[P, R]) Method() string { return r.meta.Method }

// Direction returns who may send the request.
func (r Request[P, R]) Direction() Direction { return r.meta.Direction }

// ServerCapability returns the metaModel server capability path, or "".
func (r Request[P, R]) ServerCapability() string { return r.meta.ServerCapability }

// ClientCapability returns the metaModel client capability path, or "".
func (r Request[P, R]) ClientCapability() string { return r.meta.ClientCapability }

// RegistrationMethod returns the metaModel dynamic registration method, or "".
func (r Request[P, R]) RegistrationMethod() string { return r.meta.RegistrationMethod }

// RuntimeOwned reports whether the method belongs to the protocol runtime and
// is never registered by applications.
func (r Request[P, R]) RuntimeOwned() bool { return r.meta.RuntimeOwned }

// DynamicRegistrationOnly reports whether the method has no static server
// capability and is marked dynamic-registration only by the reviewed table.
func (r Request[P, R]) DynamicRegistrationOnly() bool { return r.meta.DynamicRegistrationOnly }

// RegistrationOptionsType returns the registration options type, or nil.
func (r Request[P, R]) RegistrationOptionsType() reflect.Type {
	return r.meta.registrationOptionsType()
}

// PartialResultType returns the partial result type, or nil.
func (r Request[P, R]) PartialResultType() reflect.Type { return r.meta.PartialResult }

// ErrorDataType returns the error data type, or nil.
func (r Request[P, R]) ErrorDataType() reflect.Type { return r.meta.ErrorData }

// ParamsType returns the descriptor's params type P.
func (r Request[P, R]) ParamsType() reflect.Type { return reflect.TypeFor[P]() }

// ResultType returns the descriptor's result type R.
func (r Request[P, R]) ResultType() reflect.Type { return reflect.TypeFor[R]() }

// Method returns the LSP method name.
func (n Notification[P]) Method() string { return n.meta.Method }

// Direction returns who may send the notification.
func (n Notification[P]) Direction() Direction { return n.meta.Direction }

// ServerCapability returns the metaModel server capability path, or "".
func (n Notification[P]) ServerCapability() string { return n.meta.ServerCapability }

// ClientCapability returns the metaModel client capability path, or "".
func (n Notification[P]) ClientCapability() string { return n.meta.ClientCapability }

// RegistrationMethod returns the metaModel dynamic registration method, or "".
func (n Notification[P]) RegistrationMethod() string { return n.meta.RegistrationMethod }

// RuntimeOwned reports whether the method belongs to the protocol runtime and
// is never registered by applications.
func (n Notification[P]) RuntimeOwned() bool { return n.meta.RuntimeOwned }

// DynamicRegistrationOnly reports whether the method has no static server
// capability and is marked dynamic-registration only by the reviewed table.
func (n Notification[P]) DynamicRegistrationOnly() bool {
	return n.meta.DynamicRegistrationOnly
}

// RegistrationOptionsType returns the registration options type, or nil.
func (n Notification[P]) RegistrationOptionsType() reflect.Type {
	return n.meta.registrationOptionsType()
}

// ParamsType returns the descriptor's params type P.
func (n Notification[P]) ParamsType() reflect.Type { return reflect.TypeFor[P]() }
