// Package completion provides a completion provider contract and helpers for
// textDocument/completion and optional completionItem/resolve requests.
package completion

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
const Feature = "completion"

var (
	// ErrInvalidProvider reports a nil Provider passed to NewManager.
	ErrInvalidProvider = errors.New("completion: provider must not be nil")
	// ErrInvalidResolver reports ResolveProvider enabled with a provider that
	// does not implement Resolver.
	ErrInvalidResolver = errors.New("completion: resolve provider must implement Resolver")
	// ErrInvalidServer reports a nil *server.Server passed to Register.
	ErrInvalidServer = errors.New("completion: server must not be nil")
	// ErrInvalidSession reports a nil *server.Session used by a completion
	// handler.
	ErrInvalidSession = errors.New("completion: session must not be nil")
	// ErrDocumentNotOpen reports a completion request for a URI outside the
	// session's open document set.
	ErrDocumentNotOpen = errors.New("completion: document is not open")
	// ErrInvalidCompletion reports a malformed completion result or item.
	ErrInvalidCompletion = errors.New("completion: invalid completion")
	// ErrInvalidEdit reports a completion text edit that is not a valid
	// single-line edit containing the completion position.
	ErrInvalidEdit = errors.New("completion: invalid completion edit")
	// ErrInvalidEnum reports an item or item-default enum outside the generated
	// lsp318 values.
	ErrInvalidEnum = errors.New("completion: invalid completion enum")
	// ErrInvalidResult reports a provider result that is neither a completion
	// item slice nor a CompletionList.
	ErrInvalidResult = errors.New("completion: result must be []CompletionItem or CompletionList")
)

// Provider computes completion results for one immutable document snapshot.
// Providers must not mutate the snapshot, read files or maintain process-global
// state unless the application injects that dependency.
type Provider interface {
	Complete(ctx context.Context, snapshot *document.Snapshot, params lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error)
}

// Resolver resolves additional item fields for completionItem/resolve. A
// provider implements both Provider and Resolver when it supports lazy
// resolution.
type Resolver interface {
	Resolve(ctx context.Context, item lsp318.CompletionItem) (lsp318.CompletionItem, error)
}

// RegistrationError is the shared provider-registration error model. It names
// the feature and LSP method whose registration failed and wraps the server's
// typed error so errors.Is and errors.As can inspect the cause.
type RegistrationError struct {
	Cause   error
	Feature string
	Method  string
}

