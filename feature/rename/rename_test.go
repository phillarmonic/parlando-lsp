package rename

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

type renameFunc func(context.Context, *document.Snapshot, lsp318.RenameParams) (protocol.Nullable[Result], error)

func (f renameFunc) Rename(ctx context.Context, snapshot *document.Snapshot, params lsp318.RenameParams) (protocol.Nullable[Result], error) {
	return f(ctx, snapshot, params)
}

type renameOnly struct {
	rename renameFunc
}

func (p *renameOnly) Rename(ctx context.Context, snapshot *document.Snapshot, params lsp318.RenameParams) (protocol.Nullable[Result], error) {
	return p.rename(ctx, snapshot, params)
}

type prepareRenameFunc func(context.Context, *document.Snapshot, lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error)

type renamePrepareProvider struct {
	rename  renameFunc
	prepare prepareRenameFunc
}

func (p *renamePrepareProvider) Rename(ctx context.Context, snapshot *document.Snapshot, params lsp318.RenameParams) (protocol.Nullable[Result], error) {
	return p.rename(ctx, snapshot, params)
}

func (p *renamePrepareProvider) PrepareRename(ctx context.Context, snapshot *document.Snapshot, params lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error) {
	return p.prepare(ctx, snapshot, params)
}

func renameParams(t *testing.T, uri, newName string) jsontext.Value {
	t.Helper()
	return mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": 0, "character": 1},
		"newName":      newName,
	})
}

func prepareParams(t *testing.T, uri string) jsontext.Value {
	t.Helper()
	return mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": 0, "character": 1},
	})
}

func TestRenamePrepareAdvertisedOnlyWhenRegistered(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	rename := func(context.Context, *document.Snapshot, lsp318.RenameParams) (protocol.Nullable[Result], error) {
		return protocol.Some(Result{Changes: map[string][]lsp318.TextEdit{
			uri: {{
				Range:   lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}},
				NewText: "tidy",
			}},
		}}), nil
	}
	only := &renameOnly{rename: rename}
	onlyManager, err := NewManager(only, Options{})
	if err != nil {
		t.Fatalf("NewManager only: %v", err)
	}
	onlyHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := onlyManager.Register(srv); registerErr != nil {
			t.Fatalf("Register only: %v", registerErr)
		}
	})
	onlyInitialized := onlyHarness.initialize(nil)
	if onlyInitialized.Capabilities.RenameProvider.Value != true {
		t.Fatalf("renameProvider = %#v, want true without prepare", onlyInitialized.Capabilities.RenameProvider.Value)
	}
	onlyHarness.didOpen(uri, 1, "tiny\n")
	if _, failure := onlyHarness.client.request(lsp318.TextDocumentPrepareRename.Method(), prepareParams(t, uri)); failure == nil ||
		failure.Code != int(lsp318.ErrorCodesMethodNotFound) {
		t.Fatalf("unregistered prepare failure = %+v, want method not found", failure)
	}

	prepareRange := lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}}
	withPrepare := &renamePrepareProvider{
		rename: rename,
		prepare: func(context.Context, *document.Snapshot, lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error) {
			return protocol.Some(lsp318.NewPrepareRenameResultFromPrepareRenamePlaceholder(lsp318.PrepareRenamePlaceholder{
				Range:       prepareRange,
				Placeholder: "tiny",
			})), nil
		},
	}
	prepareManager, err := NewManager(withPrepare, Options{})
	if err != nil {
		t.Fatalf("NewManager prepare: %v", err)
	}
	prepareHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := prepareManager.Register(srv); registerErr != nil {
			t.Fatalf("Register prepare: %v", registerErr)
		}
	})
	preparedInitialized := prepareHarness.initialize(nil)
	renameOptions, ok := preparedInitialized.Capabilities.RenameProvider.Value.(lsp318.RenameOptions)
	if !ok || renameOptions.PrepareProvider == nil || !*renameOptions.PrepareProvider {
		t.Fatalf("renameProvider = %#v, want RenameOptions with prepareProvider true", preparedInitialized.Capabilities.RenameProvider.Value)
	}
	prepareHarness.didOpen(uri, 1, "tiny\n")
	raw, failure := prepareHarness.client.request(lsp318.TextDocumentPrepareRename.Method(), prepareParams(t, uri))
	if failure != nil {
		t.Fatalf("prepareRename failed: %+v", failure)
	}
	var placeholder lsp318.PrepareRenamePlaceholder
	if decodeErr := json.Unmarshal(raw, &placeholder); decodeErr != nil {
		t.Fatalf("decode prepare result: %v", decodeErr)
	}
	if placeholder.Range != prepareRange || placeholder.Placeholder != "tiny" {
		t.Fatalf("prepare result = %+v", placeholder)
	}

	nullPrepare := &renamePrepareProvider{
		rename: rename,
		prepare: func(context.Context, *document.Snapshot, lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error) {
			return protocol.NullOf[lsp318.PrepareRenameResult](), nil
		},
	}
	nullManager, err := NewManager(nullPrepare, Options{})
	if err != nil {
		t.Fatalf("NewManager null prepare: %v", err)
	}
	nullHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := nullManager.Register(srv); registerErr != nil {
			t.Fatalf("Register null prepare: %v", registerErr)
		}
	})
	nullHarness.initialize(nil)
	nullHarness.didOpen(uri, 1, "tiny\n")
	raw, failure = nullHarness.client.request(lsp318.TextDocumentPrepareRename.Method(), prepareParams(t, uri))
	if failure != nil || string(raw) != "null" {
		t.Fatalf("null prepare result = %s, %+v, want null", raw, failure)
	}
}

