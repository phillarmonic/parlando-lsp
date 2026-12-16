package main

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"

	"github.com/phillarmonic/parlando-lsp/document"
	tiny "github.com/phillarmonic/parlando-lsp/examples/tiny-lsp/tiny"
	"github.com/phillarmonic/parlando-lsp/feature/codeaction"
	"github.com/phillarmonic/parlando-lsp/feature/completion"
	"github.com/phillarmonic/parlando-lsp/feature/diagnostics"
	"github.com/phillarmonic/parlando-lsp/feature/formatting"
	"github.com/phillarmonic/parlando-lsp/feature/hover"
	"github.com/phillarmonic/parlando-lsp/feature/navigation"
	"github.com/phillarmonic/parlando-lsp/feature/rename"
	"github.com/phillarmonic/parlando-lsp/feature/symbols"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

func newServer() (*server.Server, error) {
	srv, err := server.New(server.Options{
		Name:       "tiny-lsp",
		Version:    version,
		Middleware: []server.Middleware{pushDiagnostics},
	})
	if err != nil {
		return nil, err
	}
	provider := tinyProvider{}
	diagnosticsManager, err := diagnostics.NewManager(provider, diagnostics.Options{
		Identifier: new("tiny"),
	})
	if err != nil {
		return nil, err
	}
	if err = diagnosticsManager.Register(srv); err != nil {
		return nil, err
	}
	completionManager, err := completion.NewManager(provider, completion.Options{
		ResolveProvider: true,
	})
	if err != nil {
		return nil, err
	}
	if err = completionManager.Register(srv); err != nil {
		return nil, err
	}
	hoverManager, err := hover.NewManager(provider, hover.Options{})
	if err != nil {
		return nil, err
	}
	if err = hoverManager.Register(srv); err != nil {
		return nil, err
	}
	navigationManager, err := navigation.NewManager(provider, navigation.Options{})
	if err != nil {
		return nil, err
	}
	if err = navigationManager.Register(srv); err != nil {
		return nil, err
	}
	symbolsManager, err := symbols.NewManager(provider, symbols.Options{
		WorkspaceSymbols: true,
	})
	if err != nil {
		return nil, err
	}
	if err = symbolsManager.Register(srv); err != nil {
		return nil, err
	}
	formattingManager, err := formatting.NewManager(provider, formatting.Options{})
	if err != nil {
		return nil, err
	}
	if err = formattingManager.Register(srv); err != nil {
		return nil, err
	}
	renameManager, err := rename.NewManager(provider, rename.Options{})
	if err != nil {
		return nil, err
	}
	if err = renameManager.Register(srv); err != nil {
		return nil, err
	}
	codeActionManager, err := codeaction.NewManager(provider, codeaction.Options{
		CodeActionKinds: []lsp318.CodeActionKind{lsp318.CodeActionKindQuickFix},
	})
	if err != nil {
		return nil, err
	}
	if err = codeActionManager.Register(srv); err != nil {
		return nil, err
	}
	return srv, nil
}

type tinyProvider struct{}

func (tinyProvider) Diagnostics(ctx context.Context, snapshot *document.Snapshot) ([]lsp318.Diagnostic, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return tiny.Diagnostics(snapshot), nil
}

func (tinyProvider) Complete(ctx context.Context, snapshot *document.Snapshot, params lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
	if err := ctx.Err(); err != nil {
		return lsp318.TextDocumentCompletionResult{}, err
	}
	items := tiny.Completion(snapshot, params.Position)
	return lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem(items), nil
}

func (tinyProvider) Resolve(ctx context.Context, item lsp318.CompletionItem) (lsp318.CompletionItem, error) {
	if err := ctx.Err(); err != nil {
		return lsp318.CompletionItem{}, err
	}
	return tiny.Resolve(item), nil
}

func (tinyProvider) Hover(ctx context.Context, snapshot *document.Snapshot, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
	if err := ctx.Err(); err != nil {
		return protocol.NullOf[lsp318.Hover](), err
	}
	result, ok := tiny.Hover(snapshot, params.Position)
	if !ok {
		return protocol.NullOf[lsp318.Hover](), nil
	}
	return protocol.Some(result), nil
}

func (tinyProvider) Definition(ctx context.Context, snapshot *document.Snapshot, params lsp318.DefinitionParams) (protocol.Nullable[navigation.Result], error) {
	if err := ctx.Err(); err != nil {
		return protocol.NullOf[navigation.Result](), err
	}
	locations := tiny.Definition(snapshot, params.Position)
	if locations == nil {
		return protocol.NullOf[navigation.Result](), nil
	}
	return protocol.Some(navigation.Result{Locations: locations}), nil
}

func (tinyProvider) References(ctx context.Context, snapshot *document.Snapshot, params lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error) {
	if err := ctx.Err(); err != nil {
		return protocol.NullOf[[]lsp318.Location](), err
	}
	locations := tiny.References(snapshot, params.Position, params.Context.IncludeDeclaration)
	if locations == nil {
		return protocol.NullOf[[]lsp318.Location](), nil
	}
	return protocol.Some(locations), nil
}

