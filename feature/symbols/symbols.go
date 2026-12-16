// Package symbols provides provider contracts and validation for
// textDocument/documentSymbol and optional workspace/symbol requests.
package symbols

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
const Feature = "symbols"

var (
	// ErrInvalidProvider reports a nil Provider passed to NewManager.
	ErrInvalidProvider = errors.New("symbols: provider must not be nil")
	// ErrInvalidWorkspaceProvider reports WorkspaceSymbols enabled with a
	// provider that does not implement WorkspaceProvider.
	ErrInvalidWorkspaceProvider = errors.New("symbols: workspace symbols provider must implement WorkspaceProvider")
	// ErrInvalidServer reports a nil *server.Server passed to Register.
	ErrInvalidServer = errors.New("symbols: server must not be nil")
	// ErrInvalidSession reports a nil *server.Session used by a symbol handler.
	ErrInvalidSession = errors.New("symbols: session must not be nil")
	// ErrDocumentNotOpen reports a document symbol request for a URI outside the
	// session's open document set.
	ErrDocumentNotOpen = errors.New("symbols: document is not open")
	// ErrInvalidSymbolResult reports a malformed symbol result. More specific
	// validation errors also match ErrInvalidSymbol, ErrInvalidEnum or
	// ErrInvalidResult.
	ErrInvalidSymbolResult = errors.New("symbols: invalid symbol result")
	// ErrInvalidSymbol reports a symbol range, selection range or containment
	// failure.
	ErrInvalidSymbol = errors.New("symbols: invalid symbol")
	// ErrInvalidEnum reports a symbol kind or tag outside the generated lsp318
	// values.
	ErrInvalidEnum = errors.New("symbols: invalid symbol enum")
	// ErrInvalidResult reports a provider result that is neither a hierarchical
	// document symbol slice nor a flat symbol information slice.
	ErrInvalidResult = errors.New("symbols: result must hold a supported symbol slice")
)

// Provider computes document symbols for one immutable document snapshot.
// Providers must not mutate the snapshot, read files or maintain process-global
// state unless the application injects that dependency.
type Provider interface {
	DocumentSymbols(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error)
}

// WorkspaceProvider computes project-wide symbols from the session's immutable
// open document snapshots. It is used when Options.WorkspaceSymbols is true.
type WorkspaceProvider interface {
	WorkspaceSymbols(ctx context.Context, snapshots []*document.Snapshot, params lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error)
}

// RegistrationError is the shared provider-registration error model. It names
// the feature and LSP method whose registration failed and wraps the server's
// typed error so errors.Is and errors.As can inspect the cause.
type RegistrationError struct {
	Cause   error
	Feature string
	Method  string
}

