package workspace_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/workspace"
)

func openDocument(t *testing.T, state *workspace.State, uri string, version int32, text string) {
	t.Helper()
	err := state.DidOpen(lsp318.DidOpenTextDocumentParams{TextDocument: lsp318.TextDocumentItem{
		URI:        uri,
		LanguageID: "tiny",
		Version:    version,
		Text:       text,
	}})
	if err != nil {
		t.Fatalf("DidOpen(%s): %v", uri, err)
	}
}

func insertAt(line, character uint32, text string) lsp318.TextEdit {
	pos := lsp318.Position{Line: line, Character: character}
	return lsp318.TextEdit{Range: lsp318.Range{Start: pos, End: pos}, NewText: text}
}

func mustBuild(t *testing.T, builder *workspace.EditBuilder) workspace.Edit {
	t.Helper()
	edit, err := builder.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return edit
}

func TestApplyDocumentChangesOrderIgnoresChangesAndAdvancesOnce(t *testing.T) {
	state, err := workspace.NewState(workspace.StateOptions{})
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	const uri = "file:///workspace/x.tiny"
	openDocument(t, state, uri, 1, "x")

	builder := workspace.NewEditBuilder()
	if callErr := builder.AddChanges(uri, lsp318.TextEdit{
		Range:   lsp318.Range{End: lsp318.Position{Line: 0, Character: 1}},
		NewText: "IGNORED",
	}); callErr != nil {
		t.Fatalf("AddChanges: %v", callErr)
	}
	version := int32(1)
	if callErr := builder.AddTextDocumentEdit(uri, &version,
		lsp318.NewTextDocumentEditEditsFromTextEdit(insertAt(0, 1, "A")),
	); callErr != nil {
		t.Fatalf("AddTextDocumentEdit first: %v", callErr)
	}
	if callErr := builder.AddTextDocumentEdit(uri, nil,
		lsp318.NewTextDocumentEditEditsFromTextEdit(insertAt(0, 2, "B")),
	); callErr != nil {
		t.Fatalf("AddTextDocumentEdit second: %v", callErr)
	}
	result, err := workspace.ApplyEdit(state, mustBuild(t, builder))
	if err != nil {
		t.Fatalf("ApplyEdit: %v", err)
	}
	snapshot, ok := state.Snapshot(uri)
	if !ok {
		t.Fatal("document closed after edit")
	}
	if snapshot.Text() != "xAB" || snapshot.Version() != 2 {
		t.Fatalf("snapshot = version %d text %q, want version 2 text xAB", snapshot.Version(), snapshot.Text())
	}
	if len(result.Operations) != 2 {
		t.Fatalf("Operations = %+v, want two edits", result.Operations)
	}
	for i, operation := range result.Operations {
		if operation.Kind != workspace.OperationEdit || operation.URI != uri || operation.Version == nil || *operation.Version != 2 {
			t.Fatalf("Operations[%d] = %+v, want edit at version 2", i, operation)
		}
	}

	staleBuilder := workspace.NewEditBuilder()
	staleVersion := int32(1)
	if callErr := staleBuilder.AddTextDocumentEdit(uri, &staleVersion,
		lsp318.NewTextDocumentEditEditsFromTextEdit(insertAt(0, 0, "!")),
	); callErr != nil {
		t.Fatalf("AddTextDocumentEdit stale: %v", callErr)
	}
	_, err = workspace.ApplyEdit(state, mustBuild(t, staleBuilder))
	if !errors.Is(err, workspace.ErrVersionMismatch) {
		t.Fatalf("stale version error = %v, want ErrVersionMismatch", err)
	}
	var applyErr *workspace.ApplyError
	if !errors.As(err, &applyErr) || applyErr.Operation != 0 || !strings.Contains(err.Error(), "operation 0") {
		t.Fatalf("stale version error = %#v, want ApplyError operation 0", err)
	}
}

