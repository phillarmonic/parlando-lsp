// Package formatting provides provider contracts, capability registration and
// text-edit validation for textDocument/formatting, textDocument/rangeFormatting
// and optional textDocument/onTypeFormatting requests.
package formatting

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
const Feature = "formatting"

var (
	// ErrInvalidProvider reports a nil provider or a provider that does not
	// implement Provider.
	ErrInvalidProvider = errors.New("formatting: provider must implement Provider")
	// ErrInvalidOnTypeProvider reports OnTypeFormatting configured with a
	// provider that does not implement OnTypeProvider.
	ErrInvalidOnTypeProvider = errors.New("formatting: on-type formatting requires OnTypeProvider")
	// ErrInvalidOnTypeOptions reports malformed on-type formatting options.
	ErrInvalidOnTypeOptions = errors.New("formatting: on-type formatting requires a first trigger character")
	// ErrInvalidServer reports a nil *server.Server passed to Register.
	ErrInvalidServer = errors.New("formatting: server must not be nil")
	// ErrInvalidSession reports a nil *server.Session used by a formatting
	// handler.
	ErrInvalidSession = errors.New("formatting: session must not be nil")
	// ErrDocumentNotOpen reports a formatting request for a URI outside the
	// session's open document set.
	ErrDocumentNotOpen = errors.New("formatting: document is not open")
	// ErrInvalidFormatting reports an invalid formatting result. More specific
	// validation errors also match ErrInvalidEdit.
	ErrInvalidFormatting = errors.New("formatting: invalid formatting result")
	// ErrInvalidEdit reports a formatting text edit that is invalid or
	// overlaps another edit.
	ErrInvalidEdit = errors.New("formatting: invalid text edit")
)

// Provider computes whole-document formatting edits for one immutable
// snapshot. Providers must not mutate the snapshot, read files or maintain
// process-global state unless the application injects that dependency.
type Provider interface {
	Format(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error)
}

// RangeProvider handles textDocument/rangeFormatting. It is optional and
// registered when the provider implements it.
type RangeProvider interface {
	FormatRange(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentRangeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error)
}

// OnTypeProvider handles textDocument/onTypeFormatting. It is registered only
// when Options.OnTypeFormatting is configured and the provider implements it.
type OnTypeProvider interface {
	FormatOnType(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentOnTypeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error)
}

// RegistrationError is the shared provider-registration error model. It names
// the feature and LSP method whose registration failed and wraps the server's
// typed error so errors.Is and errors.As can inspect the cause.
type RegistrationError struct {
	Cause   error
	Feature string
	Method  string
}

