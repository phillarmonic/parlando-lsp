// Package navigation provides provider contracts and result shaping for the
// textDocument definition, declaration, typeDefinition, implementation and
// references requests.
package navigation

import (
	"context"
	"errors"
	"fmt"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

// Feature is the feature name carried by registration errors for this package.
const Feature = "navigation"

var (
	// ErrInvalidProvider reports a nil provider or a provider that does not
	// implement any navigation provider interface.
	ErrInvalidProvider = errors.New("navigation: provider must implement at least one navigation interface")
	// ErrInvalidServer reports a nil *server.Server passed to Register.
	ErrInvalidServer = errors.New("navigation: server must not be nil")
	// ErrInvalidSession reports a nil *server.Session used by a navigation
	// handler.
	ErrInvalidSession = errors.New("navigation: session must not be nil")
	// ErrDocumentNotOpen reports a navigation request for a URI outside the
	// session's open document set.
	ErrDocumentNotOpen = errors.New("navigation: document is not open")
	// ErrInvalidNavigation reports an invalid navigation result. More specific
	// validation errors also match ErrInvalidLocation or ErrInvalidResult.
	ErrInvalidNavigation = errors.New("navigation: invalid navigation result")
	// ErrInvalidLocation reports an invalid navigation location or location link.
	ErrInvalidLocation = errors.New("navigation: invalid location")
	// ErrInvalidResult reports a navigation result that does not identify one
	// result shape.
	ErrInvalidResult = errors.New("navigation: result must contain either locations or links, not both")
)

// Result holds a navigation answer as either locations or location links. Set
// exactly one slice: Locations for plain Location output, or Links for
// LocationLink output. A nil or empty result encodes as an empty array, while a
// nullable null answer encodes as JSON null.
type Result struct {
	Locations []lsp318.Location
	Links     []lsp318.LocationLink
}

// DefinitionProvider handles textDocument/definition.
type DefinitionProvider interface {
	Definition(ctx context.Context, snapshot *document.Snapshot, params lsp318.DefinitionParams) (protocol.Nullable[Result], error)
}

// DeclarationProvider handles textDocument/declaration.
type DeclarationProvider interface {
	Declaration(ctx context.Context, snapshot *document.Snapshot, params lsp318.DeclarationParams) (protocol.Nullable[Result], error)
}

// TypeDefinitionProvider handles textDocument/typeDefinition.
type TypeDefinitionProvider interface {
	TypeDefinition(ctx context.Context, snapshot *document.Snapshot, params lsp318.TypeDefinitionParams) (protocol.Nullable[Result], error)
}

// ImplementationProvider handles textDocument/implementation.
type ImplementationProvider interface {
	Implementation(ctx context.Context, snapshot *document.Snapshot, params lsp318.ImplementationParams) (protocol.Nullable[Result], error)
}

// ReferencesProvider handles textDocument/references. The manager passes the
// request parameters through unchanged, so providers must honour
// params.Context.IncludeDeclaration and omit the declaration location when it is
// false.
type ReferencesProvider interface {
	References(ctx context.Context, snapshot *document.Snapshot, params lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error)
}

// RegistrationError is the shared provider-registration error model. It names
// the feature and LSP method whose registration failed and wraps the server's
// typed error so errors.Is and errors.As can inspect the cause.
type RegistrationError struct {
	Cause   error
	Feature string
	Method  string
}

// Error describes the failed navigation registration.
func (e *RegistrationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Feature == "" {
		return fmt.Sprintf("navigation: register %s: %v", e.Method, e.Cause)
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

// ValidationError reports which navigation result field failed validation.
type ValidationError struct {
	Cause error
	Field string
}

// Error describes the invalid navigation field.
func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("navigation: %s: %v", e.Field, e.Cause)
}

// Unwrap returns the validation cause.
func (e *ValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether the error matches ErrInvalidNavigation as well as its
// wrapped cause.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidNavigation
}

// Options configures navigation capability computation.
type Options struct {
	WorkDoneProgress *bool
}

// Manager registers the navigation methods implemented by its provider.
type Manager struct {
	provider       any
	definition     DefinitionProvider
	declaration    DeclarationProvider
	typeDef        TypeDefinitionProvider
	implementation ImplementationProvider
	references     ReferencesProvider
	workDone       *bool
}

// NewManager validates the provider and builds a navigation manager. A provider
// may implement any subset of DefinitionProvider, DeclarationProvider,
// TypeDefinitionProvider, ImplementationProvider and ReferencesProvider. A nil
// provider, or one implementing none of those interfaces, returns
// ErrInvalidProvider.
func NewManager(provider any, options Options) (*Manager, error) {
	if provider == nil {
		return nil, ErrInvalidProvider
	}
	manager := &Manager{
		provider: provider,
		workDone: cloneBool(options.WorkDoneProgress),
	}
	if typed, ok := provider.(DefinitionProvider); ok && typed != nil {
		manager.definition = typed
	}
	if typed, ok := provider.(DeclarationProvider); ok && typed != nil {
		manager.declaration = typed
	}
	if typed, ok := provider.(TypeDefinitionProvider); ok && typed != nil {
		manager.typeDef = typed
	}
	if typed, ok := provider.(ImplementationProvider); ok && typed != nil {
		manager.implementation = typed
	}
	if typed, ok := provider.(ReferencesProvider); ok && typed != nil {
		manager.references = typed
	}
	if manager.definition == nil && manager.declaration == nil && manager.typeDef == nil &&
		manager.implementation == nil && manager.references == nil {
		return nil, ErrInvalidProvider
	}
	return manager, nil
}

// Register installs each implemented navigation method. Only registered methods
// advertise their corresponding server capabilities. Duplicate methods,
// unsupported capabilities or any other registration failure return a
// *RegistrationError naming the feature and method and wrapping the server
// error.
func (m *Manager) Register(srv *server.Server) error {
	if m == nil || m.provider == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentDefinition.Method(), Cause: ErrInvalidProvider}
	}
	if srv == nil {
		return &RegistrationError{Feature: Feature, Method: m.firstMethod(), Cause: ErrInvalidServer}
	}
	if m.definition != nil {
		if err := m.registerDefinition(srv); err != nil {
			return err
		}
	}
	if m.declaration != nil {
		if err := m.registerDeclaration(srv); err != nil {
			return err
		}
	}
	if m.typeDef != nil {
		if err := m.registerTypeDefinition(srv); err != nil {
			return err
		}
	}
	if m.implementation != nil {
		if err := m.registerImplementation(srv); err != nil {
			return err
		}
	}
	if m.references != nil {
		if err := m.registerReferences(srv); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) firstMethod() string {
	switch {
	case m.definition != nil:
		return lsp318.TextDocumentDefinition.Method()
	case m.declaration != nil:
		return lsp318.TextDocumentDeclaration.Method()
	case m.typeDef != nil:
		return lsp318.TextDocumentTypeDefinition.Method()
	case m.implementation != nil:
		return lsp318.TextDocumentImplementation.Method()
	case m.references != nil:
		return lsp318.TextDocumentReferences.Method()
	default:
		return lsp318.TextDocumentDefinition.Method()
	}
}

func (m *Manager) registerDefinition(srv *server.Server) error {
	method := lsp318.TextDocumentDefinition.Method()
	var err error
	if m.workDone != nil {
		err = srv.HandleRequest(lsp318.TextDocumentDefinition, m.handleDefinition, lsp318.DefinitionOptions{
			WorkDoneProgress: cloneBool(m.workDone),
		})
	} else {
		err = srv.HandleRequest(lsp318.TextDocumentDefinition, m.handleDefinition)
	}
	if err != nil {
		return &RegistrationError{Feature: Feature, Method: method, Cause: err}
	}
	return nil
}

func (m *Manager) registerDeclaration(srv *server.Server) error {
	method := lsp318.TextDocumentDeclaration.Method()
	var err error
	if m.workDone != nil {
		err = srv.HandleRequest(lsp318.TextDocumentDeclaration, m.handleDeclaration, lsp318.DeclarationOptions{
			WorkDoneProgress: cloneBool(m.workDone),
		})
	} else {
		err = srv.HandleRequest(lsp318.TextDocumentDeclaration, m.handleDeclaration)
	}
	if err != nil {
		return &RegistrationError{Feature: Feature, Method: method, Cause: err}
	}
	return nil
}

func (m *Manager) registerTypeDefinition(srv *server.Server) error {
	method := lsp318.TextDocumentTypeDefinition.Method()
	var err error
	if m.workDone != nil {
		err = srv.HandleRequest(lsp318.TextDocumentTypeDefinition, m.handleTypeDefinition, lsp318.TypeDefinitionOptions{
			WorkDoneProgress: cloneBool(m.workDone),
		})
	} else {
		err = srv.HandleRequest(lsp318.TextDocumentTypeDefinition, m.handleTypeDefinition)
	}
	if err != nil {
		return &RegistrationError{Feature: Feature, Method: method, Cause: err}
	}
	return nil
}

func (m *Manager) registerImplementation(srv *server.Server) error {
	method := lsp318.TextDocumentImplementation.Method()
	var err error
	if m.workDone != nil {
		err = srv.HandleRequest(lsp318.TextDocumentImplementation, m.handleImplementation, lsp318.ImplementationOptions{
			WorkDoneProgress: cloneBool(m.workDone),
		})
	} else {
		err = srv.HandleRequest(lsp318.TextDocumentImplementation, m.handleImplementation)
	}
	if err != nil {
		return &RegistrationError{Feature: Feature, Method: method, Cause: err}
	}
	return nil
}

func (m *Manager) registerReferences(srv *server.Server) error {
	method := lsp318.TextDocumentReferences.Method()
	var err error
	if m.workDone != nil {
		err = srv.HandleRequest(lsp318.TextDocumentReferences, m.handleReferences, lsp318.ReferenceOptions{
			WorkDoneProgress: cloneBool(m.workDone),
		})
	} else {
		err = srv.HandleRequest(lsp318.TextDocumentReferences, m.handleReferences)
	}
	if err != nil {
		return &RegistrationError{Feature: Feature, Method: method, Cause: err}
	}
	return nil
}

func (m *Manager) handleDefinition(ctx context.Context, session *server.Session, params lsp318.DefinitionParams) (protocol.Nullable[lsp318.TextDocumentDefinitionResult], error) {
	shaped, present, err := m.resolve(ctx, session, params.TextDocument.URI, params.Position, linkDefinition, func(ctx context.Context, snapshot *document.Snapshot) (protocol.Nullable[Result], error) {
		return m.definition.Definition(ctx, snapshot, params)
	})
	if err != nil {
		return protocol.NullOf[lsp318.TextDocumentDefinitionResult](), err
	}
	if !present {
		return protocol.NullOf[lsp318.TextDocumentDefinitionResult](), nil
	}
	if shaped.useLinks {
		return protocol.Some(lsp318.NewTextDocumentDefinitionResultFromSliceDefinitionLink(shaped.links)), nil
	}
	return protocol.Some(lsp318.NewTextDocumentDefinitionResultFromDefinition(lsp318.NewDefinitionFromSliceLocation(shaped.locations))), nil
}

func (m *Manager) handleDeclaration(ctx context.Context, session *server.Session, params lsp318.DeclarationParams) (protocol.Nullable[lsp318.TextDocumentDeclarationResult], error) {
	shaped, present, err := m.resolve(ctx, session, params.TextDocument.URI, params.Position, linkDeclaration, func(ctx context.Context, snapshot *document.Snapshot) (protocol.Nullable[Result], error) {
		return m.declaration.Declaration(ctx, snapshot, params)
	})
	if err != nil {
		return protocol.NullOf[lsp318.TextDocumentDeclarationResult](), err
	}
	if !present {
		return protocol.NullOf[lsp318.TextDocumentDeclarationResult](), nil
	}
	if shaped.useLinks {
		return protocol.Some(lsp318.NewTextDocumentDeclarationResultFromSliceDeclarationLink(shaped.links)), nil
	}
	return protocol.Some(lsp318.NewTextDocumentDeclarationResultFromDeclaration(lsp318.NewDeclarationFromSliceLocation(shaped.locations))), nil
}

func (m *Manager) handleTypeDefinition(ctx context.Context, session *server.Session, params lsp318.TypeDefinitionParams) (protocol.Nullable[lsp318.TextDocumentTypeDefinitionResult], error) {
	shaped, present, err := m.resolve(ctx, session, params.TextDocument.URI, params.Position, linkTypeDefinition, func(ctx context.Context, snapshot *document.Snapshot) (protocol.Nullable[Result], error) {
		return m.typeDef.TypeDefinition(ctx, snapshot, params)
	})
	if err != nil {
		return protocol.NullOf[lsp318.TextDocumentTypeDefinitionResult](), err
	}
	if !present {
		return protocol.NullOf[lsp318.TextDocumentTypeDefinitionResult](), nil
	}
	if shaped.useLinks {
		return protocol.Some(lsp318.NewTextDocumentTypeDefinitionResultFromSliceDefinitionLink(shaped.links)), nil
	}
	return protocol.Some(lsp318.NewTextDocumentTypeDefinitionResultFromDefinition(lsp318.NewDefinitionFromSliceLocation(shaped.locations))), nil
}

func (m *Manager) handleImplementation(ctx context.Context, session *server.Session, params lsp318.ImplementationParams) (protocol.Nullable[lsp318.TextDocumentImplementationResult], error) {
	shaped, present, err := m.resolve(ctx, session, params.TextDocument.URI, params.Position, linkImplementation, func(ctx context.Context, snapshot *document.Snapshot) (protocol.Nullable[Result], error) {
		return m.implementation.Implementation(ctx, snapshot, params)
	})
	if err != nil {
		return protocol.NullOf[lsp318.TextDocumentImplementationResult](), err
	}
	if !present {
		return protocol.NullOf[lsp318.TextDocumentImplementationResult](), nil
	}
	if shaped.useLinks {
		return protocol.Some(lsp318.NewTextDocumentImplementationResultFromSliceDefinitionLink(shaped.links)), nil
	}
	return protocol.Some(lsp318.NewTextDocumentImplementationResultFromDefinition(lsp318.NewDefinitionFromSliceLocation(shaped.locations))), nil
}

func (m *Manager) handleReferences(ctx context.Context, session *server.Session, params lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[[]lsp318.Location](), ctxErr
	}
	if session == nil {
		return protocol.NullOf[[]lsp318.Location](), ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return protocol.NullOf[[]lsp318.Location](), fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	if _, posErr := snapshot.OffsetAt(params.Position); posErr != nil {
		return protocol.NullOf[[]lsp318.Location](), &ValidationError{Field: "position", Cause: posErr}
	}
	result, err := m.references.References(ctx, snapshot, params)
	if err != nil {
		return protocol.NullOf[[]lsp318.Location](), fmt.Errorf("navigation: provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return protocol.NullOf[[]lsp318.Location](), ctxErr
	}
	if result.IsAbsent() || result.IsNull() {
		return protocol.NullOf[[]lsp318.Location](), nil
	}
	locations, hasValue := result.Get()
	if !hasValue {
		return protocol.NullOf[[]lsp318.Location](), nil
	}
	prepared, prepareErr := prepareLocations(snapshot, session, locations)
	if prepareErr != nil {
		return protocol.NullOf[[]lsp318.Location](), prepareErr
	}
	return protocol.Some(prepared), nil
}

type linkSupportKind uint8

const (
	linkDefinition linkSupportKind = iota
	linkDeclaration
	linkTypeDefinition
	linkImplementation
)

type shapedNavigation struct {
	locations []lsp318.Location
	links     []lsp318.LocationLink
	useLinks  bool
}

func (m *Manager) resolve(ctx context.Context, session *server.Session, uri string, position lsp318.Position, kind linkSupportKind, call func(context.Context, *document.Snapshot) (protocol.Nullable[Result], error)) (shapedNavigation, bool, error) {
	ctx = nonNilContext(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return shapedNavigation{}, false, ctxErr
	}
	if session == nil {
		return shapedNavigation{}, false, ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(uri)
	if !ok {
		return shapedNavigation{}, false, fmt.Errorf("%w: %s", ErrDocumentNotOpen, uri)
	}
	if _, posErr := snapshot.OffsetAt(position); posErr != nil {
		return shapedNavigation{}, false, &ValidationError{Field: "position", Cause: posErr}
	}
	result, err := call(ctx, snapshot)
	if err != nil {
		return shapedNavigation{}, false, fmt.Errorf("navigation: provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return shapedNavigation{}, false, ctxErr
	}
	if result.IsAbsent() || result.IsNull() {
		return shapedNavigation{}, false, nil
	}
	value, hasValue := result.Get()
	if !hasValue {
		return shapedNavigation{}, false, nil
	}
	shaped, shapeErr := prepareResult(snapshot, session, session.ClientCapabilities(), kind, value)
	if shapeErr != nil {
		return shapedNavigation{}, false, shapeErr
	}
	return shaped, true, nil
}

func prepareResult(snapshot *document.Snapshot, session *server.Session, capabilities lsp318.ClientCapabilities, kind linkSupportKind, result Result) (shapedNavigation, error) {
	if result.Locations != nil && result.Links != nil {
		return shapedNavigation{}, &ValidationError{Field: "result", Cause: ErrInvalidResult}
	}
	if result.Links != nil {
		links := make([]lsp318.LocationLink, len(result.Links))
		for index, link := range result.Links {
			validated, linkErr := validateLocationLink(snapshot, session, link)
			if linkErr != nil {
				return shapedNavigation{}, &ValidationError{Field: fmt.Sprintf("links[%d]", index), Cause: linkErr}
			}
			links[index] = validated
		}
		if clientSupportsLinks(capabilities, kind) {
			return shapedNavigation{links: links, useLinks: true}, nil
		}
		locations := make([]lsp318.Location, len(links))
		for index, link := range links {
			locations[index] = lsp318.Location{URI: link.TargetURI, Range: link.TargetSelectionRange}
		}
		return shapedNavigation{locations: locations}, nil
	}
	locations, err := prepareLocations(snapshot, session, result.Locations)
	if err != nil {
		return shapedNavigation{}, err
	}
	return shapedNavigation{locations: locations}, nil
}

func prepareLocations(snapshot *document.Snapshot, session *server.Session, locations []lsp318.Location) ([]lsp318.Location, error) {
	prepared := make([]lsp318.Location, len(locations))
	for index, location := range locations {
		if err := validateLocation(snapshot, session, location); err != nil {
			return nil, &ValidationError{Field: fmt.Sprintf("locations[%d]", index), Cause: err}
		}
		prepared[index] = location
	}
	return prepared, nil
}

func validateLocation(snapshot *document.Snapshot, session *server.Session, location lsp318.Location) error {
	target, found, err := targetSnapshot(snapshot, session, location.URI)
	if err != nil {
		return err
	}
	if found {
		if rangeErr := target.ValidateRange(location.Range); rangeErr != nil {
			return fmt.Errorf("%w: range: %w", ErrInvalidLocation, rangeErr)
		}
		return nil
	}
	if rangeErr := validateSyntacticRange(location.Range); rangeErr != nil {
		return fmt.Errorf("%w: range: %w", ErrInvalidLocation, rangeErr)
	}
	return nil
}

func validateLocationLink(snapshot *document.Snapshot, session *server.Session, link lsp318.LocationLink) (lsp318.LocationLink, error) {
	if link.OriginSelectionRange != nil {
		if rangeErr := snapshot.ValidateRange(*link.OriginSelectionRange); rangeErr != nil {
			return lsp318.LocationLink{}, fmt.Errorf("%w: originSelectionRange: %w", ErrInvalidLocation, rangeErr)
		}
		origin := *link.OriginSelectionRange
		link.OriginSelectionRange = &origin
	}
	target, found, err := targetSnapshot(snapshot, session, link.TargetURI)
	if err != nil {
		return lsp318.LocationLink{}, err
	}
	validateRange := validateSyntacticRange
	if found {
		validateRange = target.ValidateRange
	}
	if rangeErr := validateRange(link.TargetRange); rangeErr != nil {
		return lsp318.LocationLink{}, fmt.Errorf("%w: targetRange: %w", ErrInvalidLocation, rangeErr)
	}
	if rangeErr := validateRange(link.TargetSelectionRange); rangeErr != nil {
		return lsp318.LocationLink{}, fmt.Errorf("%w: targetSelectionRange: %w", ErrInvalidLocation, rangeErr)
	}
	if document.ComparePositions(link.TargetSelectionRange.Start, link.TargetRange.Start) < 0 ||
		document.ComparePositions(link.TargetSelectionRange.End, link.TargetRange.End) > 0 {
		return lsp318.LocationLink{}, fmt.Errorf("%w: targetSelectionRange must be contained in targetRange", ErrInvalidLocation)
	}
	return link, nil
}

func targetSnapshot(snapshot *document.Snapshot, session *server.Session, rawURI string) (*document.Snapshot, bool, error) {
	uri, err := document.ParseURI(rawURI)
	if err != nil {
		return nil, false, fmt.Errorf("%w: uri: %w", ErrInvalidLocation, err)
	}
	if uri.Equal(snapshot.URI()) {
		return snapshot, true, nil
	}
	if session != nil {
		if other, ok := session.Snapshot(uri.String()); ok {
			return other, true, nil
		}
	}
	return nil, false, nil
}

func validateSyntacticRange(r lsp318.Range) error {
	if document.ComparePositions(r.End, r.Start) < 0 {
		return &document.RangeError{Start: r.Start, End: r.End, Reason: "end before start"}
	}
	return nil
}

func clientSupportsLinks(capabilities lsp318.ClientCapabilities, kind linkSupportKind) bool {
	textDocument := capabilities.TextDocument
	if textDocument == nil {
		return false
	}
	switch kind {
	case linkDefinition:
		return textDocument.Definition != nil && boolValue(textDocument.Definition.LinkSupport)
	case linkDeclaration:
		return textDocument.Declaration != nil && boolValue(textDocument.Declaration.LinkSupport)
	case linkTypeDefinition:
		return textDocument.TypeDefinition != nil && boolValue(textDocument.TypeDefinition.LinkSupport)
	case linkImplementation:
		return textDocument.Implementation != nil && boolValue(textDocument.Implementation.LinkSupport)
	default:
		return false
	}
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
