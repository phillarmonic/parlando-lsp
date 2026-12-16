package diagnostics

import (
	"context"
	"fmt"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

// Publisher sends versioned textDocument/publishDiagnostics notifications for
// one session. It validates diagnostic ranges against the supplied snapshot,
// orders diagnostics deterministically, refuses snapshots older than the
// open document's current version, and sends an empty diagnostic list to
// clear a document's diagnostics.
type Publisher struct {
	session *server.Session
}

// NewPublisher creates a Publisher bound to session. A nil session returns
// ErrInvalidSession.
func NewPublisher(session *server.Session) (*Publisher, error) {
	if session == nil {
		return nil, ErrInvalidSession
	}
	return &Publisher{session: session}, nil
}

// Publish validates diagnostics against snapshot and sends them for the
// snapshot's URI and version. A snapshot whose version is older than the
// session's current open document version is refused with ErrStaleVersion.
// Tags, related information, code, codeDescription, source and data are passed
// through unchanged.
func (p *Publisher) Publish(ctx context.Context, snapshot *document.Snapshot, diagnostics []lsp318.Diagnostic) error {
	if p == nil || p.session == nil {
		return ErrInvalidSession
	}
	ctx = nonNilContext(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if snapshot == nil {
		return ErrNilSnapshot
	}
	uri := snapshot.URI().String()
	if current, ok := p.session.Document(uri); ok && snapshot.Version() < current.Snapshot.Version() {
		return fmt.Errorf("%w: %s has version %d, snapshot has version %d",
			ErrStaleVersion, uri, current.Snapshot.Version(), snapshot.Version())
	}
	prepared, err := prepareDiagnostics(snapshot, p.session, diagnostics, false)
	if err != nil {
		return err
	}
	version := snapshot.Version()
	params := lsp318.PublishDiagnosticsParams{
		URI:         uri,
		Version:     &version,
		Diagnostics: prepared,
	}
	if err := p.session.Client().Notify(ctx, lsp318.TextDocumentPublishDiagnostics, params); err != nil {
		return fmt.Errorf("diagnostics: publish: %w", err)
	}
	return nil
}

// Clear publishes an empty diagnostic list for snapshot, clearing the
// document's diagnostics on the client. The snapshot version check is the
// same as Publish.
func (p *Publisher) Clear(ctx context.Context, snapshot *document.Snapshot) error {
	return p.Publish(ctx, snapshot, []lsp318.Diagnostic{})
}