// Error describes the failed symbol registration.
func (e *RegistrationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Feature == "" {
		return fmt.Sprintf("symbols: register %s: %v", e.Method, e.Cause)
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

// ValidationError reports which symbol result field failed validation.
type ValidationError struct {
	Cause error
	Field string
}

// Error describes the invalid symbol field.
func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("symbols: %s: %v", e.Field, e.Cause)
}

// Unwrap returns the validation cause.
func (e *ValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether the error matches ErrInvalidSymbolResult as well as its
// wrapped cause.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidSymbolResult
}

// Options declares the symbol capability options and enables workspace/symbol.
type Options struct {
	Label            *string
	WorkDoneProgress *bool
	WorkspaceSymbols bool
}

// Manager registers symbol handlers on a server using one Provider.
type Manager struct {
	provider         Provider
	workspace        WorkspaceProvider
	label            *string
	workDone         *bool
	workspaceSymbols bool
}

// NewManager validates the provider and its declared options. A nil provider
// returns ErrInvalidProvider. Enabling WorkspaceSymbols with a provider that
// does not implement WorkspaceProvider returns ErrInvalidWorkspaceProvider.
func NewManager(provider Provider, options Options) (*Manager, error) {
	if provider == nil {
		return nil, ErrInvalidProvider
	}
	var workspace WorkspaceProvider
	if options.WorkspaceSymbols {
		typed, ok := provider.(WorkspaceProvider)
		if !ok || typed == nil {
			return nil, ErrInvalidWorkspaceProvider
		}
		workspace = typed
	}
	return &Manager{
		provider:         provider,
		workspace:        workspace,
		label:            cloneString(options.Label),
		workDone:         cloneBool(options.WorkDoneProgress),
		workspaceSymbols: options.WorkspaceSymbols,
	}, nil
}

// DocumentSymbolOptions returns a copy of the computed document symbol
// capability options. Unconfigured fields remain nil.
func (m *Manager) DocumentSymbolOptions() lsp318.DocumentSymbolOptions {
	if m == nil {
		return lsp318.DocumentSymbolOptions{}
	}
	return lsp318.DocumentSymbolOptions{
		WorkDoneProgress: cloneBool(m.workDone),
		Label:            cloneString(m.label),
	}
}

// WorkspaceSymbolOptions returns a copy of the computed workspace symbol
// capability options. Unconfigured fields remain nil.
func (m *Manager) WorkspaceSymbolOptions() lsp318.WorkspaceSymbolOptions {
	if m == nil {
		return lsp318.WorkspaceSymbolOptions{}
	}
	return lsp318.WorkspaceSymbolOptions{
		WorkDoneProgress: cloneBool(m.workDone),
	}
}

// Register installs textDocument/documentSymbol and, when WorkspaceSymbols is
// true, workspace/symbol. Duplicate methods, unsupported capabilities or any
// other registration failure return a *RegistrationError naming the feature
// and method and wrapping the server error.
func (m *Manager) Register(srv *server.Server) error {
	if m == nil || m.provider == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentDocumentSymbol.Method(), Cause: ErrInvalidProvider}
	}
	if m.workspaceSymbols && m.workspace == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.WorkspaceSymbolMethod.Method(), Cause: ErrInvalidWorkspaceProvider}
	}
	if srv == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentDocumentSymbol.Method(), Cause: ErrInvalidServer}
	}
	documentOptions := m.DocumentSymbolOptions()
	var err error
	if documentOptions.WorkDoneProgress != nil || documentOptions.Label != nil {
		err = srv.HandleRequest(lsp318.TextDocumentDocumentSymbol, m.handleDocumentSymbols, documentOptions)
	} else {
		err = srv.HandleRequest(lsp318.TextDocumentDocumentSymbol, m.handleDocumentSymbols)
	}
	if err != nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentDocumentSymbol.Method(), Cause: err}
	}
	if m.workspaceSymbols {
		workspaceOptions := m.WorkspaceSymbolOptions()
		if workspaceOptions.WorkDoneProgress != nil {
			err = srv.HandleRequest(lsp318.WorkspaceSymbolMethod, m.handleWorkspaceSymbols, workspaceOptions)
		} else {
			err = srv.HandleRequest(lsp318.WorkspaceSymbolMethod, m.handleWorkspaceSymbols)
		}
		if err != nil {
			return &RegistrationError{Feature: Feature, Method: lsp318.WorkspaceSymbolMethod.Method(), Cause: err}
		}
	}
	return nil
}

