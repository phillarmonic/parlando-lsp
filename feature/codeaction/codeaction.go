// Package codeaction provides provider contracts, capability registration and
// result validation for textDocument/codeAction and optional codeAction/resolve
// requests.
package codeaction

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

// Feature is the feature name carried by registration errors for this package.
const Feature = "codeaction"

var (
	// ErrInvalidProvider reports a nil Provider passed to NewManager.
	ErrInvalidProvider = errors.New("codeaction: provider must not be nil")
	// ErrInvalidResolver reports ResolveProvider enabled with a provider that
	// does not implement Resolver.
	ErrInvalidResolver = errors.New("codeaction: resolve provider must implement Resolver")
	// ErrInvalidServer reports a nil *server.Server passed to Register.
	ErrInvalidServer = errors.New("codeaction: server must not be nil")
	// ErrInvalidSession reports a nil *server.Session used by a code action
	// handler.
	ErrInvalidSession = errors.New("codeaction: session must not be nil")
	// ErrDocumentNotOpen reports a code action request for a URI outside the
	// session's open document set.
	ErrDocumentNotOpen = errors.New("codeaction: document is not open")
	// ErrInvalidCodeAction reports an invalid code action, command or workspace
	// edit result. More specific validation errors also match ErrInvalidEdit,
	// ErrInvalidWorkspaceEdit or ErrInvalidResult.
	ErrInvalidCodeAction = errors.New("codeaction: invalid code action result")
	// ErrInvalidWorkspaceEdit reports a code action WorkspaceEdit rejected by
	// workspace.Edit validation.
	ErrInvalidWorkspaceEdit = errors.New("codeaction: invalid workspace edit")
	// ErrInvalidEdit reports a code action text edit that is invalid or
	// overlaps another edit.
	ErrInvalidEdit = errors.New("codeaction: invalid text edit")
	// ErrInvalidResult reports a result union member outside the generated
	// Command/CodeAction variants.
	ErrInvalidResult = errors.New("codeaction: result must hold Command or CodeAction")
)

// Provider computes code actions for one immutable document snapshot.
// Providers must not mutate the snapshot, read files or maintain process-global
// state unless the application injects that dependency. Returning a nil slice
// is treated as an empty list.
type Provider interface {
	CodeActions(ctx context.Context, snapshot *document.Snapshot, params lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error)
}

// Resolver resolves additional fields for a code action on codeAction/resolve.
// A provider implements both Provider and Resolver when ResolveProvider is
// enabled.
type Resolver interface {
	Resolve(ctx context.Context, action lsp318.CodeAction) (lsp318.CodeAction, error)
}

// RegistrationError is the shared provider-registration error model. It names
// the feature and LSP method whose registration failed and wraps the server's
// typed error so errors.Is and errors.As can inspect the cause.
type RegistrationError struct {
	Cause   error
	Feature string
	Method  string
}

// Error describes the failed code action registration.
func (e *RegistrationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Feature == "" {
		return fmt.Sprintf("codeaction: register %s: %v", e.Method, e.Cause)
	}
	return fmt.Sprintf("%s: register %s: %v", e.Feature, e.Method, e.Cause)
}

// Unwrap returns the underlying registration error.
func (e *RegistrationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// ValidationError reports which code action result field failed validation.
type ValidationError struct {
	Cause error
	Field string
	Index int
}

// Error describes the invalid code action field.
func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Index < 0 {
		return fmt.Sprintf("codeaction: %s: %v", e.Field, e.Cause)
	}
	return fmt.Sprintf("codeaction: action %d %s: %v", e.Index, e.Field, e.Cause)
}

// Unwrap returns the validation cause.
func (e *ValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether the error matches ErrInvalidCodeAction as well as its
// wrapped cause.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidCodeAction
}

// Options declares the provider's code action capability options and enables
// codeAction/resolve.
type Options struct {
	WorkDoneProgress *bool
	CodeActionKinds  []lsp318.CodeActionKind
	Documentation    []lsp318.CodeActionKindDocumentation
	ResolveProvider  bool
}

// Manager registers code action handlers on a server using one Provider.
type Manager struct {
	provider      Provider
	resolver      Resolver
	workDone      *bool
	kinds         []lsp318.CodeActionKind
	documentation []lsp318.CodeActionKindDocumentation
	resolve       bool
}

// NewManager validates the provider and its declared options. A nil provider
// returns ErrInvalidProvider. Enabling ResolveProvider with a provider that
// does not implement Resolver returns ErrInvalidResolver.
func NewManager(provider Provider, options Options) (*Manager, error) {
	if provider == nil {
		return nil, ErrInvalidProvider
	}
	var resolver Resolver
	if options.ResolveProvider {
		typed, ok := provider.(Resolver)
		if !ok || typed == nil {
			return nil, ErrInvalidResolver
		}
		resolver = typed
	}
	return &Manager{
		provider:      provider,
		resolver:      resolver,
		workDone:      cloneBool(options.WorkDoneProgress),
		kinds:         slices.Clone(options.CodeActionKinds),
		documentation: cloneDocumentation(options.Documentation),
		resolve:       options.ResolveProvider,
	}, nil
}

