package server

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/workspace"
)

var (
	// ErrClientUnavailable reports a client call before the session has a
	// connection.
	ErrClientUnavailable = errors.New("server: client connection unavailable")
	// ErrClientClosed reports a client call that failed because the session or
	// its connection ended.
	ErrClientClosed = errors.New("server: client connection closed")
	// ErrInvalidClientMethod reports a typed client call whose descriptor is
	// not a server-to-client request or has no method name.
	ErrInvalidClientMethod = errors.New("server: invalid client request method")
	// ErrInvalidClientResult reports a client response that could not be
	// decoded into the descriptor's result type.
	ErrInvalidClientResult = errors.New("server: invalid client result")
)

// ClientError carries the method and cause of a failed server-to-client
// request. Unwrap exposes JSON-RPC errors, cancellation and connection errors
// to errors.Is and errors.AsType.
type ClientError struct {
	Cause  error
	Method string
}

// Error describes the failed client request.
func (e *ClientError) Error() string {
	if e == nil {
		return ""
	}
	if e.Method == "" {
		return fmt.Sprintf("server: client request: %v", e.Cause)
	}
	return fmt.Sprintf("server: client request %s: %v", e.Method, e.Cause)
}

// Unwrap returns the underlying cause.
func (e *ClientError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Client sends typed LSP requests from the server to the connected client.
type Client struct {
	session *Session
}

var _ workspace.ConfigurationSource = (*Client)(nil)

// Client returns the session's server-to-client request proxy. It is separate
// from the inbound handler registry so method names on each side cannot
// collide.
func (s *Session) Client() *Client {
	return s.client
}

// Call sends the typed server-to-client request described by descriptor and
// decodes the response result into R. Params are encoded in the session's
// negotiated protocol profile. The returned error is a *ClientError wrapping
// a *jsonrpc.Error for client failures, context cancellation or a connection
// close.
func (c *Client) Call[P, R any](ctx context.Context, descriptor protocol.Request[P, R], params P) (R, error) {
	var zero R
	method := descriptor.Method()
	if c == nil || c.session == nil {
		return zero, &ClientError{Method: method, Cause: ErrClientUnavailable}
	}
	if method == "" || (descriptor.Direction() != protocol.ServerToClient && descriptor.Direction() != protocol.Both) {
		return zero, &ClientError{Method: method, Cause: ErrInvalidClientMethod}
	}
	if ctx == nil {
		return zero, &ClientError{Method: method, Cause: errors.New("server: nil context")}
	}
	if err := ctx.Err(); err != nil {
		return zero, &ClientError{Method: method, Cause: err}
	}
	session := c.session
	conn := session.connection()
	if conn == nil {
		return zero, &ClientError{Method: method, Cause: ErrClientUnavailable}
	}
	if err := session.ctx.Err(); err != nil {
		return zero, &ClientError{Method: method, Cause: fmt.Errorf("%w: %w", ErrClientClosed, err)}
	}
	encoded, err := session.encodeValue(params)
	if err != nil {
		return zero, &ClientError{Method: method, Cause: err}
	}
	callCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session.ctx, cancel) //nolint:contextcheck // The call ends when either caller context or session context ends.
	defer func() {
		stop()
		cancel()
	}()
	raw, err := conn.Call(callCtx, method, encoded)
	if err != nil {
		return zero, &ClientError{Method: method, Cause: clientCallCause(session, err)}
	}
	var result R
	if err := json.Unmarshal(raw, &result); err != nil {
		return zero, &ClientError{Method: method, Cause: fmt.Errorf("%w: %w", ErrInvalidClientResult, err)}
	}
	return result, nil
}

func clientCallCause(session *Session, err error) error {
	if errors.Is(err, ErrClientClosed) || errors.Is(err, jsonrpc.ErrConnClosed) {
		return fmt.Errorf("%w: %w", ErrClientClosed, err)
	}
	if session.ctx.Err() != nil {
		return fmt.Errorf("%w: %w", ErrClientClosed, err)
	}
	return err
}

// Notify sends the typed server-to-client notification described by descriptor
// in the session's negotiated protocol profile. The returned error is a
// *ClientError wrapping a connection or context failure.
func (c *Client) Notify[P any](ctx context.Context, descriptor protocol.Notification[P], params P) error {
	method := descriptor.Method()
	if c == nil || c.session == nil {
		return &ClientError{Method: method, Cause: ErrClientUnavailable}
	}
	if method == "" || (descriptor.Direction() != protocol.ServerToClient && descriptor.Direction() != protocol.Both) {
		return &ClientError{Method: method, Cause: ErrInvalidClientMethod}
	}
	if ctx == nil {
		return &ClientError{Method: method, Cause: errors.New("server: nil context")}
	}
	if err := ctx.Err(); err != nil {
		return &ClientError{Method: method, Cause: err}
	}
	session := c.session
	conn := session.connection()
	if conn == nil {
		return &ClientError{Method: method, Cause: ErrClientUnavailable}
	}
	if err := session.ctx.Err(); err != nil {
		return &ClientError{Method: method, Cause: fmt.Errorf("%w: %w", ErrClientClosed, err)}
	}
	encoded, err := session.encodeValue(params)
	if err != nil {
		return &ClientError{Method: method, Cause: err}
	}
	callCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session.ctx, cancel) //nolint:contextcheck // The send ends when either caller context or session context ends.
	defer func() {
		stop()
		cancel()
	}()
	if err := conn.Notify(callCtx, method, encoded); err != nil {
		return &ClientError{Method: method, Cause: clientCallCause(session, err)}
	}
	return nil
}

// Configuration implements workspace.ConfigurationSource through the typed
// workspace/configuration client request.
func (c *Client) Configuration(ctx context.Context, items []lsp318.ConfigurationItem) ([]lsp318.LSPAny, error) {
	return c.Call(ctx, lsp318.WorkspaceConfiguration, lsp318.ConfigurationParams{Items: items})
}