// Error describes the failed formatting registration.
func (e *RegistrationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Feature == "" {
		return fmt.Sprintf("formatting: register %s: %v", e.Method, e.Cause)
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

// ValidationError reports which formatting result field failed validation.
type ValidationError struct {
	Cause error
	Field string
}

// Error describes the invalid formatting field.
func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("formatting: %s: %v", e.Field, e.Cause)
}

// Unwrap returns the validation cause.
func (e *ValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether the error matches ErrInvalidFormatting as well as its
// wrapped cause.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidFormatting
}

// Options declares the formatting capability options and configures optional
// range and on-type formatting. OnTypeFormatting is registered only when it is
// non-nil and the provider implements OnTypeProvider.
type Options struct {
	WorkDoneProgress      *bool
	RangeWorkDoneProgress *bool
	RangesSupport         *bool
	OnTypeFormatting      *lsp318.DocumentOnTypeFormattingOptions
}

// Manager registers the formatting methods supported by its provider.
type Manager struct {
	provider       Provider
	rangeProvider  RangeProvider
	onTypeProvider OnTypeProvider
	workDone       *bool
	rangeWorkDone  *bool
	rangesSupport  *bool
	onType         *lsp318.DocumentOnTypeFormattingOptions
}

// NewManager validates the provider and builds a formatting manager. A nil
// provider, or one that does not implement Provider, returns ErrInvalidProvider.
// A provider implementing RangeProvider also registers range formatting. When
// Options.OnTypeFormatting is configured the provider must implement
// OnTypeProvider or NewManager returns ErrInvalidOnTypeProvider.
func NewManager(provider any, options Options) (*Manager, error) {
	if provider == nil {
		return nil, ErrInvalidProvider
	}
	main, ok := provider.(Provider)
	if !ok || main == nil {
		return nil, ErrInvalidProvider
	}
	manager := &Manager{
		provider:      main,
		workDone:      cloneBool(options.WorkDoneProgress),
		rangeWorkDone: cloneBool(options.RangeWorkDoneProgress),
		rangesSupport: cloneBool(options.RangesSupport),
	}
	if typed, ok := provider.(RangeProvider); ok && typed != nil {
		manager.rangeProvider = typed
	}
	if options.OnTypeFormatting != nil {
		if options.OnTypeFormatting.FirstTriggerCharacter == "" {
			return nil, ErrInvalidOnTypeOptions
		}
		typed, ok := provider.(OnTypeProvider)
		if !ok || typed == nil {
			return nil, ErrInvalidOnTypeProvider
		}
		manager.onTypeProvider = typed
		manager.onType = cloneOnTypeOptions(options.OnTypeFormatting)
	}
	return manager, nil
}

// FormattingOptions returns the capability options computed for
// documentFormattingProvider.
func (m *Manager) FormattingOptions() lsp318.DocumentFormattingOptions {
	if m == nil {
		return lsp318.DocumentFormattingOptions{}
	}
	return lsp318.DocumentFormattingOptions{WorkDoneProgress: cloneBool(m.workDone)}
}

// RangeFormattingOptions returns the capability options computed for
// documentRangeFormattingProvider.
func (m *Manager) RangeFormattingOptions() lsp318.DocumentRangeFormattingOptions {
	if m == nil {
		return lsp318.DocumentRangeFormattingOptions{}
	}
	return lsp318.DocumentRangeFormattingOptions{
		WorkDoneProgress: cloneBool(m.rangeWorkDone),
		RangesSupport:    cloneBool(m.rangesSupport),
	}
}

// OnTypeFormattingOptions returns a copy of the configured on-type trigger
// options and whether on-type formatting is enabled.
func (m *Manager) OnTypeFormattingOptions() (lsp318.DocumentOnTypeFormattingOptions, bool) {
	if m == nil || m.onType == nil {
		return lsp318.DocumentOnTypeFormattingOptions{}, false
	}
	return *cloneOnTypeOptions(m.onType), true
}

// Register installs textDocument/formatting, textDocument/rangeFormatting when
// the provider implements RangeProvider, and textDocument/onTypeFormatting when
// configured. Capabilities derive from the registered handlers. Duplicate
// methods, unsupported capabilities or any other registration failure return a
// *RegistrationError naming the feature and method and wrapping the server
// error.
func (m *Manager) Register(srv *server.Server) error {
	if m == nil || m.provider == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentFormatting.Method(), Cause: ErrInvalidProvider}
	}
	if m.onType != nil && m.onTypeProvider == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentOnTypeFormatting.Method(), Cause: ErrInvalidOnTypeProvider}
	}
	if srv == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentFormatting.Method(), Cause: ErrInvalidServer}
	}
	var err error
	if m.workDone != nil {
		err = srv.HandleRequest(lsp318.TextDocumentFormatting, m.handleFormatting, lsp318.DocumentFormattingOptions{
			WorkDoneProgress: cloneBool(m.workDone),
		})
	} else {
		err = srv.HandleRequest(lsp318.TextDocumentFormatting, m.handleFormatting)
	}
	if err != nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentFormatting.Method(), Cause: err}
	}
	if m.rangeProvider != nil {
		if m.rangeWorkDone != nil || m.rangesSupport != nil {
			err = srv.HandleRequest(lsp318.TextDocumentRangeFormatting, m.handleRangeFormatting, lsp318.DocumentRangeFormattingOptions{
				WorkDoneProgress: cloneBool(m.rangeWorkDone),
				RangesSupport:    cloneBool(m.rangesSupport),
			})
		} else {
			err = srv.HandleRequest(lsp318.TextDocumentRangeFormatting, m.handleRangeFormatting)
		}
		if err != nil {
			return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentRangeFormatting.Method(), Cause: err}
		}
	}
	if m.onTypeProvider != nil && m.onType != nil {
		err = srv.HandleRequest(lsp318.TextDocumentOnTypeFormatting, m.handleOnTypeFormatting, *cloneOnTypeOptions(m.onType))
		if err != nil {
			return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentOnTypeFormatting.Method(), Cause: err}
		}
	}
	return nil
}

