package workspace_test

import (
	"errors"
	"strings"
	"testing"

	json "encoding/json/v2"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp317"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/workspace"
)

func sampleEdit(t *testing.T) workspace.Edit {
	t.Helper()
	builder := workspace.NewEditBuilder()
	if callErr := builder.AddAnnotation("rename", lsp318.ChangeAnnotation{
		Label:             "Rename symbol",
		NeedsConfirmation: new(true),
		Description:       new("Confirms the rename"),
	}); callErr != nil {
		t.Fatalf("AddAnnotation rename: %v", callErr)
	}
	if callErr := builder.AddAnnotation("unused", lsp318.ChangeAnnotation{Label: "Unused"}); callErr != nil {
		t.Fatalf("AddAnnotation unused: %v", callErr)
	}
	version := int32(1)
	if callErr := builder.AddAnnotatedTextEdit("file:///workspace/a%20b.tiny", &version, lsp318.AnnotatedTextEdit{
		Range:        lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 1}},
		NewText:      "x",
		AnnotationID: "rename",
	}); callErr != nil {
		t.Fatalf("AddAnnotatedTextEdit: %v", callErr)
	}
	if callErr := builder.AddCreateFile("file:///workspace/new.tiny", &lsp318.CreateFileOptions{
		Overwrite:      new(true),
		IgnoreIfExists: new(true),
	}, new("rename")); callErr != nil {
		t.Fatalf("AddCreateFile: %v", callErr)
	}
	if callErr := builder.AddRenameFile("file:///workspace/old.tiny", "file:///workspace/newer.tiny", &lsp318.RenameFileOptions{
		IgnoreIfExists: new(true),
	}, nil); callErr != nil {
		t.Fatalf("AddRenameFile: %v", callErr)
	}
	if callErr := builder.AddDeleteFile("file:///workspace/obsolete.tiny", &lsp318.DeleteFileOptions{
		Recursive:         new(true),
		IgnoreIfNotExists: new(true),
	}, nil); callErr != nil {
		t.Fatalf("AddDeleteFile: %v", callErr)
	}
	builder.SetMetadata(&lsp318.WorkspaceEditMetadata{IsRefactoring: new(true)})
	edit, err := builder.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return edit
}

func TestEditBuilderAccessorsAreImmutableCopies(t *testing.T) {
	edit := sampleEdit(t)
	if !edit.HasDocumentChanges() {
		t.Fatal("HasDocumentChanges() = false")
	}
	if len(edit.DocumentChanges()) != 4 {
		t.Fatalf("DocumentChanges len = %d, want 4", len(edit.DocumentChanges()))
	}
	annotations := edit.ChangeAnnotations()
	if len(annotations) != 2 {
		t.Fatalf("ChangeAnnotations = %+v", annotations)
	}
	delete(annotations, "rename")
	if _, ok := edit.ChangeAnnotations()["rename"]; !ok {
		t.Fatal("mutating ChangeAnnotations copy mutated edit")
	}
	metadata := edit.Metadata()
	if metadata == nil || metadata.IsRefactoring == nil || !*metadata.IsRefactoring {
		t.Fatalf("Metadata = %+v", metadata)
	}
	*metadata.IsRefactoring = false
	if !*edit.Metadata().IsRefactoring {
		t.Fatal("mutating Metadata copy mutated edit")
	}
	raw := edit.WorkspaceEdit()
	raw.ChangeAnnotations["rename"] = lsp318.ChangeAnnotation{Label: "changed"}
	if edit.ChangeAnnotations()["rename"].Label != "Rename symbol" {
		t.Fatal("mutating WorkspaceEdit copy mutated edit")
	}
}

