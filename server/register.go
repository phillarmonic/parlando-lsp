package server

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

// RequestHandler handles one typed request. It receives the connection's
// Session for access to immutable document snapshots.
type RequestHandler[P, R any] func(ctx context.Context, session *Session, params P) (R, error)

// NotificationHandler handles one typed notification. Returned errors are
// logged with the method and session id and never answered on the wire.
type NotificationHandler[P any] func(ctx context.Context, session *Session, params P) error

// RawRequestHandler handles a request method registered by string. Params
// and the result are raw JSON values; nil result encodes as JSON null.
type RawRequestHandler func(ctx context.Context, session *Session, params jsontext.Value) (jsontext.Value, error)

// RawNotificationHandler handles a notification registered by string.
type RawNotificationHandler func(ctx context.Context, session *Session, params jsontext.Value) error

type handlerFunc3 = func(ctx context.Context, session *Session, params jsontext.Value) (jsontext.Value, error)

type methodEntry struct {
	invoke           handlerFunc3
	options          any
	capability       string
	internalCommands bool
}

// HandleRequest registers a typed request handler. P and R are inferred from
// the lsp318 descriptor and handler. Duplicate methods and runtime-owned
// methods are rejected. An optional generated capability options value refines
// the capability advertised for the descriptor.
func (s *Server) HandleRequest[P, R any](descriptor protocol.Request[P, R], handler RequestHandler[P, R], options ...any) error {
	method := descriptor.Method()
	if err := validateRegistrationMethod(method, descriptor.RuntimeOwned()); err != nil {
		return err
	}
	if err := validateDirection(descriptor.Direction()); err != nil {
		return fmt.Errorf("%w: %s", err, method)
	}
	if handler == nil {
		return fmt.Errorf("%w: %s", ErrNilHandler, method)
	}
	capability, normalized, err := s.validateCapabilityRegistration(method, descriptor.ServerCapability(), options)
	if err != nil {
		return err
	}
	entry := newTypedRequestEntry(method, handler)
	entry.capability = capability
	entry.options = normalized
	return s.registerRequest(method, entry)
}

// HandleNotification registers a typed notification handler. The descriptor
// supplies P and the method name. An optional generated capability options
// value refines the capability advertised for the descriptor.
func (s *Server) HandleNotification[P any](descriptor protocol.Notification[P], handler NotificationHandler[P], options ...any) error {
	method := descriptor.Method()
	if err := validateRegistrationMethod(method, descriptor.RuntimeOwned()); err != nil {
		return err
	}
	if err := validateDirection(descriptor.Direction()); err != nil {
		return fmt.Errorf("%w: %s", err, method)
	}
	if handler == nil {
		return fmt.Errorf("%w: %s", ErrNilHandler, method)
	}
	capability, normalized, err := s.validateCapabilityRegistration(method, descriptor.ServerCapability(), options)
	if err != nil {
		return err
	}
	entry := newTypedNotificationEntry(method, handler)
	entry.capability = capability
	entry.options = normalized
	return s.registerNotification(method, entry)
}

// HandleRawRequest registers a raw request handler for a method the
// application defines itself.
func (s *Server) HandleRawRequest(method string, handler RawRequestHandler) error {
	if err := validateRegistrationMethod(method, false); err != nil {
		return err
	}
	if handler == nil {
		return fmt.Errorf("%w: %s", ErrNilHandler, method)
	}
	if err := s.validateProfileMethod(method); err != nil {
		return err
	}
	return s.registerRequest(method, newRawRequestEntry(method, handler))
}

// HandleRawNotification registers a raw notification handler for a method
// the application defines itself.
func (s *Server) HandleRawNotification(method string, handler RawNotificationHandler) error {
	if err := validateRegistrationMethod(method, false); err != nil {
		return err
	}
	if handler == nil {
		return fmt.Errorf("%w: %s", ErrNilHandler, method)
	}
	if err := s.validateProfileMethod(method); err != nil {
		return err
	}
	return s.registerNotification(method, newRawNotificationEntry(method, handler))
}