func TestRenameVersionedDocumentChangesOnlyWhenSupported(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	const encodedURI = "file:///workspace/%6dain.tiny"
	editRange := lsp318.Range{
		Start: lsp318.Position{Line: 0, Character: 0},
		End:   lsp318.Position{Line: 0, Character: 4},
	}
	provider := &renameOnly{rename: func(_ context.Context, _ *document.Snapshot, params lsp318.RenameParams) (protocol.Nullable[Result], error) {
		if params.NewName != "tidy" {
			t.Fatalf("newName = %q, want tidy", params.NewName)
		}
		return protocol.Some(Result{Changes: map[string][]lsp318.TextEdit{
			encodedURI: {{Range: editRange, NewText: "tidy"}},
		}}), nil
	}}
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	versioned := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register versioned: %v", registerErr)
		}
	})
	versioned.initialize(jsontext.Value(`{"workspace":{"workspaceEdit":{"documentChanges":true}}}`))
	versioned.didOpen(uri, 3, "tiny\n")
	raw, failure := versioned.client.request(lsp318.TextDocumentRename.Method(), renameParams(t, uri, "tidy"))
	if failure != nil {
		t.Fatalf("versioned rename failed: %+v", failure)
	}
	var versionedEdit map[string]jsontext.Value
	if decodeErr := json.Unmarshal(raw, &versionedEdit); decodeErr != nil {
		t.Fatalf("decode versioned edit: %v", decodeErr)
	}
	if _, hasChanges := versionedEdit["changes"]; hasChanges {
		t.Fatalf("versioned edit has changes: %s", raw)
	}
	documentChanges, hasDocumentChanges := versionedEdit["documentChanges"]
	if !hasDocumentChanges {
		t.Fatalf("versioned edit missing documentChanges: %s", raw)
	}
	var operations []struct {
		TextDocument struct {
			Version *int32 `json:"version"`
			URI     string `json:"uri"`
		} `json:"textDocument"`
		Edits []lsp318.TextEdit `json:"edits"`
	}
	if decodeErr := json.Unmarshal(documentChanges, &operations); decodeErr != nil {
		t.Fatalf("decode documentChanges: %v", decodeErr)
	}
	if len(operations) != 1 || operations[0].TextDocument.URI != uri || operations[0].TextDocument.Version == nil ||
		*operations[0].TextDocument.Version != 3 || len(operations[0].Edits) != 1 || operations[0].Edits[0].NewText != "tidy" {
		t.Fatalf("documentChanges = %+v, want versioned normalized URI at version 3", operations)
	}

	plain := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register plain: %v", registerErr)
		}
	})
	plain.initialize(nil)
	plain.didOpen(uri, 3, "tiny\n")
	raw, failure = plain.client.request(lsp318.TextDocumentRename.Method(), renameParams(t, uri, "tidy"))
	if failure != nil {
		t.Fatalf("plain rename failed: %+v", failure)
	}
	var plainEdit struct {
		Changes         map[string][]lsp318.TextEdit `json:"changes"`
		DocumentChanges jsontext.Value               `json:"documentChanges"`
	}
	if decodeErr := json.Unmarshal(raw, &plainEdit); decodeErr != nil {
		t.Fatalf("decode plain edit: %v", decodeErr)
	}
	if len(plainEdit.Changes) != 1 || len(plainEdit.Changes[uri]) != 1 || plainEdit.Changes[uri][0].NewText != "tidy" {
		t.Fatalf("plain changes = %+v, want normalized URI edits", plainEdit.Changes)
	}
	if len(plainEdit.DocumentChanges) != 0 {
		t.Fatalf("plain edit has documentChanges: %s", raw)
	}
}