func TestEditBuilderValidatesURIsKindsAndAnnotations(t *testing.T) {
	builder := workspace.NewEditBuilder()
	if callErr := builder.AddChanges("bad uri", lsp318.TextEdit{}); !errors.Is(callErr, workspace.ErrInvalidEdit) {
		t.Fatalf("AddChanges invalid URI error = %v, want ErrInvalidEdit", callErr)
	}
	if callErr := builder.AddAnnotation("", lsp318.ChangeAnnotation{Label: "bad"}); !errors.Is(callErr, workspace.ErrInvalidAnnotation) {
		t.Fatalf("AddAnnotation empty id error = %v, want ErrInvalidAnnotation", callErr)
	}
	if callErr := builder.AddCreateFile("file:///a", nil, nil); callErr != nil {
		t.Fatalf("AddCreateFile: %v", callErr)
	}
	badKind := lsp318.NewWorkspaceEditDocumentChangesFromCreateFile(lsp318.CreateFile{Kind: "other", URI: "file:///b"})
	if callErr := builder.AddDocumentChange(badKind); !errors.Is(callErr, workspace.ErrInvalidEdit) {
		t.Fatalf("AddDocumentChange bad kind error = %v, want ErrInvalidEdit", callErr)
	}
	if callErr := builder.AddAnnotatedTextEdit("file:///a", nil, lsp318.AnnotatedTextEdit{AnnotationID: "missing"}); callErr != nil {
		t.Fatalf("AddAnnotatedTextEdit: %v", callErr)
	}
	if _, callErr := builder.Build(); !errors.Is(callErr, workspace.ErrMissingAnnotation) {
		t.Fatalf("Build missing annotation error = %v, want ErrMissingAnnotation", callErr)
	}
}

func TestEditFromWorkspaceEditNormalizesAndValidates(t *testing.T) {
	raw := lsp318.WorkspaceEdit{
		Changes: map[string][]lsp318.TextEdit{
			"file:///workspace/%61.tiny": {{NewText: "a"}},
		},
		DocumentChanges: []lsp318.WorkspaceEditDocumentChanges{
			lsp318.NewWorkspaceEditDocumentChangesFromCreateFile(lsp318.CreateFile{Kind: "create", URI: "file:///workspace/%62.tiny"}),
		},
	}
	edit, err := workspace.EditFromWorkspaceEdit(raw)
	if err != nil {
		t.Fatalf("EditFromWorkspaceEdit: %v", err)
	}
	changes := edit.Changes()
	uri, _ := document.ParseURI("file:///workspace/a.tiny")
	if _, ok := changes[uri]; !ok {
		t.Fatalf("Changes keys = %+v, want normalized a.tiny", changes)
	}
	operations := edit.DocumentChanges()
	if len(operations) != 1 {
		t.Fatalf("DocumentChanges = %+v", operations)
	}
	created, ok := operations[0].Value.(lsp318.CreateFile)
	if !ok || created.URI != "file:///workspace/b.tiny" {
		t.Fatalf("create = %#v, want normalized URI", operations[0].Value)
	}

	missing := lsp318.WorkspaceEdit{
		DocumentChanges: []lsp318.WorkspaceEditDocumentChanges{
			lsp318.NewWorkspaceEditDocumentChangesFromTextDocumentEdit(lsp318.TextDocumentEdit{
				TextDocument: lsp318.OptionalVersionedTextDocumentIdentifier{URI: "file:///a", Version: protocol.NullOf[int32]()},
				Edits: []lsp318.TextDocumentEditEdits{
					lsp318.NewTextDocumentEditEditsFromAnnotatedTextEdit(lsp318.AnnotatedTextEdit{AnnotationID: "nope"}),
				},
			}),
		},
	}
	if _, callErr := workspace.EditFromWorkspaceEdit(missing); !errors.Is(callErr, workspace.ErrMissingAnnotation) {
		t.Fatalf("missing annotation error = %v, want ErrMissingAnnotation", callErr)
	}
}

func TestEditEncodesDeterministicallyAndValidatesProfiles(t *testing.T) {
	edit := sampleEdit(t)
	encoded, err := edit.Encode(protocol.Profile318, nil)
	if err != nil {
		t.Fatalf("Encode Profile318: %v", err)
	}
	var decoded lsp318.WorkspaceEdit
	if callErr := json.Unmarshal(encoded, &decoded, json.RejectUnknownMembers(true)); callErr != nil {
		t.Fatalf("Profile318 decode: %v\n%s", callErr, encoded)
	}
	if len(decoded.DocumentChanges) != 4 || len(decoded.ChangeAnnotations) != 2 {
		t.Fatalf("decoded = %+v", decoded)
	}
	again, err := edit.Encode(protocol.Profile318, nil)
	if err != nil {
		t.Fatalf("Encode again: %v", err)
	}
	if string(encoded) != string(again) {
		t.Fatalf("non-deterministic encoding:\n%s\n%s", encoded, again)
	}
	if strings.Index(string(encoded), `"rename"`) > strings.Index(string(encoded), `"unused"`) {
		t.Fatalf("change annotations are not map-sorted: %s", encoded)
	}

	encoded317, err := edit.Encode(protocol.Profile317, nil)
	if err != nil {
		t.Fatalf("Encode Profile317: %v", err)
	}
	var decoded317 lsp317.WorkspaceEdit
	if callErr := json.Unmarshal(encoded317, &decoded317, json.RejectUnknownMembers(true)); callErr != nil {
		t.Fatalf("Profile317 strict decode: %v\n%s", callErr, encoded317)
	}
	if len(decoded317.DocumentChanges) != 4 {
		t.Fatalf("Profile317 documentChanges = %+v", decoded317.DocumentChanges)
	}

	if _, callErr := edit.Encode(protocol.Profile("9.9"), nil); !errors.Is(callErr, protocol.ErrUnknownProfile) {
		t.Fatalf("invalid profile error = %v, want ErrUnknownProfile", callErr)
	}
}

