package diagnostics

import (
	"context"
	"fmt"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

// Options configures pull diagnostic capability computation and result
// shaping. InterFileDependencies and WorkspaceDiagnostics are emitted in the
// diagnosticProvider capability; Identifier and WorkDoneProgress refine it.
// WorkspaceDiagnostics also registers workspace/diagnostic. PreserveOrder
// keeps the provider's diagnostic order instead of applying the deterministic
// document-order sort.
type Options struct {
	Identifier            *string
	WorkDoneProgress      *bool
	InterFileDependencies bool
	WorkspaceDiagnostics  bool
	PreserveOrder         bool
}

// Manager registers pull diagnostic handlers on a server using one Provider.
// The Provider is called for single-document pulls and, when workspace
// diagnostics are enabled, for each open document snapshot.
type Manager struct {
	provider      Provider
	options       lsp318.DiagnosticOptions
	preserveOrder bool
}

// NewManager validates the provider and builds a pull diagnostic manager. A
// nil provider returns ErrInvalidProvider.
func NewManager(provider Provider, options Options) (*Manager, error) {
	if provider == nil {
		return nil, ErrInvalidProvider
	}
	manager := &Manager{
		provider: provider,
		options: lsp318.DiagnosticOptions{
			InterFileDependencies: options.InterFileDependencies,
			WorkspaceDiagnostics:  options.WorkspaceDiagnostics,
			Identifier:            cloneString(options.Identifier),
			WorkDoneProgress:      cloneBool(options.WorkDoneProgress),
		},
		preserveOrder: options.PreserveOrder,
	}
	return manager, nil
}

// DiagnosticOptions returns the capabilities computed for registration.
func (m *Manager) DiagnosticOptions() lsp318.DiagnosticOptions {
	if m == nil {
		return lsp318.DiagnosticOptions{}
	}
	options := m.options
	options.Identifier = cloneString(m.options.Identifier)
	options.WorkDoneProgress = cloneBool(m.options.WorkDoneProgress)
	return options
}

// Register installs textDocument/diagnostic and, when WorkspaceDiagnostics is
// true, workspace/diagnostic. Duplicate methods, unsupported capabilities or
// any other registration failure return a *RegistrationError naming the
// feature and method and wrapping the server error.
func (m *Manager) Register(srv *server.Server) error {
	if m == nil || m.provider == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentDiagnostic.Method(), Cause: ErrInvalidProvider}
	}
	if srv == nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentDiagnostic.Method(), Cause: ErrInvalidServer}
	}
	if err := srv.HandleRequest(lsp318.TextDocumentDiagnostic, m.handleDocument, m.options); err != nil {
		return &RegistrationError{Feature: Feature, Method: lsp318.TextDocumentDiagnostic.Method(), Cause: err}
	}
	if m.options.WorkspaceDiagnostics {
		if err := srv.HandleRequest(lsp318.WorkspaceDiagnostic, m.handleWorkspace); err != nil {
			return &RegistrationError{Feature: Feature, Method: lsp318.WorkspaceDiagnostic.Method(), Cause: err}
		}
	}
	return nil
}

func (m *Manager) handleDocument(ctx context.Context, session *server.Session, params lsp318.DocumentDiagnosticParams) (lsp318.DocumentDiagnosticReport, error) {
	ctx = nonNilContext(ctx)
	if err := ctx.Err(); err != nil {
		return lsp318.DocumentDiagnosticReport{}, err
	}
	if session == nil {
		return lsp318.DocumentDiagnosticReport{}, ErrInvalidSession
	}
	snapshot, ok := session.Snapshot(params.TextDocument.URI)
	if !ok {
		return lsp318.DocumentDiagnosticReport{}, fmt.Errorf("%w: %s", ErrDocumentNotOpen, params.TextDocument.URI)
	}
	return m.documentReport(ctx, session, snapshot, params.PreviousResultID)
}

func (m *Manager) documentReport(ctx context.Context, session *server.Session, snapshot *document.Snapshot, previousResultID *string) (lsp318.DocumentDiagnosticReport, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return lsp318.DocumentDiagnosticReport{}, ctxErr
	}
	diagnostics, err := m.provider.Diagnostics(ctx, snapshot)
	if err != nil {
		return lsp318.DocumentDiagnosticReport{}, fmt.Errorf("diagnostics: provider: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return lsp318.DocumentDiagnosticReport{}, ctxErr
	}
	prepared, err := prepareDiagnostics(snapshot, session, diagnostics, m.preserveOrder)
	if err != nil {
		return lsp318.DocumentDiagnosticReport{}, err
	}
	resultID, err := diagnosticResultID(snapshot, prepared)
	if err != nil {
		return lsp318.DocumentDiagnosticReport{}, err
	}
	if previousResultID != nil && *previousResultID == resultID {
		return lsp318.NewDocumentDiagnosticReportFromRelatedUnchangedDocumentDiagnosticReport(lsp318.RelatedUnchangedDocumentDiagnosticReport{
			Kind:     string(lsp318.DocumentDiagnosticReportKindUnchanged),
			ResultID: resultID,
		}), nil
	}
	return lsp318.NewDocumentDiagnosticReportFromRelatedFullDocumentDiagnosticReport(lsp318.RelatedFullDocumentDiagnosticReport{
		Kind:     string(lsp318.DocumentDiagnosticReportKindFull),
		ResultID: &resultID,
		Items:    prepared,
	}), nil
}

