// Package hover provides a hover provider contract and helpers for
// textDocument/hover requests, including client-format-aware MarkupContent.
package hover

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
)

// Feature is the feature name carried by registration errors for this package.
const Feature = "hover"

var (
	// ErrInvalidProvider reports a nil Provider passed to NewManager.
	ErrInvalidProvider = errors.New("hover: provider must not be nil")
	// ErrInvalidServer reports a nil *server.Server passed to Register.
	ErrInvalidServer = errors.New("hover: server must not be nil")
	// ErrInvalidSession reports a nil *server.Session used by a hover handler.
	ErrInvalidSession = errors.New("hover: session must not be nil")
	// ErrDocumentNotOpen reports a hover request for a URI outside the session's
	// open document set.
	ErrDocumentNotOpen = errors.New("hover: document is not open")
	// ErrInvalidHover reports an invalid or unsupported hover result shape.
	ErrInvalidHover = errors.New("hover: invalid hover result")
)

// Provider computes one hover result for an immutable document snapshot. It
// returns NullOf[Hover] when no hover applies. Providers must not mutate the
// snapshot, read files or maintain process-global state unless the application
// injects that dependency.
type Provider interface {
	Hover(ctx context.Context, snapshot *document.Snapshot, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error)
}

// RegistrationError is the shared provider-registration error model. It names
// the feature and LSP method whose registration failed and wraps the server's
// typed error so errors.Is and errors.As can inspect the cause.
type RegistrationError struct {
	Cause   error
	Feature string
	Method  string
}

// Error describes the failed hover registration.
func (e *RegistrationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Feature == "" {
		return fmt.Sprintf("hover: register %s: %v", e.Method, e.Cause)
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

// ValidationError reports which hover result field failed validation.
type ValidationError struct {
	Cause error
	Field string
}

// Error describes the invalid hover field.
func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("hover: %s: %v", e.Field, e.Cause)
}

// Unwrap returns the validation cause.
func (e *ValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether the error matches ErrInvalidHover as well as its wrapped
// cause.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidHover
}

// Options configures hover capability computation.
type Options struct {
	WorkDoneProgress *bool
}

// Manager registers textDocument/hover on a server using one Provider.
type Manager struct {
	provider         Provider
	workDoneProgress *bool
}

// NewManager validates the provider and builds a hover manager. A nil provider
// returns ErrInvalidProvider.
func NewManager(provider Provider, options Options) (*Manager, error) {
	if provider == nil {
		return nil, ErrInvalidProvider
	}
	return &Manager{
		provider:         provider,
		workDoneProgress: cloneBool(options.WorkDoneProgress),
	}, nil
}

// PreferredMarkupKind chooses Markdown when the client advertises it in
// textDocument.hover.contentFormat and plaintext otherwise.
func PreferredMarkupKind(capabilities lsp318.ClientCapabilities) lsp318.MarkupKind {
	if capabilities.TextDocument != nil && capabilities.TextDocument.Hover != nil &&
		slices.Contains(capabilities.TextDocument.Hover.ContentFormat, lsp318.MarkupKindMarkdown) {
		return lsp318.MarkupKindMarkdown
	}
	return lsp318.MarkupKindPlainText
}

// MarkupContent builds MarkupContent whose kind is chosen for the client's
// advertised hover content formats.
func MarkupContent(capabilities lsp318.ClientCapabilities, value string) lsp318.MarkupContent {
	return lsp318.MarkupContent{
		Kind:  PreferredMarkupKind(capabilities),
		Value: value,
	}
}

// Register installs textDocument/hover. Duplicate methods, unsupported
// capabilities or any other registration failure return a *RegistrationError
// naming the feature and method and wrapping the server error.
func (m *Manager) Register(srv *server.Server) error {
	if m == nil || m.provider == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentHover.Method(), Cause: ErrInvalidProvider}
	}
	if srv == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentHover.Method(), Cause: ErrInvalidServer}
	}
	var err error
	if m.workDoneProgress != nil {
		err = srv.HandleRequest(lsp318.TextDocumentHover, m.handleHover, lsp318.HoverOptions{
			WorkDoneProgress: cloneBool(m.workDoneProgress),
		})
	} else {
		err = srv.HandleRequest(lsp318.TextDocumentHover, m.handleHover)
	}
	if err != nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentHover.Method(), Cause: err}
	}
	return nil
}