func (s *Server) validateCapabilityRegistration(method, capability string, options []any) (string, any, error) {
	if err := s.validateProfileMethod(method); err != nil {
		return "", nil, err
	}
	if len(options) > 1 {
		return "", nil, fmt.Errorf("%w: %s accepts at most one options value", ErrInvalidCapability, method)
	}
	var option any
	if len(options) == 1 {
		option = options[0]
	}
	if capability == "" {
		if option != nil {
			return "", nil, fmt.Errorf("%w: %s has no server capability to refine", ErrInvalidCapability, method)
		}
		return "", nil, nil
	}
	normalized, err := normalizeCapabilityOptions(capability, option)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", method, err)
	}
	return capability, normalized, nil
}

func (s *Server) validateProfileMethod(method string) error {
	if s.profile == protocol.Profile317 && !lsp318.ProfileMethodAllowed(s.profile, nil, method) {
		return fmt.Errorf("%w: %s", ErrCapabilityUnsupported, method)
	}
	return nil
}

func validateRegistrationMethod(method string, runtimeOwned bool) error {
	if method == "" || strings.TrimSpace(method) != method {
		return fmt.Errorf("%w: %q", ErrInvalidMethod, method)
	}
	if runtimeOwned || isRuntimeMethod(method) || strings.HasPrefix(method, "$/") {
		return fmt.Errorf("%w: %s", ErrRuntimeMethod, method)
	}
	return nil
}

func isRuntimeMethod(method string) bool {
	switch method {
	case lsp318.Initialize.Method(), lsp318.Initialized.Method(), lsp318.Shutdown.Method(), lsp318.Exit.Method():
		return true
	default:
		return false
	}
}

func validateDirection(direction protocol.Direction) error {
	if direction == protocol.ClientToServer || direction == protocol.Both {
		return nil
	}
	return ErrInvalidDirection
}

func (s *Server) registerRequest(method string, entry *methodEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.served {
		return fmt.Errorf("%w: %s", ErrServerStarted, method)
	}
	if _, exists := s.requests[method]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateMethod, method)
	}
	if _, exists := s.notifications[method]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateMethod, method)
	}
	s.requests[method] = entry
	return nil
}

func (s *Server) registerNotification(method string, entry *methodEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.served {
		return fmt.Errorf("%w: %s", ErrServerStarted, method)
	}
	if _, exists := s.notifications[method]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateMethod, method)
	}
	if _, exists := s.requests[method]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateMethod, method)
	}
	s.notifications[method] = entry
	return nil
}

func (s *Server) requestEntry(method string) *methodEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.requests[method]
}

func (s *Server) notificationEntry(method string) (*methodEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.notifications[method]
	return entry, ok
}

func newTypedRequestEntry[P, R any](method string, handler RequestHandler[P, R]) *methodEntry {
	return &methodEntry{invoke: func(ctx context.Context, session *Session, raw jsontext.Value) (jsontext.Value, error) {
		params, err := decodeParams[P](raw)
		if err != nil {
			session.server.logger.Debug("server: invalid request params",
				"method", method, "session", session.id, "error", err)
			return nil, invalidParamsError()
		}
		result, err := handler(ctx, session, params)
		if err != nil {
			return nil, err
		}
		return encodeResult(session, result)
	}}
}

func newTypedNotificationEntry[P any](method string, handler NotificationHandler[P]) *methodEntry {
	return &methodEntry{invoke: func(ctx context.Context, session *Session, raw jsontext.Value) (jsontext.Value, error) {
		params, err := decodeParams[P](raw)
		if err != nil {
			session.server.logger.Debug("server: invalid notification params",
				"method", method, "session", session.id, "error", err)
			return nil, invalidParamsError()
		}
		return nil, handler(ctx, session, params)
	}}
}

func newRawRequestEntry(method string, handler RawRequestHandler) *methodEntry {
	return &methodEntry{invoke: func(ctx context.Context, session *Session, raw jsontext.Value) (jsontext.Value, error) {
		result, err := handler(ctx, session, cloneRaw(paramsOrNull(raw)))
		if err != nil {
			return nil, err
		}
		return normalizeRawResult(result)
	}}
}

