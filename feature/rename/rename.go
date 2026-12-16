// Package rename provides provider contracts, capability registration and
// WorkspaceEdit shaping for textDocument/rename and optional
// textDocument/prepareRename requests.
package rename

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
	"github.com/phillarmonic/parlando-lsp/workspace"
)

// Feature is the feature name carried by registration errors for this package.
const Feature = "rename"

var (
	// ErrInvalidProvider reports a nil provider or a provider that does not
	// implement Provider.
	ErrInvalidProvider = errors.New("rename: provider must implement Provider")
	// ErrInvalidServer reports a nil *server.Server passed to Register.
	ErrInvalidServer = errors.New("rename: server must not be nil")
	// ErrInvalidSession reports a nil *server.Session used by a rename handler.
	ErrInvalidSession = errors.New("rename: session must not be nil")
	// ErrDocumentNotOpen reports a rename request for a URI outside the
	// session's open document set.
	ErrDocumentNotOpen = errors.New("rename: document is not open")
	// ErrInvalidRename reports an invalid rename result. More specific
	// validation errors also match ErrInvalidEdit or ErrInvalidResult.
	ErrInvalidRename = errors.New("rename: invalid rename result")
	// ErrInvalidEdit reports a rename text edit that is invalid or overlaps
	// another edit.
	ErrInvalidEdit = errors.New("rename: invalid text edit")
	// ErrInvalidResult reports a prepare-rename result that is not a supported
	// generated union member.
	ErrInvalidResult = errors.New("rename: invalid prepare result")
	// ErrInvalidNewName reports a new name a provider rejected as invalid. The
	// handler surfaces it to the client as a user-facing RequestFailed error.
	ErrInvalidNewName = errors.New("rename: invalid new name")
)

// Result is a provider's rename answer: text edits keyed by document URI. The
// manager validates every edit against the open snapshot when available (or
// syntactically otherwise) and builds the WorkspaceEdit with workspace helpers
// in the shape the client supports.
type Result struct {
	Changes map[string][]lsp318.TextEdit
}

// Provider handles textDocument/rename for one immutable document snapshot.
// Providers must not mutate the snapshot, read files or maintain process-global
// state unless the application injects that dependency.
type Provider interface {
	Rename(ctx context.Context, snapshot *document.Snapshot, params lsp318.RenameParams) (protocol.Nullable[Result], error)
}

// PrepareProvider handles textDocument/prepareRename. It is optional and
// registered only when the provider implements it, so the renameProvider
// capability advertises prepareProvider only for providers that support it.
type PrepareProvider interface {
	PrepareRename(ctx context.Context, snapshot *document.Snapshot, params lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error)
}

// RegistrationError is the shared provider-registration error model. It names
// the feature and LSP method whose registration failed and wraps the server's
// typed error so errors.Is and errors.As can inspect the cause.
type RegistrationError struct {
	Cause   error
	Feature string
	Method  string
}