func TestApplyChangesURISortedDryRunAndClosedFile(t *testing.T) {
	state, err := workspace.NewState(workspace.StateOptions{
		Files: map[string]string{"file:///workspace/c.tiny": "ccc"},
		Loader: &fakeLoader{files: map[string]string{
			"file:///workspace/d.tiny": "ddd",
		}},
	})
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	openDocument(t, state, "file:///workspace/b.tiny", 1, "bbb")
	openDocument(t, state, "file:///workspace/a.tiny", 1, "aaa")

	builder := workspace.NewEditBuilder()
	for _, uri := range []string{
		"file:///workspace/b.tiny",
		"file:///workspace/a.tiny",
		"file:///workspace/c.tiny",
		"file:///workspace/d.tiny",
	} {
		if callErr := builder.AddChanges(uri, insertAt(0, 3, "!")); callErr != nil {
			t.Fatalf("AddChanges(%s): %v", uri, callErr)
		}
	}
	edit := mustBuild(t, builder)

	dry, err := workspace.DryRunEdit(state, edit)
	if err != nil {
		t.Fatalf("DryRunEdit: %v", err)
	}
	wantURIs := []string{
		"file:///workspace/a.tiny",
		"file:///workspace/b.tiny",
		"file:///workspace/c.tiny",
		"file:///workspace/d.tiny",
	}
	if len(dry.Operations) != len(wantURIs) {
		t.Fatalf("dry Operations = %+v", dry.Operations)
	}
	for i, uri := range wantURIs {
		if dry.Operations[i].URI != uri || dry.Operations[i].Kind != workspace.OperationEdit {
			t.Fatalf("dry Operations[%d] = %+v, want URI %s", i, dry.Operations[i], uri)
		}
	}
	if snapshot, _ := state.Snapshot("file:///workspace/a.tiny"); snapshot.Version() != 1 || snapshot.Text() != "aaa" {
		t.Fatalf("dry-run mutated open document: version %d text %q", snapshot.Version(), snapshot.Text())
	}
	if content, _ := state.File("file:///workspace/c.tiny"); content != "ccc" {
		t.Fatalf("dry-run mutated file: %q", content)
	}

	result, err := workspace.ApplyEdit(state, edit)
	if err != nil {
		t.Fatalf("ApplyEdit: %v", err)
	}
	for i, uri := range wantURIs {
		if result.Operations[i].URI != uri {
			t.Fatalf("Operations[%d] = %+v, want URI %s", i, result.Operations[i], uri)
		}
	}
	for _, uri := range []string{"file:///workspace/a.tiny", "file:///workspace/b.tiny"} {
		snapshot, _ := state.Snapshot(uri)
		if snapshot.Version() != 2 || !strings.HasSuffix(snapshot.Text(), "!") {
			t.Fatalf("%s snapshot = version %d text %q", uri, snapshot.Version(), snapshot.Text())
		}
	}
	if content, _ := state.File("file:///workspace/c.tiny"); content != "ccc!" {
		t.Fatalf("c.tiny = %q, want ccc!", content)
	}
	if content, _ := state.File("file:///workspace/d.tiny"); content != "ddd!" {
		t.Fatalf("d.tiny = %q, want ddd!", content)
	}
	if result.Operations[2].Version != nil || result.Operations[3].Version != nil {
		t.Fatalf("closed file operations reported versions: %+v", result.Operations)
	}
}

func TestApplyVersionRulesAndVersionOverflow(t *testing.T) {
	state, err := workspace.NewState(workspace.StateOptions{})
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	const uri = "file:///workspace/v.tiny"
	openDocument(t, state, uri, 3, "abc")

	closedBuilder := workspace.NewEditBuilder()
	closedVersion := int32(1)
	if callErr := closedBuilder.AddTextDocumentEdit("file:///workspace/closed.tiny", &closedVersion,
		lsp318.NewTextDocumentEditEditsFromTextEdit(insertAt(0, 0, "x")),
	); callErr != nil {
		t.Fatalf("AddTextDocumentEdit closed: %v", callErr)
	}
	_, err = workspace.ApplyEdit(state, mustBuild(t, closedBuilder))
	if !errors.Is(err, workspace.ErrDocumentNotOpen) {
		t.Fatalf("closed versioned edit error = %v, want ErrDocumentNotOpen", err)
	}

	const maxURI = "file:///workspace/max.tiny"
	openDocument(t, state, maxURI, math.MaxInt32, "z")
	maxBuilder := workspace.NewEditBuilder()
	if callErr := maxBuilder.AddTextDocumentEdit(maxURI, nil,
		lsp318.NewTextDocumentEditEditsFromTextEdit(insertAt(0, 1, "!")),
	); callErr != nil {
		t.Fatalf("AddTextDocumentEdit max: %v", callErr)
	}
	_, err = workspace.ApplyEdit(state, mustBuild(t, maxBuilder))
	if !errors.Is(err, workspace.ErrInvalidVersion) {
		t.Fatalf("max version error = %v, want ErrInvalidVersion", err)
	}
	if snapshot, _ := state.Snapshot(maxURI); snapshot.Version() != math.MaxInt32 || snapshot.Text() != "z" {
		t.Fatalf("max version edit was not rolled back: version %d text %q", snapshot.Version(), snapshot.Text())
	}
}