func (m *Manager) handleFormatting(ctx context.Context, session *server.Session, params lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[[]lsp318.TextEdit](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[[]lsp318.TextEdit](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	result, err := m.provider.Format(ctx, snapshot, params)
	if err != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), fmt.Errorf("formatting: provider: %w", err)
	}
	return finishEdits(ctx, snapshot, result)
}

func (m *Manager) handleRangeFormatting(ctx context.Context, session *server.Session, params lsp318.DocumentRangeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[[]lsp318.TextEdit](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[[]lsp318.TextEdit](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	if rangeErr := snapshot.ValidateRange(params.Range); rangeErr != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), &ValidationError{Field: "range", Cause: rangeErr}
	}
	result, err := m.rangeProvider.FormatRange(ctx, snapshot, params)
	if err != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), fmt.Errorf("formatting: range provider: %w", err)
	}
	return finishEdits(ctx, snapshot, result)
}

func (m *Manager) handleOnTypeFormatting(ctx context.Context, session *server.Session, params lsp318.DocumentOnTypeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[[]lsp318.TextEdit](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[[]lsp318.TextEdit](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	if _, posErr := snapshot.OffsetAt(params.Position); posErr != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), &ValidationError{Field: "position", Cause: posErr}
	}
	if params.Ch == "" {
		return protocol.NullOf[[]lsp318.TextEdit](), &ValidationError{Field: "ch", Cause: fmt.Errorf("%w: trigger character must not be empty", ErrInvalidFormatting)}
	}
	result, err := m.onTypeProvider.FormatOnType(ctx, snapshot, params)
	if err != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), fmt.Errorf("formatting: on-type provider: %w", err)
	}
	return finishEdits(ctx, snapshot, result)
}

func finishEdits(ctx context.Context, snapshot *document.Snapshot, result protocol.Nullable[[]lsp318.TextEdit]) (protocol.Nullable[[]lsp318.TextEdit], error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), ctxErr
	}
	if result.IsAbsent() || result.IsNull() {
		return protocol.NullOf[[]lsp318.TextEdit](), nil
	}
	edits, hasValue := result.Get()
	if !hasValue {
		return protocol.NullOf[[]lsp318.TextEdit](), nil
	}
	prepared, err := validateEdits(snapshot, edits)
	if err != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), err
	}
	return protocol.Some(prepared), nil
}

func validateEdits(snapshot *document.Snapshot, edits []lsp318.TextEdit) ([]lsp318.TextEdit, error) {
	if _, err := document.ApplyTextEdits(snapshot, edits); err != nil {
		return nil, &ValidationError{
			Field: "edits",
			Cause: fmt.Errorf("%w: %w", ErrInvalidEdit, err),
		}
	}
	if edits == nil {
		return []lsp318.TextEdit{}, nil
	}
	return slices.Clone(edits), nil
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneOnTypeOptions(options *lsp318.DocumentOnTypeFormattingOptions) *lsp318.DocumentOnTypeFormattingOptions {
	if options == nil {
		return nil
	}
	return &lsp318.DocumentOnTypeFormattingOptions{
		FirstTriggerCharacter: options.FirstTriggerCharacter,
		MoreTriggerCharacter:  slices.Clone(options.MoreTriggerCharacter),
	}
}

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