func (m *Manager) handleWorkspace(ctx context.Context, session *server.Session, params lsp318.WorkspaceDiagnosticParams) (lsp318.WorkspaceDiagnosticReport, error) {
	ctx = nonNilContext(ctx)
	if err := ctx.Err(); err != nil {
		return lsp318.WorkspaceDiagnosticReport{}, err
	}
	if session == nil {
		return lsp318.WorkspaceDiagnosticReport{}, ErrInvalidSession
	}
	previous := make(map[string]string, len(params.PreviousResultIds))
	for _, item := range params.PreviousResultIds {
		uri := item.URI
		if parsed, err := document.ParseURI(item.URI); err == nil {
			uri = parsed.String()
		}
		previous[uri] = item.Value
	}
	snapshots := session.Snapshots()
	items := make([]lsp318.WorkspaceDocumentDiagnosticReport, 0, len(snapshots))
	for _, snapshot := range snapshots {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return lsp318.WorkspaceDiagnosticReport{}, ctxErr
		}
		diagnostics, err := m.provider.Diagnostics(ctx, snapshot)
		if err != nil {
			return lsp318.WorkspaceDiagnosticReport{}, fmt.Errorf("diagnostics: provider for %s: %w", snapshot.URI(), err)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return lsp318.WorkspaceDiagnosticReport{}, ctxErr
		}
		prepared, err := prepareDiagnostics(snapshot, session, diagnostics, m.preserveOrder)
		if err != nil {
			return lsp318.WorkspaceDiagnosticReport{}, err
		}
		resultID, err := diagnosticResultID(snapshot, prepared)
		if err != nil {
			return lsp318.WorkspaceDiagnosticReport{}, err
		}
		uri := snapshot.URI().String()
		version := protocol.Some(snapshot.Version())
		if value, ok := previous[uri]; ok && value == resultID {
			items = append(items, lsp318.NewWorkspaceDocumentDiagnosticReportFromWorkspaceUnchangedDocumentDiagnosticReport(lsp318.WorkspaceUnchangedDocumentDiagnosticReport{
				Kind:     string(lsp318.DocumentDiagnosticReportKindUnchanged),
				ResultID: resultID,
				URI:      uri,
				Version:  version,
			}))
			continue
		}
		items = append(items, lsp318.NewWorkspaceDocumentDiagnosticReportFromWorkspaceFullDocumentDiagnosticReport(lsp318.WorkspaceFullDocumentDiagnosticReport{
			Kind:     string(lsp318.DocumentDiagnosticReportKindFull),
			ResultID: &resultID,
			Items:    prepared,
			URI:      uri,
			Version:  version,
		}))
	}
	return lsp318.WorkspaceDiagnosticReport{Items: items}, nil
}

// SupportsRefresh reports whether the session's client advertised
// workspace.diagnostics.refreshSupport.
func (m *Manager) SupportsRefresh(session *server.Session) bool {
	if session == nil {
		return false
	}
	capabilities := session.ClientCapabilities()
	if capabilities.Workspace == nil || capabilities.Workspace.Diagnostics == nil || capabilities.Workspace.Diagnostics.RefreshSupport == nil {
		return false
	}
	return *capabilities.Workspace.Diagnostics.RefreshSupport
}

// Refresh asks the client to refresh pulled diagnostics when it advertised
// workspace.diagnostics.refreshSupport. Without that capability it returns
// ErrRefreshUnsupported and sends nothing.
func (m *Manager) Refresh(ctx context.Context, session *server.Session) error {
	ctx = nonNilContext(ctx)
	if session == nil {
		return ErrInvalidSession
	}
	if !m.SupportsRefresh(session) {
		return ErrRefreshUnsupported
	}
	if _, err := session.Client().Call(ctx, lsp318.WorkspaceDiagnosticRefresh, protocol.NoParams{}); err != nil {
		return fmt.Errorf("diagnostics: refresh: %w", err)
	}
	return nil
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