// CodeActionOptions returns the capability options computed for registration.
// Declared kinds, documentation, resolve support and work-done progress are
// present; unconfigured fields remain nil.
func (m *Manager) CodeActionOptions() lsp318.CodeActionOptions {
	if m == nil {
		return lsp318.CodeActionOptions{}
	}
	options := lsp318.CodeActionOptions{
		WorkDoneProgress: cloneBool(m.workDone),
		CodeActionKinds:  slices.Clone(m.kinds),
		Documentation:    cloneDocumentation(m.documentation),
	}
	if m.resolve {
		options.ResolveProvider = new(true)
	}
	return options
}

// Register installs textDocument/codeAction and, when ResolveProvider is true,
// codeAction/resolve. Duplicate methods, unsupported capabilities or any other
// registration failure return a *RegistrationError naming the feature and
// method and wrapping the server error.
func (m *Manager) Register(srv *server.Server) error {
	if m == nil || m.provider == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentCodeAction.Method(), Cause: ErrInvalidProvider}
	}
	if m.resolve && m.resolver == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.CodeActionResolve.Method(), Cause: ErrInvalidResolver}
	}
	if srv == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentCodeAction.Method(), Cause: ErrInvalidServer}
	}
	options := m.CodeActionOptions()
	if options.WorkDoneProgress != nil || len(options.CodeActionKinds) > 0 ||
		len(options.Documentation) > 0 || options.ResolveProvider != nil {
		if err := srv.HandleRequest(lsp318.TextDocumentCodeAction, m.handleCodeActions, options); err != nil {
			return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentCodeAction.Method(), Cause: err}
		}
	} else if err := srv.HandleRequest(lsp318.TextDocumentCodeAction, m.handleCodeActions); err != nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentCodeAction.Method(), Cause: err}
	}
	if m.resolve {
		if err := srv.HandleRequest(lsp318.CodeActionResolve, m.handleResolve); err != nil {
			return &RegistrationError{Feature: Feature, Method: lsp318.CodeActionResolve.Method(), Cause: err}
		}
	}
	return nil
}

func (m *Manager) handleCodeActions(ctx context.Context, session *server.Session, params lsp318.CodeActionParams) (protocol.Nullable[[]lsp318.TextDocumentCodeActionResult], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[[]lsp318.TextDocumentCodeActionResult](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[[]lsp318.TextDocumentCodeActionResult](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[[]lsp318.TextDocumentCodeActionResult](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	if rangeErr := snapshot.ValidateRange(params.Range); rangeErr != nil {
		return protocol.NullOf[[]lsp318.TextDocumentCodeActionResult](), &ValidationError{Field: "range", Cause: rangeErr}
	}
	results, err := m.provider.CodeActions(ctx, snapshot, params)
	if err != nil {
		return protocol.NullOf[[]lsp318.TextDocumentCodeActionResult](), fmt.Errorf("codeaction: provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[[]lsp318.TextDocumentCodeActionResult](), ctxErr
	}
	prepared, prepareErr := prepareResults(snapshot, session, session.ClientCapabilities(), results)
	if prepareErr != nil {
		return protocol.NullOf[[]lsp318.TextDocumentCodeActionResult](), prepareErr
	}
	return protocol.Some(prepared), nil
}

func (m *Manager) handleResolve(ctx context.Context, session *server.Session, action lsp318.CodeAction) (lsp318.CodeAction, error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return lsp318.CodeAction{}, ctxErr
	}
	if session == nil {
		return lsp318.CodeAction{}, ErrInvalidSession
	}
	resolved, err := m.resolver.Resolve(ctx, action)
	if err != nil {
		return lsp318.CodeAction{}, fmt.Errorf("codeaction: resolve provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return lsp318.CodeAction{}, ctxErr
	}
	shaped, field, shapeErr := prepareCodeAction(session, nil, session.ClientCapabilities(), resolved)
	if shapeErr != nil {
		return lsp318.CodeAction{}, &ValidationError{Index: -1, Field: "resolve." + field, Cause: shapeErr}
	}
	return shaped, nil
}

func prepareResults(snapshot *document.Snapshot, session *server.Session, capabilities lsp318.ClientCapabilities, results []lsp318.TextDocumentCodeActionResult) ([]lsp318.TextDocumentCodeActionResult, error) {
	prepared := make([]lsp318.TextDocumentCodeActionResult, len(results))
	for index, result := range results {
		shaped, err := prepareResult(snapshot, session, capabilities, index, result)
		if err != nil {
			return nil, err
		}
		prepared[index] = shaped
	}
	return prepared, nil
}

func cloneDocumentation(documentation []lsp318.CodeActionKindDocumentation) []lsp318.CodeActionKindDocumentation {
	if len(documentation) == 0 {
		return nil
	}
	cloned := make([]lsp318.CodeActionKindDocumentation, len(documentation))
	for index, entry := range documentation {
		cloned[index] = lsp318.CodeActionKindDocumentation{
			Kind:    entry.Kind,
			Command: cloneCommand(entry.Command),
		}
	}
	return cloned
}

func cloneCommand(command lsp318.Command) lsp318.Command {
	cloned := lsp318.Command{
		Title:   command.Title,
		Command: command.Command,
	}
	if command.Tooltip != nil {
		tooltip := *command.Tooltip
		cloned.Tooltip = &tooltip
	}
	if command.Arguments != nil {
		cloned.Arguments = make([]lsp318.LSPAny, len(command.Arguments))
		for index, argument := range command.Arguments {
			cloned.Arguments[index] = argument.Clone()
		}
	}
	return cloned
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