// Error describes the failed rename registration.
func (e *RegistrationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Feature == "" {
		return fmt.Sprintf("rename: register %s: %v", e.Method, e.Cause)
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

// ValidationError reports which rename result field failed validation.
type ValidationError struct {
	Cause error
	Field string
}

// Error describes the invalid rename field.
func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("rename: %s: %v", e.Field, e.Cause)
}

// Unwrap returns the validation cause.
func (e *ValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether the error matches ErrInvalidRename as well as its wrapped
// cause.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidRename
}

// Options configures rename capability computation.
type Options struct {
	WorkDoneProgress *bool
}

// Manager registers the rename methods supported by its provider.
type Manager struct {
	renameProvider  Provider
	prepareProvider PrepareProvider
	workDone        *bool
}

// NewManager validates the provider and builds a rename manager. A nil
// provider, or one that does not implement Provider, returns ErrInvalidProvider.
// A provider that also implements PrepareProvider registers
// textDocument/prepareRename and advertises prepareProvider.
func NewManager(provider any, options Options) (*Manager, error) {
	if provider == nil {
		return nil, ErrInvalidProvider
	}
	main, ok := provider.(Provider)
	if !ok || main == nil {
		return nil, ErrInvalidProvider
	}
	manager := &Manager{
		renameProvider: main,
		workDone:       cloneBool(options.WorkDoneProgress),
	}
	if typed, ok := provider.(PrepareProvider); ok && typed != nil {
		manager.prepareProvider = typed
	}
	return manager, nil
}

// RenameOptions returns the capability options computed for renameProvider.
// PrepareProvider is set only when the provider implements PrepareProvider.
func (m *Manager) RenameOptions() lsp318.RenameOptions {
	if m == nil {
		return lsp318.RenameOptions{}
	}
	options := lsp318.RenameOptions{WorkDoneProgress: cloneBool(m.workDone)}
	if m.prepareProvider != nil {
		options.PrepareProvider = new(true)
	}
	return options
}

// Register installs textDocument/rename and, when the provider implements
// PrepareProvider, textDocument/prepareRename. Duplicate methods, unsupported
// capabilities or any other registration failure return a *RegistrationError
// naming the feature and method and wrapping the server error.
func (m *Manager) Register(srv *server.Server) error {
	if m == nil || m.renameProvider == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentRename.Method(), Cause: ErrInvalidProvider}
	}
	if srv == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentRename.Method(), Cause: ErrInvalidServer}
	}
	options := m.RenameOptions()
	var err error
	if options.WorkDoneProgress != nil || options.PrepareProvider != nil {
		err = srv.HandleRequest(lsp318.TextDocumentRename, m.handleRename, options)
	} else {
		err = srv.HandleRequest(lsp318.TextDocumentRename, m.handleRename)
	}
	if err != nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentRename.Method(), Cause: err}
	}
	if m.prepareProvider != nil {
		if err := srv.HandleRequest(lsp318.TextDocumentPrepareRename, m.handlePrepareRename); err != nil {
			return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentPrepareRename.Method(), Cause: err}
		}
	}
	return nil
}