func TestApplyCreateFileFlagsAndAnnotations(t *testing.T) {
	state, err := workspace.NewState(workspace.StateOptions{})
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	const uri = "file:///workspace/created.tiny"
	if callErr := state.SetFile(uri, "old"); callErr != nil {
		t.Fatalf("SetFile: %v", callErr)
	}

	conflictBuilder := workspace.NewEditBuilder()
	if callErr := conflictBuilder.AddCreateFile(uri, nil, nil); callErr != nil {
		t.Fatalf("AddCreateFile conflict: %v", callErr)
	}
	_, err = workspace.ApplyEdit(state, mustBuild(t, conflictBuilder))
	if !errors.Is(err, workspace.ErrFileExists) {
		t.Fatalf("create conflict error = %v, want ErrFileExists", err)
	}
	if content, _ := state.File(uri); content != "old" {
		t.Fatalf("conflict changed file to %q", content)
	}

	ignoreBuilder := workspace.NewEditBuilder()
	if callErr := ignoreBuilder.AddCreateFile(uri, &lsp318.CreateFileOptions{IgnoreIfExists: new(true)}, nil); callErr != nil {
		t.Fatalf("AddCreateFile ignore: %v", callErr)
	}
	ignored, err := workspace.ApplyEdit(state, mustBuild(t, ignoreBuilder))
	if err != nil {
		t.Fatalf("Apply ignore create: %v", err)
	}
	if len(ignored.Operations) != 1 || !ignored.Operations[0].Skipped {
		t.Fatalf("ignored Operations = %+v, want skipped", ignored.Operations)
	}
	if content, _ := state.File(uri); content != "old" {
		t.Fatalf("ignored create changed file to %q", content)
	}

	overwriteBuilder := workspace.NewEditBuilder()
	if callErr := overwriteBuilder.AddAnnotation("confirm", lsp318.ChangeAnnotation{Label: "Create", NeedsConfirmation: new(true)}); callErr != nil {
		t.Fatalf("AddAnnotation confirm: %v", callErr)
	}
	if callErr := overwriteBuilder.AddAnnotation("unused", lsp318.ChangeAnnotation{Label: "Unused"}); callErr != nil {
		t.Fatalf("AddAnnotation unused: %v", callErr)
	}
	if callErr := overwriteBuilder.AddCreateFile(uri, &lsp318.CreateFileOptions{
		Overwrite:      new(true),
		IgnoreIfExists: new(true),
	}, new("confirm")); callErr != nil {
		t.Fatalf("AddCreateFile overwrite: %v", callErr)
	}
	result, err := workspace.ApplyEdit(state, mustBuild(t, overwriteBuilder))
	if err != nil {
		t.Fatalf("Apply overwrite create: %v", err)
	}
	if content, _ := state.File(uri); content != "" {
		t.Fatalf("overwrite create content = %q, want empty", content)
	}
	if !result.RequiresConfirmation || len(result.Annotations) != 1 || result.Annotations[0].ID != "confirm" {
		t.Fatalf("result annotations = %+v confirmation %v", result.Annotations, result.RequiresConfirmation)
	}
}