func (m *Manager) handleDocumentSymbols(ctx context.Context, session *server.Session, params lsp318.DocumentSymbolParams) (protocol.Nullable[lsp318.TextDocumentDocumentSymbolResult], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.TextDocumentDocumentSymbolResult](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[lsp318.TextDocumentDocumentSymbolResult](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[lsp318.TextDocumentDocumentSymbolResult](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	result, err := m.provider.DocumentSymbols(ctx, snapshot, params)
	if err != nil {
		return protocol.NullOf[lsp318.TextDocumentDocumentSymbolResult](), fmt.Errorf("symbols: provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.TextDocumentDocumentSymbolResult](), ctxErr
	}
	shaped, shapeErr := prepareDocumentSymbols(snapshot, session, session.ClientCapabilities(), result)
	if shapeErr != nil {
		return protocol.NullOf[lsp318.TextDocumentDocumentSymbolResult](), shapeErr
	}
	return protocol.Some(shaped), nil
}

func (m *Manager) handleWorkspaceSymbols(ctx context.Context, session *server.Session, params lsp318.WorkspaceSymbolParams) (protocol.Nullable[lsp318.WorkspaceSymbolResult], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.WorkspaceSymbolResult](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[lsp318.WorkspaceSymbolResult](), ErrInvalidSession
	}
	snapshots := session.Snapshots()
	result, err := m.workspace.WorkspaceSymbols(ctx, snapshots, params)
	if err != nil {
		return protocol.NullOf[lsp318.WorkspaceSymbolResult](), fmt.Errorf("symbols: workspace provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.WorkspaceSymbolResult](), ctxErr
	}
	shaped, shapeErr := prepareWorkspaceSymbols(session, session.ClientCapabilities(), result)
	if shapeErr != nil {
		return protocol.NullOf[lsp318.WorkspaceSymbolResult](), shapeErr
	}
	return protocol.Some(shaped), nil
}

func prepareDocumentSymbols(snapshot *document.Snapshot, session *server.Session, capabilities lsp318.ClientCapabilities, result lsp318.TextDocumentDocumentSymbolResult) (lsp318.TextDocumentDocumentSymbolResult, error) {
	switch value := result.Value.(type) {
	case []lsp318.DocumentSymbol:
		prepared := make([]lsp318.DocumentSymbol, len(value))
		for index, symbol := range value {
			validated, err := validateDocumentSymbol(snapshot, symbol, nil, fmt.Sprintf("symbols[%d]", index))
			if err != nil {
				return lsp318.TextDocumentDocumentSymbolResult{}, err
			}
			prepared[index] = validated
		}
		if clientSupportsHierarchical(capabilities) {
			return lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol(prepared), nil
		}
		return lsp318.NewTextDocumentDocumentSymbolResultFromSliceSymbolInformation(flattenDocumentSymbols(snapshot.URI().String(), prepared)), nil
	case []lsp318.SymbolInformation:
		prepared, err := prepareSymbolInformation(snapshot, session, value)
		if err != nil {
			return lsp318.TextDocumentDocumentSymbolResult{}, err
		}
		return lsp318.NewTextDocumentDocumentSymbolResultFromSliceSymbolInformation(prepared), nil
	default:
		return lsp318.TextDocumentDocumentSymbolResult{}, &ValidationError{Field: "result", Cause: ErrInvalidResult}
	}
}

func prepareWorkspaceSymbols(session *server.Session, capabilities lsp318.ClientCapabilities, result lsp318.WorkspaceSymbolResult) (lsp318.WorkspaceSymbolResult, error) {
	switch value := result.Value.(type) {
	case []lsp318.SymbolInformation:
		prepared := make([]lsp318.SymbolInformation, len(value))
		for index, symbol := range value {
			if err := validateSymbolInformation(nil, session, symbol, fmt.Sprintf("symbols[%d]", index)); err != nil {
				return lsp318.WorkspaceSymbolResult{}, err
			}
			prepared[index] = symbol
		}
		return lsp318.NewWorkspaceSymbolResultFromSliceSymbolInformation(prepared), nil
	case []lsp318.WorkspaceSymbol:
		prepared := make([]lsp318.WorkspaceSymbol, len(value))
		for index, symbol := range value {
			validated, err := validateWorkspaceSymbol(session, symbol, fmt.Sprintf("symbols[%d]", index))
			if err != nil {
				return lsp318.WorkspaceSymbolResult{}, err
			}
			prepared[index] = validated
		}
		if clientSupportsWorkspaceSymbols(capabilities) {
			return lsp318.NewWorkspaceSymbolResultFromSliceWorkspaceSymbol(prepared), nil
		}
		flat := make([]lsp318.SymbolInformation, len(prepared))
		for index, symbol := range prepared {
			location, ok := symbol.Location.Value.(lsp318.Location)
			if !ok {
				return lsp318.WorkspaceSymbolResult{}, &ValidationError{
					Field: fmt.Sprintf("symbols[%d].location", index),
					Cause: fmt.Errorf("%w: workspace symbol without a range requires workspace.symbol.resolveSupport", ErrInvalidSymbol),
				}
			}
			flat[index] = lsp318.SymbolInformation{
				Name:          symbol.Name,
				Kind:          symbol.Kind,
				Tags:          slices.Clone(symbol.Tags),
				ContainerName: cloneString(symbol.ContainerName),
				Location:      location,
			}
		}
		return lsp318.NewWorkspaceSymbolResultFromSliceSymbolInformation(flat), nil
	default:
		return lsp318.WorkspaceSymbolResult{}, &ValidationError{Field: "result", Cause: ErrInvalidResult}
	}
}

func prepareSymbolInformation(snapshot *document.Snapshot, session *server.Session, symbols []lsp318.SymbolInformation) ([]lsp318.SymbolInformation, error) {
	prepared := make([]lsp318.SymbolInformation, len(symbols))
	for index, symbol := range symbols {
		if err := validateSymbolInformation(snapshot, session, symbol, fmt.Sprintf("symbols[%d]", index)); err != nil {
			return nil, err
		}
		prepared[index] = symbol
	}
	return prepared, nil
}

func validateDocumentSymbol(snapshot *document.Snapshot, symbol lsp318.DocumentSymbol, parentRange *lsp318.Range, path string) (lsp318.DocumentSymbol, error) {
	if err := validateKindAndTags(symbol.Kind, symbol.Tags, path); err != nil {
		return lsp318.DocumentSymbol{}, err
	}
	if rangeErr := snapshot.ValidateRange(symbol.Range); rangeErr != nil {
		return lsp318.DocumentSymbol{}, &ValidationError{Field: path + ".range", Cause: fmt.Errorf("%w: %w", ErrInvalidSymbol, rangeErr)}
	}
	if rangeErr := snapshot.ValidateRange(symbol.SelectionRange); rangeErr != nil {
		return lsp318.DocumentSymbol{}, &ValidationError{Field: path + ".selectionRange", Cause: fmt.Errorf("%w: %w", ErrInvalidSymbol, rangeErr)}
	}
	contained, containsErr := snapshot.ContainsRange(symbol.Range, symbol.SelectionRange)
	if containsErr != nil {
		return lsp318.DocumentSymbol{}, &ValidationError{Field: path + ".selectionRange", Cause: fmt.Errorf("%w: %w", ErrInvalidSymbol, containsErr)}
	}
	if !contained {
		return lsp318.DocumentSymbol{}, &ValidationError{
			Field: path + ".selectionRange",
			Cause: fmt.Errorf("%w: selectionRange must be contained in range", ErrInvalidSymbol),
		}
	}
	if parentRange != nil {
		inParent, parentErr := snapshot.ContainsRange(*parentRange, symbol.Range)
		if parentErr != nil {
			return lsp318.DocumentSymbol{}, &ValidationError{Field: path + ".range", Cause: fmt.Errorf("%w: %w", ErrInvalidSymbol, parentErr)}
		}
		if !inParent {
			return lsp318.DocumentSymbol{}, &ValidationError{
				Field: path + ".range",
				Cause: fmt.Errorf("%w: child range must be contained in parent range", ErrInvalidSymbol),
			}
		}
	}
	validated := symbol
	validated.Tags = slices.Clone(symbol.Tags)
	if symbol.Children != nil {
		children := make([]lsp318.DocumentSymbol, len(symbol.Children))
		parent := symbol.Range
		for index, child := range symbol.Children {
			shaped, childErr := validateDocumentSymbol(snapshot, child, &parent, fmt.Sprintf("%s.children[%d]", path, index))
			if childErr != nil {
				return lsp318.DocumentSymbol{}, childErr
			}
			children[index] = shaped
		}
		validated.Children = children
	}
	return validated, nil
}

func validateSymbolInformation(source *document.Snapshot, session *server.Session, symbol lsp318.SymbolInformation, path string) error {
	if err := validateKindAndTags(symbol.Kind, symbol.Tags, path); err != nil {
		return err
	}
	if err := validateSymbolLocation(source, session, symbol.Location); err != nil {
		return &ValidationError{Field: path + ".location", Cause: err}
	}
	return nil
}

func validateWorkspaceSymbol(session *server.Session, symbol lsp318.WorkspaceSymbol, path string) (lsp318.WorkspaceSymbol, error) {
	if err := validateKindAndTags(symbol.Kind, symbol.Tags, path); err != nil {
		return lsp318.WorkspaceSymbol{}, err
	}
	switch location := symbol.Location.Value.(type) {
	case lsp318.Location:
		if err := validateSymbolLocation(nil, session, location); err != nil {
			return lsp318.WorkspaceSymbol{}, &ValidationError{Field: path + ".location", Cause: err}
		}
	case lsp318.LocationUriOnly:
		if _, err := document.ParseURI(location.URI); err != nil {
			return lsp318.WorkspaceSymbol{}, &ValidationError{
				Field: path + ".location.uri",
				Cause: fmt.Errorf("%w: %w", ErrInvalidSymbol, err),
			}
		}
	default:
		return lsp318.WorkspaceSymbol{}, &ValidationError{
			Field: path + ".location",
			Cause: fmt.Errorf("%w: unsupported workspace symbol location %T", ErrInvalidSymbol, symbol.Location.Value),
		}
	}
	symbol.Tags = slices.Clone(symbol.Tags)
	symbol.Data = symbol.Data.Clone()
	return symbol, nil
}

func validateKindAndTags(kind lsp318.SymbolKind, tags []lsp318.SymbolTag, path string) error {
	if !kind.Valid() {
		return &ValidationError{Field: path + ".kind", Cause: fmt.Errorf("%w: kind %d", ErrInvalidEnum, kind)}
	}
	for index, tag := range tags {
		if !tag.Valid() {
			return &ValidationError{Field: fmt.Sprintf("%s.tags[%d]", path, index), Cause: fmt.Errorf("%w: tag %d", ErrInvalidEnum, tag)}
		}
	}
	return nil
}

func validateSymbolLocation(source *document.Snapshot, session *server.Session, location lsp318.Location) error {
	target, found, err := targetSnapshot(source, session, location.URI)
	if err != nil {
		return err
	}
	if found {
		if rangeErr := target.ValidateRange(location.Range); rangeErr != nil {
			return fmt.Errorf("%w: range: %w", ErrInvalidSymbol, rangeErr)
		}
		return nil
	}
	if document.ComparePositions(location.Range.End, location.Range.Start) < 0 {
		return fmt.Errorf("%w: range: %w", ErrInvalidSymbol, &document.RangeError{
			Start:  location.Range.Start,
			End:    location.Range.End,
			Reason: "end before start",
		})
	}
	return nil
}

func targetSnapshot(source *document.Snapshot, session *server.Session, rawURI string) (*document.Snapshot, bool, error) {
	uri, err := document.ParseURI(rawURI)
	if err != nil {
		return nil, false, fmt.Errorf("%w: uri: %w", ErrInvalidSymbol, err)
	}
	if source != nil && uri.Equal(source.URI()) {
		return source, true, nil
	}
	if session != nil {
		if other, ok := session.Snapshot(uri.String()); ok {
			return other, true, nil
		}
	}
	return nil, false, nil
}

func flattenDocumentSymbols(uri string, symbols []lsp318.DocumentSymbol) []lsp318.SymbolInformation {
	flat := make([]lsp318.SymbolInformation, 0)
	var walk func([]lsp318.DocumentSymbol, *string)
	walk = func(children []lsp318.DocumentSymbol, container *string) {
		for _, symbol := range children {
			flat = append(flat, lsp318.SymbolInformation{
				Name:          symbol.Name,
				Kind:          symbol.Kind,
				Tags:          slices.Clone(symbol.Tags),
				ContainerName: cloneString(container),
				Deprecated:    cloneBool(symbol.Deprecated), //nolint:staticcheck // Deprecated is preserved for clients that still read the legacy field.
				Location: lsp318.Location{
					URI:   uri,
					Range: symbol.Range,
				},
			})
			name := symbol.Name
			walk(symbol.Children, &name)
		}
	}
	walk(symbols, nil)
	return flat
}

func clientSupportsHierarchical(capabilities lsp318.ClientCapabilities) bool {
	if capabilities.TextDocument == nil || capabilities.TextDocument.DocumentSymbol == nil {
		return false
	}
	return boolValue(capabilities.TextDocument.DocumentSymbol.HierarchicalDocumentSymbolSupport)
}

func clientSupportsWorkspaceSymbols(capabilities lsp318.ClientCapabilities) bool {
	if capabilities.Workspace == nil || capabilities.Workspace.Symbol == nil {
		return false
	}
	return capabilities.Workspace.Symbol.ResolveSupport != nil
}

func boolValue(value *bool) bool {
	return value != nil && *value
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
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