func (m *Manager) handlePrepareRename(ctx context.Context, session *server.Session, params lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.PrepareRenameResult](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[lsp318.PrepareRenameResult](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[lsp318.PrepareRenameResult](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	if _, posErr := snapshot.OffsetAt(params.Position); posErr != nil {
		return protocol.NullOf[lsp318.PrepareRenameResult](), &ValidationError{Field: "position", Cause: posErr}
	}
	result, err := m.prepareProvider.PrepareRename(ctx, snapshot, params)
	if err != nil {
		return protocol.NullOf[lsp318.PrepareRenameResult](), fmt.Errorf("rename: prepare provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.PrepareRenameResult](), ctxErr
	}
	if result.IsAbsent() || result.IsNull() {
		return protocol.NullOf[lsp318.PrepareRenameResult](), nil
	}
	value, hasValue := result.Get()
	if !hasValue {
		return protocol.NullOf[lsp318.PrepareRenameResult](), nil
	}
	shaped, shapeErr := validatePrepareResult(snapshot, value)
	if shapeErr != nil {
		return protocol.NullOf[lsp318.PrepareRenameResult](), shapeErr
	}
	return protocol.Some(shaped), nil
}

func (m *Manager) handleRename(ctx context.Context, session *server.Session, params lsp318.RenameParams) (protocol.Nullable[lsp318.WorkspaceEdit], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.WorkspaceEdit](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[lsp318.WorkspaceEdit](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[lsp318.WorkspaceEdit](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	if _, posErr := snapshot.OffsetAt(params.Position); posErr != nil {
		return protocol.NullOf[lsp318.WorkspaceEdit](), &ValidationError{Field: "position", Cause: posErr}
	}
	result, err := m.renameProvider.Rename(ctx, snapshot, params)
	if err != nil {
		if errors.Is(err, ErrInvalidNewName) {
			return protocol.NullOf[lsp318.WorkspaceEdit](), &server.RequestError{
				Code:    int32(lsp318.LSPErrorCodesRequestFailed),
				Message: err.Error(),
				Cause:   err,
			}
		}
		return protocol.NullOf[lsp318.WorkspaceEdit](), fmt.Errorf("rename: provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.WorkspaceEdit](), ctxErr
	}
	if result.IsAbsent() || result.IsNull() {
		return protocol.NullOf[lsp318.WorkspaceEdit](), nil
	}
	value, hasValue := result.Get()
	if !hasValue {
		return protocol.NullOf[lsp318.WorkspaceEdit](), nil
	}
	shaped, shapeErr := prepareWorkspaceEdit(session, snapshot, session.ClientCapabilities(), value)
	if shapeErr != nil {
		return protocol.NullOf[lsp318.WorkspaceEdit](), shapeErr
	}
	return protocol.Some(shaped), nil
}

func validatePrepareResult(snapshot *document.Snapshot, result lsp318.PrepareRenameResult) (lsp318.PrepareRenameResult, error) {
	switch value := result.Value.(type) {
	case lsp318.Range:
		if rangeErr := snapshot.ValidateRange(value); rangeErr != nil {
			return lsp318.PrepareRenameResult{}, &ValidationError{Field: "range", Cause: rangeErr}
		}
		return lsp318.NewPrepareRenameResultFromRange(value), nil
	case lsp318.PrepareRenamePlaceholder:
		if rangeErr := snapshot.ValidateRange(value.Range); rangeErr != nil {
			return lsp318.PrepareRenameResult{}, &ValidationError{Field: "range", Cause: rangeErr}
		}
		return lsp318.NewPrepareRenameResultFromPrepareRenamePlaceholder(value), nil
	case lsp318.PrepareRenameDefaultBehavior:
		return lsp318.NewPrepareRenameResultFromPrepareRenameDefaultBehavior(value), nil
	default:
		return lsp318.PrepareRenameResult{}, &ValidationError{Field: "result", Cause: ErrInvalidResult}
	}
}

type documentEdit struct {
	snapshot *document.Snapshot
	uri      document.URI
	edits    []lsp318.TextEdit
}

func prepareWorkspaceEdit(session *server.Session, requestSnapshot *document.Snapshot, capabilities lsp318.ClientCapabilities, result Result) (lsp318.WorkspaceEdit, error) {
	entries, err := prepareDocumentEdits(session, requestSnapshot, result.Changes)
	if err != nil {
		return lsp318.WorkspaceEdit{}, err
	}
	builder := workspace.NewEditBuilder()
	if supportsDocumentChanges(capabilities) {
		for _, entry := range entries {
			var version *int32
			if entry.snapshot != nil {
				current := entry.snapshot.Version()
				version = &current
			}
			wrapped := make([]lsp318.TextDocumentEditEdits, len(entry.edits))
			for index, edit := range entry.edits {
				wrapped[index] = lsp318.NewTextDocumentEditEditsFromTextEdit(edit)
			}
			if addErr := builder.AddTextDocumentEdit(entry.uri.String(), version, wrapped...); addErr != nil {
				return lsp318.WorkspaceEdit{}, &ValidationError{
					Field: fmt.Sprintf("changes[%s]", entry.uri.String()),
					Cause: fmt.Errorf("%w: %w", ErrInvalidEdit, addErr),
				}
			}
		}
	} else {
		for _, entry := range entries {
			if addErr := builder.AddChanges(entry.uri.String(), entry.edits...); addErr != nil {
				return lsp318.WorkspaceEdit{}, &ValidationError{
					Field: fmt.Sprintf("changes[%s]", entry.uri.String()),
					Cause: fmt.Errorf("%w: %w", ErrInvalidEdit, addErr),
				}
			}
		}
	}
	edit, buildErr := builder.Build()
	if buildErr != nil {
		return lsp318.WorkspaceEdit{}, &ValidationError{
			Field: "workspaceEdit",
			Cause: fmt.Errorf("%w: %w", ErrInvalidEdit, buildErr),
		}
	}
	return edit.WorkspaceEdit(), nil
}

func prepareDocumentEdits(session *server.Session, requestSnapshot *document.Snapshot, changes map[string][]lsp318.TextEdit) ([]documentEdit, error) {
	rawURIs := make([]string, 0, len(changes))
	for rawURI := range changes {
		rawURIs = append(rawURIs, rawURI)
	}
	slices.Sort(rawURIs)
	normalized := make(map[document.URI][]lsp318.TextEdit, len(changes))
	order := make([]document.URI, 0, len(changes))
	seen := make(map[document.URI]struct{}, len(changes))
	for _, rawURI := range rawURIs {
		uri, parseErr := document.ParseURI(rawURI)
		if parseErr != nil {
			return nil, &ValidationError{
				Field: fmt.Sprintf("changes[%s]", rawURI),
				Cause: fmt.Errorf("%w: %w", ErrInvalidEdit, parseErr),
			}
		}
		if _, exists := seen[uri]; !exists {
			seen[uri] = struct{}{}
			order = append(order, uri)
		}
		normalized[uri] = append(normalized[uri], changes[rawURI]...)
	}
	slices.SortFunc(order, func(left, right document.URI) int {
		return strings.Compare(left.String(), right.String())
	})
	entries := make([]documentEdit, 0, len(order))
	for _, uri := range order {
		var target *document.Snapshot
		switch {
		case uri.Equal(requestSnapshot.URI()):
			target = requestSnapshot
		case session != nil:
			if other, ok := session.Snapshot(uri.String()); ok {
				target = other
			}
		}
		edits := normalized[uri]
		var validated []lsp318.TextEdit
		var validateErr error
		if target != nil {
			validated, validateErr = document.RenameEdits(target, edits)
		} else {
			validated, validateErr = validateSyntacticEdits(edits)
		}
		if validateErr != nil {
			return nil, &ValidationError{
				Field: fmt.Sprintf("changes[%s]", uri.String()),
				Cause: fmt.Errorf("%w: %w", ErrInvalidEdit, validateErr),
			}
		}
		entries = append(entries, documentEdit{uri: uri, snapshot: target, edits: validated})
	}
	return entries, nil
}

func validateSyntacticEdits(edits []lsp318.TextEdit) ([]lsp318.TextEdit, error) {
	for index, edit := range edits {
		if document.ComparePositions(edit.Range.End, edit.Range.Start) < 0 {
			return nil, &document.EditError{
				Index:  index,
				Range:  edit.Range,
				Reason: "invalid range",
				Cause: &document.RangeError{
					Start:  edit.Range.Start,
					End:    edit.Range.End,
					Reason: "end before start",
				},
			}
		}
	}
	type indexedEdit struct {
		edit  lsp318.TextEdit
		index int
	}
	sorted := make([]indexedEdit, len(edits))
	for index, edit := range edits {
		sorted[index] = indexedEdit{index: index, edit: edit}
	}
	slices.SortStableFunc(sorted, func(left, right indexedEdit) int {
		if order := document.ComparePositions(left.edit.Range.Start, right.edit.Range.Start); order != 0 {
			return order
		}
		leftInsert := left.edit.Range.Start == left.edit.Range.End
		rightInsert := right.edit.Range.Start == right.edit.Range.End
		if leftInsert != rightInsert {
			if leftInsert {
				return -1
			}
			return 1
		}
		return left.index - right.index
	})
	previous := -1
	for index := range sorted {
		if previous >= 0 {
			prev := sorted[previous]
			if document.ComparePositions(prev.edit.Range.End, sorted[index].edit.Range.Start) > 0 {
				return nil, &document.EditError{
					Index:      sorted[index].index,
					OtherIndex: prev.index,
					Range:      sorted[index].edit.Range,
					OtherRange: prev.edit.Range,
					Reason:     "overlapping ranges",
					Cause:      document.ErrOverlappingEdits,
				}
			}
		}
		if sorted[index].edit.Range.End != sorted[index].edit.Range.Start {
			previous = index
		}
	}
	if edits == nil {
		return []lsp318.TextEdit{}, nil
	}
	return slices.Clone(edits), nil
}

func supportsDocumentChanges(capabilities lsp318.ClientCapabilities) bool {
	return capabilities.Workspace != nil &&
		capabilities.Workspace.WorkspaceEdit != nil &&
		boolValue(capabilities.Workspace.WorkspaceEdit.DocumentChanges)
}

func boolValue(value *bool) bool {
	return value != nil && *value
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