// Error describes the failed completion registration.
func (e *RegistrationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Feature == "" {
		return fmt.Sprintf("completion: register %s: %v", e.Method, e.Cause)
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

// ValidationError reports which completion result field failed validation.
type ValidationError struct {
	Cause error
	Field string
	Index int
}

// Error describes the invalid completion field.
func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("completion: item %d %s: %v", e.Index, e.Field, e.Cause)
}

// Unwrap returns the validation cause.
func (e *ValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether the error matches ErrInvalidCompletion as well as its
// wrapped cause.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidCompletion
}

// Options declares the provider's capability options and completion list item
// defaults. TriggerCharacters, AllCommitCharacters and ResolveProvider map to
// the advertised CompletionOptions only when configured. ItemDefaults are
// applied to CompletionList results only when the client advertises support
// for those default fields.
type Options struct {
	WorkDoneProgress    *bool
	ItemDefaults        *lsp318.CompletionItemDefaults
	TriggerCharacters   []string
	AllCommitCharacters []string
	ResolveProvider     bool
}

// Manager registers completion handlers on a server using one Provider.
type Manager struct {
	provider     Provider
	resolver     Resolver
	itemDefaults *lsp318.CompletionItemDefaults
	workDone     *bool
	trigger      []string
	allCommit    []string
	resolve      bool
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
	manager := &Manager{
		provider:     provider,
		resolver:     resolver,
		itemDefaults: cloneItemDefaults(options.ItemDefaults),
		trigger:      slices.Clone(options.TriggerCharacters),
		allCommit:    slices.Clone(options.AllCommitCharacters),
		workDone:     cloneBool(options.WorkDoneProgress),
		resolve:      options.ResolveProvider,
	}
	return manager, nil
}

// CompletionOptions returns the capability options computed for registration.
// Configured trigger characters, all-commit characters, resolve support and
// work-done progress are present; unconfigured fields remain nil.
func (m *Manager) CompletionOptions() lsp318.CompletionOptions {
	if m == nil {
		return lsp318.CompletionOptions{}
	}
	options := lsp318.CompletionOptions{
		WorkDoneProgress:    cloneBool(m.workDone),
		TriggerCharacters:   slices.Clone(m.trigger),
		AllCommitCharacters: slices.Clone(m.allCommit),
	}
	if m.resolve {
		options.ResolveProvider = new(true)
	}
	return options
}

// ItemDefaults returns a copy of the declared completion list item defaults.
func (m *Manager) ItemDefaults() *lsp318.CompletionItemDefaults {
	if m == nil {
		return nil
	}
	return cloneItemDefaults(m.itemDefaults)
}

// Register installs textDocument/completion and, when ResolveProvider is
// true, completionItem/resolve. Duplicate methods, unsupported capabilities or
// any other registration failure return a *RegistrationError naming the
// feature and method and wrapping the server error.
func (m *Manager) Register(srv *server.Server) error {
	if m == nil || m.provider == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentCompletion.Method(), Cause: ErrInvalidProvider}
	}
	if m.resolve && m.resolver == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.CompletionItemResolve.Method(), Cause: ErrInvalidResolver}
	}
	if srv == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentCompletion.Method(), Cause: ErrInvalidServer}
	}
	options := m.CompletionOptions()
	if err := srv.HandleRequest(lsp318.TextDocumentCompletion, m.handleComplete, options); err != nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentCompletion.Method(), Cause: err}
	}
	if m.resolve {
		if err := srv.HandleRequest(lsp318.CompletionItemResolve, m.handleResolve); err != nil {
			return &RegistrationError{Feature: Feature, Method: lsp318.CompletionItemResolve.Method(), Cause: err}
		}
	}
	return nil
}