func (m *Manager) handleHover(ctx context.Context, session *server.Session, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.Hover](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[lsp318.Hover](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[lsp318.Hover](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	if _, posErr := snapshot.OffsetAt(params.Position); posErr != nil {
		return protocol.NullOf[lsp318.Hover](), &ValidationError{Field: "position", Cause: posErr}
	}
	result, err := m.provider.Hover(ctx, snapshot, params)
	if err != nil {
		return protocol.NullOf[lsp318.Hover](), fmt.Errorf("hover: provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[lsp318.Hover](), ctxErr
	}
	if result.IsAbsent() || result.IsNull() {
		return protocol.NullOf[lsp318.Hover](), nil
	}
	value, hasValue := result.Get()
	if !hasValue {
		return protocol.NullOf[lsp318.Hover](), nil
	}
	shaped, shapeErr := shapeHover(snapshot, session.ClientCapabilities(), value)
	if shapeErr != nil {
		return protocol.NullOf[lsp318.Hover](), shapeErr
	}
	return protocol.Some(shaped), nil
}

func shapeHover(snapshot *document.Snapshot, capabilities lsp318.ClientCapabilities, hover lsp318.Hover) (lsp318.Hover, error) {
	contents, field, contentsErr := shapeContents(hover.Contents, PreferredMarkupKind(capabilities))
	if contentsErr != nil {
		return lsp318.Hover{}, &ValidationError{Field: field, Cause: contentsErr}
	}
	shaped := lsp318.Hover{Contents: contents}
	if hover.Range != nil {
		if rangeErr := snapshot.ValidateRange(*hover.Range); rangeErr != nil {
			return lsp318.Hover{}, &ValidationError{Field: "range", Cause: rangeErr}
		}
		rangeValue := *hover.Range
		shaped.Range = &rangeValue
	}
	return shaped, nil
}

func shapeContents(contents lsp318.HoverContents, kind lsp318.MarkupKind) (lsp318.HoverContents, string, error) {
	switch value := contents.Value.(type) {
	case lsp318.MarkupContent:
		if !value.Kind.Valid() {
			return lsp318.HoverContents{}, "contents", fmt.Errorf("%w: markup kind %q", ErrInvalidHover, value.Kind)
		}
		value.Kind = kind
		return lsp318.NewHoverContentsFromMarkupContent(value), "", nil
	case lsp318.MarkedString: //nolint:staticcheck // HoverContents still permits the deprecated MarkedString variant.
		return shapeMarkedString(value, kind)
	case []lsp318.MarkedString: //nolint:staticcheck // HoverContents still permits the deprecated MarkedString variant.
		return shapeMarkedStrings(value, kind)
	case nil:
		return lsp318.HoverContents{}, "contents", fmt.Errorf("%w: contents are empty", ErrInvalidHover)
	default:
		return lsp318.HoverContents{}, "contents", fmt.Errorf("%w: unsupported contents type %T", ErrInvalidHover, contents.Value)
	}
}

func shapeMarkedString(value lsp318.MarkedString, kind lsp318.MarkupKind) (lsp318.HoverContents, string, error) { //nolint:staticcheck // MarkedString remains a HoverContents variant.
	text, valid := markedStringText(value)
	if !valid {
		return lsp318.HoverContents{}, "contents", fmt.Errorf("%w: invalid MarkedString", ErrInvalidHover)
	}
	if kind == lsp318.MarkupKindMarkdown {
		return lsp318.NewHoverContentsFromMarkedString(value), "", nil
	}
	return lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
		Kind:  lsp318.MarkupKindPlainText,
		Value: text,
	}), "", nil
}

func shapeMarkedStrings(values []lsp318.MarkedString, kind lsp318.MarkupKind) (lsp318.HoverContents, string, error) { //nolint:staticcheck // MarkedString remains a HoverContents variant.
	if kind == lsp318.MarkupKindMarkdown {
		cloned := slices.Clone(values)
		for _, value := range cloned {
			if _, valid := markedStringText(value); !valid {
				return lsp318.HoverContents{}, "contents", fmt.Errorf("%w: invalid MarkedString", ErrInvalidHover)
			}
		}
		return lsp318.NewHoverContentsFromSliceMarkedString(cloned), "", nil
	}
	parts := make([]string, len(values))
	for index, value := range values {
		text, valid := markedStringText(value)
		if !valid {
			return lsp318.HoverContents{}, "contents", fmt.Errorf("%w: invalid MarkedString at %d", ErrInvalidHover, index)
		}
		parts[index] = text
	}
	return lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
		Kind:  lsp318.MarkupKindPlainText,
		Value: strings.Join(parts, "\n"),
	}), "", nil
}

func markedStringText(value lsp318.MarkedString) (string, bool) { //nolint:staticcheck // MarkedString remains a HoverContents variant.
	switch content := value.Value.(type) {
	case string:
		return content, true
	case lsp318.MarkedStringWithLanguage: //nolint:staticcheck // MarkedStringWithLanguage remains a MarkedString variant.
		return content.Value, true
	default:
		return "", false
	}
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