func TestEditSnippetAndMetadataProfileGating(t *testing.T) {
	builder := workspace.NewEditBuilder()
	version := int32(2)
	if callErr := builder.AddSnippetTextEdit("file:///a.tiny", &version, lsp318.SnippetTextEdit{
		Range:   lsp318.Range{},
		Snippet: lsp318.StringValue{Kind: "snippet", Value: "hello $1"},
	}); callErr != nil {
		t.Fatalf("AddSnippetTextEdit: %v", callErr)
	}
	builder.SetMetadata(&lsp318.WorkspaceEditMetadata{IsRefactoring: new(true)})
	edit, err := builder.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	if encoded, callErr := edit.Encode(protocol.Profile318, nil); callErr != nil {
		t.Fatalf("Profile318 snippet encode: %v", callErr)
	} else if !strings.Contains(string(encoded), `"kind":"snippet"`) {
		t.Fatalf("Profile318 snippet missing: %s", encoded)
	}
	if _, callErr := edit.Encode(protocol.Profile317, nil); !isProfileError(callErr) {
		t.Fatalf("Profile317 snippet error = %v, want ProfileError", callErr)
	}
	if _, callErr := edit.Encode(protocol.ProfileCompatible, nil); !isProfileError(callErr) {
		t.Fatalf("Compatible without snippet cap error = %v, want ProfileError", callErr)
	}
	caps := &lsp318.ClientCapabilities{Workspace: &lsp318.WorkspaceClientCapabilities{
		WorkspaceEdit: &lsp318.WorkspaceEditClientCapabilities{SnippetEditSupport: new(true)},
	}}
	if _, callErr := edit.Encode(protocol.ProfileCompatible, caps); callErr != nil {
		t.Fatalf("Compatible with snippet cap: %v", callErr)
	}

	metadataCaps := &lsp318.ClientCapabilities{Workspace: &lsp318.WorkspaceClientCapabilities{
		WorkspaceEdit: &lsp318.WorkspaceEditClientCapabilities{MetadataSupport: new(true)},
	}}
	metadataEdit := sampleEdit(t)
	label := "Refactor"
	encoded317, err := metadataEdit.EncodeApplyParams(protocol.Profile317, nil, &label)
	if err != nil {
		t.Fatalf("Profile317 apply params: %v", err)
	}
	if strings.Contains(string(encoded317), `"metadata"`) {
		t.Fatalf("Profile317 leaked metadata: %s", encoded317)
	}
	var decoded317 lsp317.ApplyWorkspaceEditParams
	if callErr := json.Unmarshal(encoded317, &decoded317, json.RejectUnknownMembers(true)); callErr != nil {
		t.Fatalf("Profile317 apply params strict decode: %v", callErr)
	}
	without, err := metadataEdit.EncodeApplyParams(protocol.ProfileCompatible, nil, &label)
	if err != nil {
		t.Fatalf("Compatible apply params: %v", err)
	}
	if strings.Contains(string(without), `"metadata"`) {
		t.Fatalf("Compatible without metadata cap leaked metadata: %s", without)
	}
	with, err := metadataEdit.EncodeApplyParams(protocol.ProfileCompatible, metadataCaps, &label)
	if err != nil {
		t.Fatalf("Compatible apply params with cap: %v", err)
	}
	if !strings.Contains(string(with), `"metadata"`) {
		t.Fatalf("Compatible with metadata cap omitted metadata: %s", with)
	}
	encoded318, err := metadataEdit.EncodeApplyParams(protocol.Profile318, nil, &label)
	if err != nil {
		t.Fatalf("Profile318 apply params: %v", err)
	}
	if !strings.Contains(string(encoded318), `"metadata"`) {
		t.Fatalf("Profile318 omitted metadata: %s", encoded318)
	}
}

func isProfileError(err error) bool {
	var profileErr *protocol.ProfileError
	return errors.As(err, &profileErr)
}