func TestApplyRenameFolderOpenDocumentAndDelete(t *testing.T) {
	state, err := workspace.NewState(workspace.StateOptions{
		Files: map[string]string{
			"file:///workspace/src/a.tiny":     "A",
			"file:///workspace/src/sub/b.tiny": "B",
			"file:///workspace/dst/old.tiny":   "OLD",
		},
	})
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	openDocument(t, state, "file:///workspace/src/open.tiny", 4, "open")

	ignoreBuilder := workspace.NewEditBuilder()
	if callErr := ignoreBuilder.AddRenameFile("file:///workspace/src", "file:///workspace/dst", &lsp318.RenameFileOptions{
		IgnoreIfExists: new(true),
	}, nil); callErr != nil {
		t.Fatalf("AddRenameFile ignore: %v", callErr)
	}
	ignored, err := workspace.ApplyEdit(state, mustBuild(t, ignoreBuilder))
	if err != nil {
		t.Fatalf("Apply rename ignore: %v", err)
	}
	if len(ignored.Operations) != 1 || !ignored.Operations[0].Skipped {
		t.Fatalf("ignored rename = %+v", ignored.Operations)
	}
	if content, _ := state.File("file:///workspace/src/a.tiny"); content != "A" {
		t.Fatalf("ignored rename moved source: %q", content)
	}

	overwriteBuilder := workspace.NewEditBuilder()
	if callErr := overwriteBuilder.AddRenameFile("file:///workspace/src", "file:///workspace/dst", &lsp318.RenameFileOptions{
		Overwrite: new(true),
	}, nil); callErr != nil {
		t.Fatalf("AddRenameFile overwrite: %v", callErr)
	}
	renamed, err := workspace.ApplyEdit(state, mustBuild(t, overwriteBuilder))
	if err != nil {
		t.Fatalf("Apply rename overwrite: %v", err)
	}
	if len(renamed.Operations) != 1 || renamed.Operations[0].OldURI != "file:///workspace/src" || renamed.Operations[0].NewURI != "file:///workspace/dst" {
		t.Fatalf("rename Operations = %+v", renamed.Operations)
	}
	if _, ok := state.File("file:///workspace/dst/old.tiny"); ok {
		t.Fatal("overwrite rename left old target file")
	}
	if content, _ := state.File("file:///workspace/dst/a.tiny"); content != "A" {
		t.Fatalf("dst/a.tiny = %q", content)
	}
	if content, _ := state.File("file:///workspace/dst/sub/b.tiny"); content != "B" {
		t.Fatalf("dst/sub/b.tiny = %q", content)
	}
	if _, ok := state.File("file:///workspace/src/a.tiny"); ok {
		t.Fatal("rename left source file")
	}
	open, ok := state.Snapshot("file:///workspace/dst/open.tiny")
	if !ok || open.Version() != 4 || open.Text() != "open" || open.URI().String() != "file:///workspace/dst/open.tiny" {
		t.Fatalf("moved open snapshot = %+v, ok %v", open, ok)
	}
	if _, ok := state.Snapshot("file:///workspace/src/open.tiny"); ok {
		t.Fatal("rename left open document at old URI")
	}

	nonRecursive := workspace.NewEditBuilder()
	if callErr := nonRecursive.AddDeleteFile("file:///workspace/dst", nil, nil); callErr != nil {
		t.Fatalf("AddDeleteFile non-recursive: %v", callErr)
	}
	if _, callErr := workspace.ApplyEdit(state, mustBuild(t, nonRecursive)); !errors.Is(callErr, workspace.ErrDirectoryNotEmpty) {
		t.Fatalf("non-recursive delete error = %v, want ErrDirectoryNotEmpty", callErr)
	}
	if content, _ := state.File("file:///workspace/dst/a.tiny"); content != "A" {
		t.Fatalf("failed delete changed file: %q", content)
	}

	recursive := workspace.NewEditBuilder()
	if callErr := recursive.AddDeleteFile("file:///workspace/dst", &lsp318.DeleteFileOptions{Recursive: new(true)}, nil); callErr != nil {
		t.Fatalf("AddDeleteFile recursive: %v", callErr)
	}
	deleted, err := workspace.ApplyEdit(state, mustBuild(t, recursive))
	if err != nil {
		t.Fatalf("Apply recursive delete: %v", err)
	}
	if len(deleted.Operations) != 1 || deleted.Operations[0].Kind != workspace.OperationDelete {
		t.Fatalf("delete Operations = %+v", deleted.Operations)
	}
	if _, ok := state.File("file:///workspace/dst/a.tiny"); ok {
		t.Fatal("recursive delete left nested file")
	}
	if _, ok := state.Snapshot("file:///workspace/dst/open.tiny"); ok {
		t.Fatal("recursive delete left open document")
	}

	ignoreMissing := workspace.NewEditBuilder()
	if callErr := ignoreMissing.AddDeleteFile("file:///workspace/missing", &lsp318.DeleteFileOptions{IgnoreIfNotExists: new(true)}, nil); callErr != nil {
		t.Fatalf("AddDeleteFile missing: %v", callErr)
	}
	missingResult, err := workspace.ApplyEdit(state, mustBuild(t, ignoreMissing))
	if err != nil {
		t.Fatalf("Apply ignored delete: %v", err)
	}
	if len(missingResult.Operations) != 1 || !missingResult.Operations[0].Skipped {
		t.Fatalf("ignored delete = %+v", missingResult.Operations)
	}
	failMissing := workspace.NewEditBuilder()
	if callErr := failMissing.AddDeleteFile("file:///workspace/missing", nil, nil); callErr != nil {
		t.Fatalf("AddDeleteFile missing no ignore: %v", callErr)
	}
	if _, callErr := workspace.ApplyEdit(state, mustBuild(t, failMissing)); !errors.Is(callErr, workspace.ErrFileNotFound) {
		t.Fatalf("missing delete error = %v, want ErrFileNotFound", callErr)
	}
}