func (m *Manager) handleComplete(ctx context.Context, session *server.Session, params lsp318.CompletionParams) (protocol.Nullable[lsp318.TextDocumentCompletionResult], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.TextDocumentCompletionResult](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[lsp318.TextDocumentCompletionResult](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[lsp318.TextDocumentCompletionResult](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	if _, posErr := snapshot.OffsetAt(params.Position); posErr != nil {
		return protocol.NullOf[lsp318.TextDocumentCompletionResult](), &ValidationError{Field: "position", Cause: posErr}
	}
	result, err := m.provider.Complete(ctx, snapshot, params)
	if err != nil {
		return protocol.NullOf[lsp318.TextDocumentCompletionResult](), fmt.Errorf("completion: provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.TextDocumentCompletionResult](), ctxErr
	}
	shaped, shapeErr := m.prepareResult(snapshot, session.ClientCapabilities(), params.Position, result)
	if shapeErr != nil {
		return protocol.NullOf[lsp318.TextDocumentCompletionResult](), shapeErr
	}
	return protocol.Some(shaped), nil
}

func (m *Manager) handleResolve(ctx context.Context, session *server.Session, item lsp318.CompletionItem) (lsp318.CompletionItem, error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return lsp318.CompletionItem{}, ctxErr
	}
	if session == nil {
		return lsp318.CompletionItem{}, ErrInvalidSession
	}
	resolved, err := m.resolver.Resolve(ctx, item)
	if err != nil {
		return lsp318.CompletionItem{}, fmt.Errorf("completion: resolve: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return lsp318.CompletionItem{}, ctxErr
	}
	if field, enumErr := validateItemEnums(resolved); enumErr != nil {
		return lsp318.CompletionItem{}, &ValidationError{Field: "resolve." + field, Cause: enumErr}
	}
	return resolved, nil
}

func (m *Manager) prepareResult(snapshot *document.Snapshot, capabilities lsp318.ClientCapabilities, position lsp318.Position, result lsp318.TextDocumentCompletionResult) (lsp318.TextDocumentCompletionResult, error) {
	switch value := result.Value.(type) {
	case []lsp318.CompletionItem:
		items, err := prepareItems(snapshot, capabilities, position, value)
		if err != nil {
			return lsp318.TextDocumentCompletionResult{}, err
		}
		return lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem(items), nil
	case lsp318.CompletionList:
		return m.prepareList(snapshot, capabilities, position, value)
	case *lsp318.CompletionList:
		if value == nil {
			return lsp318.TextDocumentCompletionResult{}, &ValidationError{Field: "result", Cause: ErrInvalidResult}
		}
		return m.prepareList(snapshot, capabilities, position, *value)
	default:
		return lsp318.TextDocumentCompletionResult{}, &ValidationError{Field: "result", Cause: ErrInvalidResult}
	}
}

func (m *Manager) prepareList(snapshot *document.Snapshot, capabilities lsp318.ClientCapabilities, position lsp318.Position, list lsp318.CompletionList) (lsp318.TextDocumentCompletionResult, error) {
	defaults := list.ItemDefaults
	if defaults == nil {
		defaults = m.itemDefaults
	} else {
		defaults = cloneItemDefaults(defaults)
	}
	if defaults != nil {
		if err := validateDefaults(snapshot, position, defaults); err != nil {
			return lsp318.TextDocumentCompletionResult{}, &ValidationError{Field: "itemDefaults", Cause: err}
		}
	}
	items, err := prepareItems(snapshot, capabilities, position, list.Items)
	if err != nil {
		return lsp318.TextDocumentCompletionResult{}, err
	}
	return lsp318.NewTextDocumentCompletionResultFromCompletionList(lsp318.CompletionList{
		IsIncomplete: list.IsIncomplete,
		ItemDefaults: prepareDefaults(defaults, capabilities),
		ApplyKind:    list.ApplyKind,
		Items:        items,
	}), nil
}

func prepareItems(snapshot *document.Snapshot, capabilities lsp318.ClientCapabilities, position lsp318.Position, items []lsp318.CompletionItem) ([]lsp318.CompletionItem, error) {
	prepared := make([]lsp318.CompletionItem, len(items))
	for index, item := range items {
		formatted, field, err := prepareItem(snapshot, capabilities, position, item)
		if err != nil {
			return nil, &ValidationError{Index: index, Field: field, Cause: err}
		}
		prepared[index] = formatted
	}
	return prepared, nil
}

func prepareItem(snapshot *document.Snapshot, capabilities lsp318.ClientCapabilities, position lsp318.Position, item lsp318.CompletionItem) (lsp318.CompletionItem, string, error) {
	if field, err := validateItemEnums(item); err != nil {
		return item, field, err
	}
	switch documentation := item.Documentation.Value.(type) {
	case nil, string:
	case lsp318.MarkupContent:
		if !documentation.Kind.Valid() {
			return item, "documentation", fmt.Errorf("%w: markup kind %q", ErrInvalidEnum, documentation.Kind)
		}
		documentation.Kind = preferredDocumentationKind(capabilities)
		item.Documentation = lsp318.NewCompletionItemDocumentationFromMarkupContent(documentation)
	default:
		return item, "documentation", fmt.Errorf("%w: unsupported documentation type %T", ErrInvalidCompletion, item.Documentation.Value)
	}
	switch edit := item.TextEdit.Value.(type) {
	case nil:
	case lsp318.TextEdit:
		if err := validateLineEdit(snapshot, position, edit.Range); err != nil {
			return item, "textEdit", err
		}
	case lsp318.InsertReplaceEdit:
		if err := validateInsertReplaceRanges(snapshot, position, edit.Insert, edit.Replace); err != nil {
			return item, "textEdit", err
		}
		if !clientSupportsInsertReplace(capabilities) {
			item.TextEdit = lsp318.NewCompletionItemTextEditFromTextEdit(lsp318.TextEdit{
				Range:   edit.Replace,
				NewText: edit.NewText,
			})
		}
	default:
		return item, "textEdit", fmt.Errorf("%w: unsupported text edit type %T", ErrInvalidEdit, item.TextEdit.Value)
	}
	for index, edit := range item.AdditionalTextEdits {
		if err := snapshot.ValidateRange(edit.Range); err != nil {
			return item, fmt.Sprintf("additionalTextEdits[%d]", index), fmt.Errorf("%w: %w", ErrInvalidEdit, err)
		}
	}
	return item, "", nil
}

func validateItemEnums(item lsp318.CompletionItem) (string, error) {
	if item.Kind != nil && !item.Kind.Valid() {
		return "kind", fmt.Errorf("%w: kind %d", ErrInvalidEnum, *item.Kind)
	}
	for _, tag := range item.Tags {
		if !tag.Valid() {
			return "tags", fmt.Errorf("%w: tag %d", ErrInvalidEnum, tag)
		}
	}
	if item.InsertTextFormat != nil && !item.InsertTextFormat.Valid() {
		return "insertTextFormat", fmt.Errorf("%w: insertTextFormat %d", ErrInvalidEnum, *item.InsertTextFormat)
	}
	if item.InsertTextMode != nil && !item.InsertTextMode.Valid() {
		return "insertTextMode", fmt.Errorf("%w: insertTextMode %d", ErrInvalidEnum, *item.InsertTextMode)
	}
	return "", nil
}

func validateDefaults(snapshot *document.Snapshot, position lsp318.Position, defaults *lsp318.CompletionItemDefaults) error {
	if defaults.InsertTextFormat != nil && !defaults.InsertTextFormat.Valid() {
		return fmt.Errorf("%w: insertTextFormat %d", ErrInvalidEnum, *defaults.InsertTextFormat)
	}
	if defaults.InsertTextMode != nil && !defaults.InsertTextMode.Valid() {
		return fmt.Errorf("%w: insertTextMode %d", ErrInvalidEnum, *defaults.InsertTextMode)
	}
	switch editRange := defaults.EditRange.Value.(type) {
	case nil:
	case lsp318.Range:
		return validateLineEdit(snapshot, position, editRange)
	case lsp318.EditRangeWithInsertReplace:
		return validateInsertReplaceRanges(snapshot, position, editRange.Insert, editRange.Replace)
	default:
		return fmt.Errorf("%w: unsupported itemDefaults editRange type %T", ErrInvalidEdit, defaults.EditRange.Value)
	}
	return nil
}

func validateLineEdit(snapshot *document.Snapshot, position lsp318.Position, editRange lsp318.Range) error {
	if err := snapshot.ValidateRange(editRange); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidEdit, err)
	}
	if editRange.Start.Line != position.Line || editRange.End.Line != position.Line {
		return fmt.Errorf("%w: edit range %d:%d-%d:%d is not on completion line %d",
			ErrInvalidEdit, editRange.Start.Line, editRange.Start.Character, editRange.End.Line, editRange.End.Character, position.Line)
	}
	if document.ComparePositions(editRange.Start, position) > 0 || document.ComparePositions(position, editRange.End) > 0 {
		return fmt.Errorf("%w: edit range %d:%d-%d:%d does not contain completion position %d:%d",
			ErrInvalidEdit, editRange.Start.Line, editRange.Start.Character, editRange.End.Line, editRange.End.Character, position.Line, position.Character)
	}
	return nil
}

func validateInsertReplaceRanges(snapshot *document.Snapshot, position lsp318.Position, insertRange, replaceRange lsp318.Range) error {
	if err := validateLineEdit(snapshot, position, insertRange); err != nil {
		return fmt.Errorf("insert range: %w", err)
	}
	if err := validateLineEdit(snapshot, position, replaceRange); err != nil {
		return fmt.Errorf("replace range: %w", err)
	}
	if insertRange.Start != replaceRange.Start || document.ComparePositions(insertRange.End, replaceRange.End) > 0 {
		return fmt.Errorf("%w: insert range must be a prefix of the replace range", ErrInvalidEdit)
	}
	return nil
}

func prepareDefaults(defaults *lsp318.CompletionItemDefaults, capabilities lsp318.ClientCapabilities) *lsp318.CompletionItemDefaults {
	if defaults == nil {
		return nil
	}
	prepared := &lsp318.CompletionItemDefaults{}
	if supportsItemDefault(capabilities, "commitCharacters") && len(defaults.CommitCharacters) > 0 {
		prepared.CommitCharacters = slices.Clone(defaults.CommitCharacters)
	}
	if supportsItemDefault(capabilities, "editRange") && !defaults.EditRange.IsZero() {
		switch editRange := defaults.EditRange.Value.(type) {
		case lsp318.Range:
			prepared.EditRange = lsp318.NewCompletionItemDefaultsEditRangeFromRange(editRange)
		case lsp318.EditRangeWithInsertReplace:
			if clientSupportsInsertReplace(capabilities) {
				prepared.EditRange = lsp318.NewCompletionItemDefaultsEditRangeFromEditRangeWithInsertReplace(editRange)
			} else {
				prepared.EditRange = lsp318.NewCompletionItemDefaultsEditRangeFromRange(editRange.Replace)
			}
		}
	}
	if supportsItemDefault(capabilities, "insertTextFormat") && defaults.InsertTextFormat != nil {
		prepared.InsertTextFormat = new(*defaults.InsertTextFormat)
	}
	if supportsItemDefault(capabilities, "insertTextMode") && defaults.InsertTextMode != nil {
		prepared.InsertTextMode = new(*defaults.InsertTextMode)
	}
	if supportsItemDefault(capabilities, "data") && !defaults.Data.IsZero() {
		prepared.Data = defaults.Data.Clone()
	}
	if len(prepared.CommitCharacters) == 0 && prepared.EditRange.IsZero() && prepared.InsertTextFormat == nil &&
		prepared.InsertTextMode == nil && prepared.Data.IsZero() {
		return nil
	}
	return prepared
}

func supportsItemDefault(capabilities lsp318.ClientCapabilities, name string) bool {
	if capabilities.TextDocument == nil || capabilities.TextDocument.Completion == nil ||
		capabilities.TextDocument.Completion.CompletionList == nil {
		return false
	}
	return slices.Contains(capabilities.TextDocument.Completion.CompletionList.ItemDefaults, name)
}

func clientSupportsInsertReplace(capabilities lsp318.ClientCapabilities) bool {
	if capabilities.TextDocument == nil || capabilities.TextDocument.Completion == nil ||
		capabilities.TextDocument.Completion.CompletionItem == nil {
		return false
	}
	support := capabilities.TextDocument.Completion.CompletionItem.InsertReplaceSupport
	return support != nil && *support
}

func preferredDocumentationKind(capabilities lsp318.ClientCapabilities) lsp318.MarkupKind {
	if capabilities.TextDocument != nil && capabilities.TextDocument.Completion != nil &&
		capabilities.TextDocument.Completion.CompletionItem != nil {
		formats := capabilities.TextDocument.Completion.CompletionItem.DocumentationFormat
		if slices.Contains(formats, lsp318.MarkupKindMarkdown) {
			return lsp318.MarkupKindMarkdown
		}
	}
	return lsp318.MarkupKindPlainText
}

func cloneItemDefaults(defaults *lsp318.CompletionItemDefaults) *lsp318.CompletionItemDefaults {
	if defaults == nil {
		return nil
	}
	cloned := &lsp318.CompletionItemDefaults{
		CommitCharacters: slices.Clone(defaults.CommitCharacters),
		InsertTextFormat: cloneInsertTextFormat(defaults.InsertTextFormat),
		InsertTextMode:   cloneInsertTextMode(defaults.InsertTextMode),
		Data:             defaults.Data.Clone(),
	}
	switch editRange := defaults.EditRange.Value.(type) {
	case lsp318.Range:
		cloned.EditRange = lsp318.NewCompletionItemDefaultsEditRangeFromRange(editRange)
	case lsp318.EditRangeWithInsertReplace:
		cloned.EditRange = lsp318.NewCompletionItemDefaultsEditRangeFromEditRangeWithInsertReplace(editRange)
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

func cloneInsertTextFormat(value *lsp318.InsertTextFormat) *lsp318.InsertTextFormat {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneInsertTextMode(value *lsp318.InsertTextMode) *lsp318.InsertTextMode {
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