func newRawNotificationEntry(_ string, handler RawNotificationHandler) *methodEntry {
	return &methodEntry{invoke: func(ctx context.Context, session *Session, raw jsontext.Value) (jsontext.Value, error) {
		return nil, handler(ctx, session, cloneRaw(paramsOrNull(raw)))
	}}
}

func paramsOrNull(raw jsontext.Value) jsontext.Value {
	if len(bytes.TrimSpace(raw)) == 0 {
		return jsontext.Value("null")
	}
	return raw
}

func cloneRaw(raw jsontext.Value) jsontext.Value {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	return bytes.Clone(trimmed)
}

func normalizeRawResult(raw jsontext.Value) (jsontext.Value, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return jsontext.Value("null"), nil
	}
	value := jsontext.Value(trimmed)
	if !value.IsValid() {
		return nil, errors.New("server: raw handler returned invalid JSON")
	}
	return bytes.Clone(trimmed), nil
}

func invalidParamsError() *jsonrpc.Error {
	return jsonrpc.NewError(jsonrpc.InvalidParams, "invalid params", nil)
}

func (s *Server) registerBuiltins() {
	s.addBuiltinNotification(lsp318.TextDocumentDidOpen, func(_ context.Context, session *Session, params lsp318.DidOpenTextDocumentParams) error {
		store := session.documentStore()
		if store == nil {
			return errors.New("server: document store is not initialized")
		}
		return store.DidOpen(params)
	})
	s.addBuiltinNotification(lsp318.TextDocumentDidChange, func(_ context.Context, session *Session, params lsp318.DidChangeTextDocumentParams) error {
		store := session.documentStore()
		if store == nil {
			return errors.New("server: document store is not initialized")
		}
		return store.DidChange(params)
	})
	s.addBuiltinNotification(lsp318.TextDocumentDidClose, func(_ context.Context, session *Session, params lsp318.DidCloseTextDocumentParams) error {
		store := session.documentStore()
		if store == nil {
			return errors.New("server: document store is not initialized")
		}
		return store.DidClose(params)
	})
	s.addBuiltinNotification(lsp318.TextDocumentDidSave, func(ctx context.Context, session *Session, params lsp318.DidSaveTextDocumentParams) error {
		store := session.documentStore()
		if store == nil {
			return errors.New("server: document store is not initialized")
		}
		return store.DidSave(ctx, params)
	})
	s.addBuiltinNotification(lsp318.TextDocumentWillSave, func(ctx context.Context, session *Session, params lsp318.WillSaveTextDocumentParams) error {
		store := session.documentStore()
		if store == nil {
			return errors.New("server: document store is not initialized")
		}
		return store.WillSave(ctx, params)
	})
	s.addBuiltinRequest(lsp318.TextDocumentWillSaveWaitUntil, func(ctx context.Context, session *Session, params lsp318.WillSaveTextDocumentParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
		store := session.documentStore()
		if store == nil {
			return protocol.Nullable[[]lsp318.TextEdit]{}, errors.New("server: document store is not initialized")
		}
		edits, err := store.WillSaveWaitUntil(ctx, params)
		if err != nil {
			return protocol.Nullable[[]lsp318.TextEdit]{}, err
		}
		return protocol.Some(edits), nil
	})
}

func (s *Server) addBuiltinRequest[P, R any](descriptor protocol.Request[P, R], handler RequestHandler[P, R]) {
	method := descriptor.Method()
	entry := newTypedRequestEntry(method, handler)
	entry.capability = descriptor.ServerCapability()
	s.requests[method] = entry
}

func (s *Server) addBuiltinNotification[P any](descriptor protocol.Notification[P], handler NotificationHandler[P]) {
	method := descriptor.Method()
	entry := newTypedNotificationEntry(method, handler)
	entry.capability = descriptor.ServerCapability()
	s.notifications[method] = entry
}