func TestApplyEditRollsBackCompletelyOnFailure(t *testing.T) {
	state, err := workspace.NewState(workspace.StateOptions{
		Files: map[string]string{"file:///workspace/b.tiny": "orig"},
	})
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	const uri = "file:///workspace/a.tiny"
	openDocument(t, state, uri, 1, "abc")

	builder := workspace.NewEditBuilder()
	version := int32(1)
	if callErr := builder.AddTextDocumentEdit(uri, &version,
		lsp318.NewTextDocumentEditEditsFromTextEdit(insertAt(0, 3, "d")),
	); callErr != nil {
		t.Fatalf("AddTextDocumentEdit: %v", callErr)
	}
	if callErr := builder.AddCreateFile("file:///workspace/new.tiny", nil, nil); callErr != nil {
		t.Fatalf("AddCreateFile: %v", callErr)
	}
	if callErr := builder.AddDeleteFile("file:///workspace/missing.tiny", nil, nil); callErr != nil {
		t.Fatalf("AddDeleteFile: %v", callErr)
	}
	_, err = workspace.ApplyEdit(state, mustBuild(t, builder))
	if !errors.Is(err, workspace.ErrFileNotFound) {
		t.Fatalf("Apply error = %v, want ErrFileNotFound", err)
	}
	var applyErr *workspace.ApplyError
	if !errors.As(err, &applyErr) || applyErr.Operation != 2 || !strings.Contains(err.Error(), "operation 2") {
		t.Fatalf("Apply error = %#v, want ApplyError naming operation 2", err)
	}
	snapshot, _ := state.Snapshot(uri)
	if snapshot.Version() != 1 || snapshot.Text() != "abc" {
		t.Fatalf("open document changed after rollback: version %d text %q", snapshot.Version(), snapshot.Text())
	}
	if content, _ := state.File("file:///workspace/b.tiny"); content != "orig" {
		t.Fatalf("file changed after rollback: %q", content)
	}
	if _, ok := state.File("file:///workspace/new.tiny"); ok {
		t.Fatal("created file survived rollback")
	}
}

func TestApplyChangesFailureReportsSortedOperationIndexAndRollsBack(t *testing.T) {
	state, err := workspace.NewState(workspace.StateOptions{})
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	openDocument(t, state, "file:///workspace/a.tiny", 1, "a")
	openDocument(t, state, "file:///workspace/b.tiny", 1, "b")
	builder := workspace.NewEditBuilder()
	if callErr := builder.AddChanges("file:///workspace/a.tiny", insertAt(0, 1, "!")); callErr != nil {
		t.Fatalf("AddChanges a: %v", callErr)
	}
	if callErr := builder.AddChanges("file:///workspace/b.tiny", lsp318.TextEdit{
		Range:   lsp318.Range{Start: lsp318.Position{Line: 99}, End: lsp318.Position{Line: 99}},
		NewText: "?",
	}); callErr != nil {
		t.Fatalf("AddChanges b: %v", callErr)
	}
	_, err = workspace.ApplyEdit(state, mustBuild(t, builder))
	if !errors.Is(err, document.ErrInvalidEdit) {
		t.Fatalf("changes error = %v, want document.ErrInvalidEdit", err)
	}
	var applyErr *workspace.ApplyError
	if !errors.As(err, &applyErr) || applyErr.Operation != 1 || applyErr.URI != "file:///workspace/b.tiny" {
		t.Fatalf("changes error = %#v, want operation 1 for b.tiny", err)
	}
	if snapshot, _ := state.Snapshot("file:///workspace/a.tiny"); snapshot.Version() != 1 || snapshot.Text() != "a" {
		t.Fatalf("a.tiny changed on failed changes apply: version %d text %q", snapshot.Version(), snapshot.Text())
	}
}