func (tinyProvider) DocumentSymbols(ctx context.Context, snapshot *document.Snapshot, _ lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
	if err := ctx.Err(); err != nil {
		return lsp318.TextDocumentDocumentSymbolResult{}, err
	}
	documentSymbols := tiny.DocumentSymbols(snapshot)
	if documentSymbols == nil {
		documentSymbols = []lsp318.DocumentSymbol{}
	}
	return lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol(documentSymbols), nil
}

func (tinyProvider) WorkspaceSymbols(ctx context.Context, snapshots []*document.Snapshot, params lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error) {
	if err := ctx.Err(); err != nil {
		return lsp318.WorkspaceSymbolResult{}, err
	}
	workspaceSymbols := tiny.WorkspaceSymbols(snapshots, params.Query)
	if workspaceSymbols == nil {
		workspaceSymbols = []lsp318.SymbolInformation{}
	}
	return lsp318.NewWorkspaceSymbolResultFromSliceSymbolInformation(workspaceSymbols), nil
}

func (tinyProvider) Format(ctx context.Context, snapshot *document.Snapshot, _ lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	if err := ctx.Err(); err != nil {
		return protocol.NullOf[[]lsp318.TextEdit](), err
	}
	edits := tiny.Format(snapshot)
	if edits == nil {
		edits = []lsp318.TextEdit{}
	}
	return protocol.Some(edits), nil
}

func (tinyProvider) PrepareRename(ctx context.Context, snapshot *document.Snapshot, params lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error) {
	if err := ctx.Err(); err != nil {
		return protocol.NullOf[lsp318.PrepareRenameResult](), err
	}
	result, ok := tiny.PrepareRename(snapshot, params.Position)
	if !ok {
		return protocol.NullOf[lsp318.PrepareRenameResult](), nil
	}
	return protocol.Some(result), nil
}

func (tinyProvider) Rename(ctx context.Context, snapshot *document.Snapshot, params lsp318.RenameParams) (protocol.Nullable[rename.Result], error) {
	if err := ctx.Err(); err != nil {
		return protocol.NullOf[rename.Result](), err
	}
	changes, ok, err := tiny.Rename(snapshot, params.Position, params.NewName)
	if err != nil {
		if errors.Is(err, tiny.ErrInvalidName) {
			return protocol.NullOf[rename.Result](), fmt.Errorf("%w: %q is not a Tiny identifier", rename.ErrInvalidNewName, params.NewName)
		}
		return protocol.NullOf[rename.Result](), err
	}
	if !ok || len(changes) == 0 {
		return protocol.NullOf[rename.Result](), nil
	}
	return protocol.Some(rename.Result{Changes: changes}), nil
}

func (tinyProvider) CodeActions(ctx context.Context, snapshot *document.Snapshot, params lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	actions := tiny.CodeActions(snapshot, params)
	if actions == nil {
		actions = []lsp318.TextDocumentCodeActionResult{}
	}
	return actions, nil
}

// pushDiagnostics publishes Tiny diagnostics after document open and change
// notifications update the session store, and clears them when a document
// closes. The runtime owns textDocument/didOpen, didChange and didClose
// registration, so push diagnostics observe those notifications in middleware.
func pushDiagnostics(ctx context.Context, session *server.Session, method string, params jsontext.Value, next server.Next) (jsontext.Value, error) {
	if method == lsp318.TextDocumentDidClose.Method() {
		var closeParams lsp318.DidCloseTextDocumentParams
		decodeErr := json.Unmarshal(params, &closeParams)
		var before *document.Snapshot
		var hadDocument bool
		if decodeErr == nil {
			before, hadDocument = session.Snapshot(closeParams.TextDocument.URI)
		}
		result, err := next(ctx, params)
		if err != nil {
			return result, err
		}
		if decodeErr != nil {
			return result, decodeErr
		}
		if !hadDocument {
			return result, nil
		}
		publisher, publishErr := diagnostics.NewPublisher(session)
		if publishErr != nil {
			return result, publishErr
		}
		if clearErr := publisher.Clear(ctx, before); clearErr != nil {
			return result, clearErr
		}
		return result, nil
	}
	result, err := next(ctx, params)
	if err != nil {
		return result, err
	}
	var uri string
	switch method {
	case lsp318.TextDocumentDidOpen.Method():
		var openParams lsp318.DidOpenTextDocumentParams
		if decodeErr := json.Unmarshal(params, &openParams); decodeErr != nil {
			return result, decodeErr
		}
		uri = openParams.TextDocument.URI
	case lsp318.TextDocumentDidChange.Method():
		var changeParams lsp318.DidChangeTextDocumentParams
		if decodeErr := json.Unmarshal(params, &changeParams); decodeErr != nil {
			return result, decodeErr
		}
		uri = changeParams.TextDocument.URI
	default:
		return result, nil
	}
	snapshot, ok := session.Snapshot(uri)
	if !ok {
		return result, nil
	}
	publisher, publishErr := diagnostics.NewPublisher(session)
	if publishErr != nil {
		return result, publishErr
	}
	items, diagnosticsErr := (tinyProvider{}).Diagnostics(ctx, snapshot)
	if diagnosticsErr != nil {
		return result, diagnosticsErr
	}
	if publishErr := publisher.Publish(ctx, snapshot, items); publishErr != nil {
		return result, publishErr
	}
	return result, nil
}