func TestRenameInvalidNewNameUserFacingAndValidationErrors(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	invalidProvider := &renameOnly{rename: func(_ context.Context, _ *document.Snapshot, params lsp318.RenameParams) (protocol.Nullable[Result], error) {
		return protocol.NullOf[Result](), fmt.Errorf("%w: %q is not a valid identifier", ErrInvalidNewName, params.NewName)
	}}
	invalidManager, err := NewManager(invalidProvider, Options{})
	if err != nil {
		t.Fatalf("NewManager invalid: %v", err)
	}
	invalidHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := invalidManager.Register(srv); registerErr != nil {
			t.Fatalf("Register invalid: %v", registerErr)
		}
	})
	invalidHarness.initialize(nil)
	invalidHarness.didOpen(uri, 1, "tiny\n")
	_, failure := invalidHarness.client.request(lsp318.TextDocumentRename.Method(), renameParams(t, uri, "1bad"))
	if failure == nil || failure.Code != int(lsp318.LSPErrorCodesRequestFailed) || !strings.Contains(failure.Message, "1bad") ||
		!strings.Contains(failure.Message, "invalid new name") || failure.Message == "internal error" {
		t.Fatalf("invalid name failure = %+v, want RequestFailed user-facing message", failure)
	}

	overlapping := []lsp318.TextEdit{
		{Range: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 3}}, NewText: "a"},
		{Range: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 2}, End: lsp318.Position{Line: 0, Character: 4}}, NewText: "b"},
	}
	overlapProvider := &renameOnly{rename: func(context.Context, *document.Snapshot, lsp318.RenameParams) (protocol.Nullable[Result], error) {
		return protocol.Some(Result{Changes: map[string][]lsp318.TextEdit{uri: overlapping}}), nil
	}}
	overlapManager, err := NewManager(overlapProvider, Options{})
	if err != nil {
		t.Fatalf("NewManager overlap: %v", err)
	}
	overlapHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := overlapManager.Register(srv); registerErr != nil {
			t.Fatalf("Register overlap: %v", registerErr)
		}
	})
	overlapHarness.initialize(nil)
	overlapHarness.didOpen(uri, 1, "tiny\n")
	if _, requestFailure := overlapHarness.client.request(lsp318.TextDocumentRename.Method(), renameParams(t, uri, "tidy")); requestFailure == nil ||
		requestFailure.Code != int(lsp318.ErrorCodesInternalError) {
		t.Fatalf("overlapping rename failure = %+v, want internal error", requestFailure)
	}
	if _, syntacticErr := validateSyntacticEdits(overlapping); !errors.Is(syntacticErr, document.ErrOverlappingEdits) {
		t.Fatalf("syntactic overlap error = %v, want ErrOverlappingEdits", syntacticErr)
	}
	inverted := []lsp318.TextEdit{{Range: lsp318.Range{
		Start: lsp318.Position{Line: 1, Character: 2},
		End:   lsp318.Position{Line: 0, Character: 1},
	}}}
	if _, syntacticErr := validateSyntacticEdits(inverted); !errors.Is(syntacticErr, document.ErrInvalidRange) {
		t.Fatalf("syntactic inverted error = %v, want ErrInvalidRange", syntacticErr)
	}

	badPrepare := &renamePrepareProvider{
		rename: func(context.Context, *document.Snapshot, lsp318.RenameParams) (protocol.Nullable[Result], error) {
			return protocol.NullOf[Result](), nil
		},
		prepare: func(context.Context, *document.Snapshot, lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error) {
			return protocol.Some(lsp318.NewPrepareRenameResultFromRange(lsp318.Range{
				Start: lsp318.Position{Line: 9, Character: 0},
				End:   lsp318.Position{Line: 9, Character: 1},
			})), nil
		},
	}
	badPrepareManager, err := NewManager(badPrepare, Options{})
	if err != nil {
		t.Fatalf("NewManager bad prepare: %v", err)
	}
	badPrepareHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := badPrepareManager.Register(srv); registerErr != nil {
			t.Fatalf("Register bad prepare: %v", registerErr)
		}
	})
	badPrepareHarness.initialize(nil)
	badPrepareHarness.didOpen(uri, 1, "tiny\n")
	if _, requestFailure := badPrepareHarness.client.request(lsp318.TextDocumentPrepareRename.Method(), prepareParams(t, uri)); requestFailure == nil ||
		requestFailure.Code != int(lsp318.ErrorCodesInternalError) {
		t.Fatalf("invalid prepare range failure = %+v, want internal error", requestFailure)
	}
}