func TestApplySnippetIsRejectedAndRollsBack(t *testing.T) {
	state, err := workspace.NewState(workspace.StateOptions{})
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	const uri = "file:///workspace/s.tiny"
	openDocument(t, state, uri, 1, "abc")
	builder := workspace.NewEditBuilder()
	if callErr := builder.AddSnippetTextEdit(uri, nil, lsp318.SnippetTextEdit{
		Range:   lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 1}},
		Snippet: lsp318.StringValue{Kind: "snippet", Value: "z"},
	}); callErr != nil {
		t.Fatalf("AddSnippetTextEdit: %v", callErr)
	}
	_, err = workspace.ApplyEdit(state, mustBuild(t, builder))
	if !errors.Is(err, document.ErrUnsupportedSnippet) {
		t.Fatalf("snippet apply error = %v, want ErrUnsupportedSnippet", err)
	}
	var applyErr *workspace.ApplyError
	if !errors.As(err, &applyErr) || applyErr.Operation != 0 {
		t.Fatalf("snippet apply error = %#v", err)
	}
	if snapshot, _ := state.Snapshot(uri); snapshot.Version() != 1 || snapshot.Text() != "abc" {
		t.Fatalf("snippet edit changed document: version %d text %q", snapshot.Version(), snapshot.Text())
	}
}

type fakeLoader struct {
	files map[string]string
}

func (l *fakeLoader) Load(_ context.Context, uri string) ([]byte, error) {
	content, ok := l.files[uri]
	if !ok {
		return nil, &workspace.FileError{Cause: workspace.ErrFileNotFound, URI: uri, Operation: "load"}
	}
	return []byte(content), nil
}

func TestStateReadOpenFileLoaderPrecedenceAndNilState(t *testing.T) {
	state, err := workspace.NewState(workspace.StateOptions{
		Files:    map[string]string{"file:///workspace/mem.tiny": "memory"},
		Loader:   &fakeLoader{files: map[string]string{"file:///workspace/disk.tiny": "disk"}},
		Encoding: lsp318.PositionEncodingKindUTF32,
	})
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	openDocument(t, state, "file:///workspace/open.tiny", 5, "open")
	cases := []struct {
		uri     string
		text    string
		version int32
	}{
		{"file:///workspace/open.tiny", "open", 5},
		{"file:///workspace/mem.tiny", "memory", 0},
		{"file:///workspace/disk.tiny", "disk", 0},
	}
	for _, tc := range cases {
		snapshot, readErr := state.Read(context.Background(), tc.uri)
		if readErr != nil {
			t.Fatalf("Read(%s): %v", tc.uri, readErr)
		}
		if snapshot.Text() != tc.text || snapshot.Version() != tc.version || snapshot.Encoding() != lsp318.PositionEncodingKindUTF32 {
			t.Fatalf("Read(%s) = version %d text %q encoding %q", tc.uri, snapshot.Version(), snapshot.Text(), snapshot.Encoding())
		}
	}
	_, err = state.Read(context.Background(), "file:///workspace/missing.tiny")
	if !errors.Is(err, workspace.ErrFileNotFound) {
		t.Fatalf("missing Read error = %v, want ErrFileNotFound", err)
	}
	var fileErr *workspace.FileError
	if !errors.As(err, &fileErr) || fileErr.URI != "file:///workspace/missing.tiny" {
		t.Fatalf("missing Read error = %#v, want FileError with URI", err)
	}
	if _, callErr := workspace.ApplyEdit(nil, workspace.EmptyEdit()); !errors.Is(callErr, workspace.ErrNilState) {
		t.Fatalf("nil state ApplyEdit error = %v, want ErrNilState", callErr)
	}
	if _, callErr := workspace.DryRunEdit(nil, workspace.EmptyEdit()); !errors.Is(callErr, workspace.ErrNilState) {
		t.Fatalf("nil state DryRunEdit error = %v, want ErrNilState", callErr)
	}
	if _, callErr := workspace.NewState(workspace.StateOptions{Encoding: "utf-7"}); !errors.Is(callErr, document.ErrInvalidEncoding) {
		t.Fatalf("invalid state encoding error = %v, want ErrInvalidEncoding", callErr)
	}
}