func TestRenameNullAndRegistrationErrors(t *testing.T) {
	if _, err := NewManager(nil, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(nil) error = %v, want ErrInvalidProvider", err)
	}
	if _, err := NewManager(struct{}{}, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(non-provider) error = %v, want ErrInvalidProvider", err)
	}
	provider := &renameOnly{rename: func(context.Context, *document.Snapshot, lsp318.RenameParams) (protocol.Nullable[Result], error) {
		return protocol.NullOf[Result](), nil
	}}
	workDone := true
	manager, err := NewManager(provider, Options{WorkDoneProgress: &workDone})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if registerErr := manager.Register(nil); !errors.Is(registerErr, ErrInvalidServer) {
		t.Fatalf("Register(nil) error = %v, want ErrInvalidServer", registerErr)
	}
	const uri = "file:///workspace/main.tiny"
	harness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	initialized := harness.initialize(nil)
	options, ok := initialized.Capabilities.RenameProvider.Value.(lsp318.RenameOptions)
	if !ok || options.WorkDoneProgress == nil || !*options.WorkDoneProgress || options.PrepareProvider != nil {
		t.Fatalf("renameProvider = %#v, want workDoneProgress true and no prepareProvider", initialized.Capabilities.RenameProvider.Value)
	}
	harness.didOpen(uri, 1, "tiny\n")
	raw, failure := harness.client.request(lsp318.TextDocumentRename.Method(), renameParams(t, uri, "tidy"))
	if failure != nil || string(raw) != "null" {
		t.Fatalf("null rename result = %s, %+v, want null", raw, failure)
	}
	dupServer := newTestServer(t)
	if firstErr := manager.Register(dupServer); firstErr != nil {
		t.Fatalf("Register first: %v", firstErr)
	}
	duplicateErr := manager.Register(dupServer)
	registrationErr, isRegistrationErr := errors.AsType[*RegistrationError](duplicateErr)
	if !isRegistrationErr || registrationErr.Feature != Feature || registrationErr.Method != lsp318.TextDocumentRename.Method() ||
		!errors.Is(duplicateErr, server.ErrDuplicateMethod) {
		t.Fatalf("duplicate Register error = %#v, want RegistrationError for rename wrapping duplicate", duplicateErr)
	}
}
