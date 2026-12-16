package tiny

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "testdata", "workspace", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(content)
}

func testSnapshot(t *testing.T, uri, text string) *document.Snapshot {
	t.Helper()
	parsed, err := document.ParseURI(uri)
	if err != nil {
		t.Fatalf("ParseURI(%q): %v", uri, err)
	}
	snapshot, err := document.NewSnapshot(parsed, 1, text, lsp318.PositionEncodingKindUTF16)
	if err != nil {
		t.Fatalf("NewSnapshot: %v", err)
	}
	return snapshot
}

func pos(line, character uint32) lsp318.Position {
	return lsp318.Position{Line: line, Character: character}
}

func testRange(startLine, startChar, endLine, endChar uint32) lsp318.Range {
	return lsp318.Range{Start: pos(startLine, startChar), End: pos(endLine, endChar)}
}

func diagnosticMessage(diagnostic lsp318.Diagnostic) string {
	value, ok := diagnostic.Message.Value.(string)
	if !ok {
		return ""
	}
	return value
}

func diagnosticCode(diagnostic lsp318.Diagnostic) string {
	value, ok := diagnostic.Code.Value.(string)
	if !ok {
		return ""
	}
	return value
}

func TestDiagnosticsGolden(t *testing.T) {
	mainText := readFixture(t, "main.tiny")
	libText := readFixture(t, "lib.tiny")
	brokenText := readFixture(t, "broken.tiny")
	mainSnapshot := testSnapshot(t, "file:///workspace/main.tiny", mainText)
	libSnapshot := testSnapshot(t, "file:///workspace/lib.tiny", libText)
	brokenSnapshot := testSnapshot(t, "file:///workspace/broken.tiny", brokenText)

	if items := Diagnostics(mainSnapshot); len(items) != 0 {
		t.Fatalf("main diagnostics = %#v, want none", items)
	}
	if items := Diagnostics(libSnapshot); len(items) != 0 {
		t.Fatalf("lib diagnostics = %#v, want none", items)
	}

	items := Diagnostics(brokenSnapshot)
	if len(items) != 2 {
		t.Fatalf("broken diagnostics = %#v, want 2", items)
	}
	duplicate := items[0]
	if duplicate.Range != testRange(2, 4, 2, 12) {
		t.Fatalf("duplicate range = %#v, want 2:4-2:12", duplicate.Range)
	}
	if duplicate.Severity == nil || *duplicate.Severity != lsp318.DiagnosticSeverityWarning {
		t.Fatalf("duplicate severity = %v, want warning", duplicate.Severity)
	}
	if diagnosticCode(duplicate) != "TINY002" {
		t.Fatalf("duplicate code = %q, want TINY002", diagnosticCode(duplicate))
	}
	if diagnosticMessage(duplicate) != `duplicate declaration "greeting"` {
		t.Fatalf("duplicate message = %q", diagnosticMessage(duplicate))
	}
	if duplicate.Source == nil || *duplicate.Source != "tiny" {
		t.Fatalf("duplicate source = %v, want tiny", duplicate.Source)
	}

	undefined := items[1]
	if undefined.Range != testRange(3, 14, 3, 21) {
		t.Fatalf("undefined range = %#v, want 3:14-3:21", undefined.Range)
	}
	if undefined.Severity == nil || *undefined.Severity != lsp318.DiagnosticSeverityError {
		t.Fatalf("undefined severity = %v, want error", undefined.Severity)
	}
	if diagnosticCode(undefined) != "TINY001" {
		t.Fatalf("undefined code = %q, want TINY001", diagnosticCode(undefined))
	}
	if diagnosticMessage(undefined) != `undefined name "missing"` {
		t.Fatalf("undefined message = %q", diagnosticMessage(undefined))
	}
}

func TestCompletionAndResolveGolden(t *testing.T) {
	snapshot := testSnapshot(t, "file:///workspace/main.tiny", readFixture(t, "main.tiny"))
	items := Completion(snapshot, pos(2, 16))
	if len(items) != 3 {
		t.Fatalf("completion items = %#v, want 3", items)
	}
	want := []struct {
		label  string
		detail string
		kind   lsp318.CompletionItemKind
	}{
		{label: "greeting", detail: `Tiny binding: let greeting = "hello"`, kind: lsp318.CompletionItemKindVariable},
		{label: "audience", detail: "Tiny binding: let audience = greeting", kind: lsp318.CompletionItemKindVariable},
		{label: "let", detail: "Tiny declaration keyword", kind: lsp318.CompletionItemKindKeyword},
	}
	for index, expected := range want {
		item := items[index]
		if item.Label != expected.label {
			t.Fatalf("item[%d].Label = %q, want %q", index, item.Label, expected.label)
		}
		if item.Detail == nil || *item.Detail != expected.detail {
			t.Fatalf("item[%d].Detail = %v, want %q", index, item.Detail, expected.detail)
		}
		if item.Kind == nil || *item.Kind != expected.kind {
			t.Fatalf("item[%d].Kind = %v, want %v", index, item.Kind, expected.kind)
		}
	}

	resolved := Resolve(items[0])
	documentation, ok := resolved.Documentation.Value.(string)
	if !ok || documentation != `Tiny binding "greeting".` {
		t.Fatalf("resolved greeting documentation = %#v", resolved.Documentation.Value)
	}
	resolvedKeyword := Resolve(items[2])
	keywordDocumentation, ok := resolvedKeyword.Documentation.Value.(string)
	if !ok || keywordDocumentation != "Declare a Tiny binding: let name = value." {
		t.Fatalf("resolved let documentation = %#v", resolvedKeyword.Documentation.Value)
	}
	existing := items[0]
	existing.Documentation = lsp318.NewCompletionItemDocumentationFromString("keep this")
	if kept := Resolve(existing); kept.Documentation.Value != "keep this" {
		t.Fatalf("Resolve overwrote existing documentation: %#v", kept.Documentation.Value)
	}
}

func TestHoverGolden(t *testing.T) {
	snapshot := testSnapshot(t, "file:///workspace/main.tiny", readFixture(t, "main.tiny"))
	wantValue := "**greeting**\n\nTiny binding `let greeting = \"hello\"`."

	onDeclaration, ok := Hover(snapshot, pos(1, 6))
	if !ok {
		t.Fatal("Hover on declaration returned false")
	}
	markup, ok := onDeclaration.Contents.Value.(lsp318.MarkupContent)
	if !ok {
		t.Fatalf("hover contents = %T, want MarkupContent", onDeclaration.Contents.Value)
	}
	if markup.Kind != lsp318.MarkupKindMarkdown || markup.Value != wantValue {
		t.Fatalf("declaration hover markup = %#v, want %q", markup, wantValue)
	}
	if onDeclaration.Range == nil || *onDeclaration.Range != testRange(1, 4, 1, 12) {
		t.Fatalf("declaration hover range = %#v, want 1:4-1:12", onDeclaration.Range)
	}

	onReference, ok := Hover(snapshot, pos(2, 16))
	if !ok {
		t.Fatal("Hover on reference returned false")
	}
	if onReference.Range == nil || *onReference.Range != testRange(2, 15, 2, 23) {
		t.Fatalf("reference hover range = %#v, want 2:15-2:23", onReference.Range)
	}
	referenceMarkup, ok := onReference.Contents.Value.(lsp318.MarkupContent)
	if !ok || referenceMarkup.Value != wantValue {
		t.Fatalf("reference hover markup = %#v, want %q", onReference.Contents.Value, wantValue)
	}

	if _, ok := Hover(snapshot, pos(1, 0)); ok {
		t.Fatal("Hover on let keyword returned true")
	}
}

func TestNavigationGolden(t *testing.T) {
	snapshot := testSnapshot(t, "file:///workspace/main.tiny", readFixture(t, "main.tiny"))
	declarationRange := testRange(1, 4, 1, 12)
	referenceRange := testRange(2, 15, 2, 23)

	definition := Definition(snapshot, pos(2, 16))
	if len(definition) != 1 {
		t.Fatalf("definition = %#v, want 1 location", definition)
	}
	if definition[0].URI != "file:///workspace/main.tiny" || definition[0].Range != declarationRange {
		t.Fatalf("definition[0] = %#v, want main.tiny %#v", definition[0], declarationRange)
	}
	if fromDeclaration := Definition(snapshot, pos(1, 5)); len(fromDeclaration) != 1 || fromDeclaration[0].Range != declarationRange {
		t.Fatalf("definition from declaration = %#v", fromDeclaration)
	}
	if fromKeyword := Definition(snapshot, pos(1, 0)); fromKeyword != nil {
		t.Fatalf("definition from keyword = %#v, want nil", fromKeyword)
	}

	withDeclaration := References(snapshot, pos(2, 16), true)
	if len(withDeclaration) != 2 {
		t.Fatalf("references including declaration = %#v, want 2", withDeclaration)
	}
	if withDeclaration[0].Range != declarationRange || withDeclaration[1].Range != referenceRange {
		t.Fatalf("references including declaration = %#v", withDeclaration)
	}
	withoutDeclaration := References(snapshot, pos(1, 5), false)
	if len(withoutDeclaration) != 1 || withoutDeclaration[0].Range != referenceRange {
		t.Fatalf("references excluding declaration = %#v, want only %#v", withoutDeclaration, referenceRange)
	}
}

func TestSymbolsGolden(t *testing.T) {
	mainText := readFixture(t, "main.tiny")
	libText := readFixture(t, "lib.tiny")
	mainSnapshot := testSnapshot(t, "file:///workspace/main.tiny", mainText)
	libSnapshot := testSnapshot(t, "file:///workspace/lib.tiny", libText)

	documentSymbols := DocumentSymbols(mainSnapshot)
	if len(documentSymbols) != 2 {
		t.Fatalf("document symbols = %#v, want 2", documentSymbols)
	}
	first := documentSymbols[0]
	if first.Name != "greeting" || first.Kind != lsp318.SymbolKindVariable {
		t.Fatalf("documentSymbols[0] = %#v", first)
	}
	if first.Detail == nil || *first.Detail != `let greeting = "hello"` {
		t.Fatalf("documentSymbols[0].Detail = %v", first.Detail)
	}
	if first.Range != testRange(1, 0, 1, 22) || first.SelectionRange != testRange(1, 4, 1, 12) {
		t.Fatalf("documentSymbols[0] ranges = %#v / %#v", first.Range, first.SelectionRange)
	}
	second := documentSymbols[1]
	if second.Name != "audience" || second.Range != testRange(2, 0, 2, 23) || second.SelectionRange != testRange(2, 4, 2, 12) {
		t.Fatalf("documentSymbols[1] = %#v", second)
	}

	workspaceSymbols := WorkspaceSymbols([]*document.Snapshot{mainSnapshot, libSnapshot}, "")
	if len(workspaceSymbols) != 4 {
		t.Fatalf("workspace symbols = %#v, want 4", workspaceSymbols)
	}
	wantOrder := []string{"prefix", "message", "greeting", "audience"}
	for index, name := range wantOrder {
		if workspaceSymbols[index].Name != name {
			t.Fatalf("workspaceSymbols[%d].Name = %q, want %q", index, workspaceSymbols[index].Name, name)
		}
		if workspaceSymbols[index].Kind != lsp318.SymbolKindVariable {
			t.Fatalf("workspaceSymbols[%d].Kind = %v", index, workspaceSymbols[index].Kind)
		}
	}
	if workspaceSymbols[0].Location.URI != "file:///workspace/lib.tiny" ||
		workspaceSymbols[0].Location.Range != testRange(1, 0, 1, 19) {
		t.Fatalf("prefix workspace symbol location = %#v", workspaceSymbols[0].Location)
	}
	if workspaceSymbols[2].Location.URI != "file:///workspace/main.tiny" ||
		workspaceSymbols[2].Location.Range != testRange(1, 0, 1, 22) {
		t.Fatalf("greeting workspace symbol location = %#v", workspaceSymbols[2].Location)
	}

	filtered := WorkspaceSymbols([]*document.Snapshot{mainSnapshot, libSnapshot}, "AGE")
	if len(filtered) != 1 || filtered[0].Name != "message" {
		t.Fatalf("filtered workspace symbols = %#v, want message", filtered)
	}
	empty := WorkspaceSymbols([]*document.Snapshot{mainSnapshot, libSnapshot}, "zzz")
	if empty == nil || len(empty) != 0 {
		t.Fatalf("non-matching workspace symbols = %#v, want empty non-nil slice", empty)
	}
}

func TestFormattingGolden(t *testing.T) {
	snapshot := testSnapshot(t, "file:///workspace/messy.tiny", "#  comment  \nlet   greeting=\"hello\"   \n\nlet audience=greeting\n")
	edits := Format(snapshot)
	if len(edits) != 1 {
		t.Fatalf("format edits = %#v, want 1", edits)
	}
	formatted, err := document.ApplyTextEdits(snapshot, edits)
	if err != nil {
		t.Fatalf("ApplyTextEdits: %v", err)
	}
	want := "#  comment\nlet greeting = \"hello\"\n\nlet audience = greeting\n"
	if formatted != want {
		t.Fatalf("formatted = %q, want %q", formatted, want)
	}
	if again := Format(testSnapshot(t, "file:///workspace/messy.tiny", formatted)); len(again) != 0 {
		t.Fatalf("format is not idempotent: %#v", again)
	}

	noNewline := testSnapshot(t, "file:///workspace/compact.tiny", `let  x="a"`)
	compactEdits := Format(noNewline)
	compactFormatted, err := document.ApplyTextEdits(noNewline, compactEdits)
	if err != nil {
		t.Fatalf("ApplyTextEdits(compact): %v", err)
	}
	if compactFormatted != "let x = \"a\"\n" {
		t.Fatalf("compact formatted = %q", compactFormatted)
	}

	canonical := testSnapshot(t, "file:///workspace/main.tiny", readFixture(t, "main.tiny"))
	if edits := Format(canonical); len(edits) != 0 {
		t.Fatalf("canonical format edits = %#v, want none", edits)
	}
	if edits := Format(testSnapshot(t, "file:///workspace/empty.tiny", "")); len(edits) != 0 {
		t.Fatalf("empty format edits = %#v, want none", edits)
	}
}

func TestRenameGolden(t *testing.T) {
	text := readFixture(t, "main.tiny")
	snapshot := testSnapshot(t, "file:///workspace/main.tiny", text)
	tokenRange := testRange(1, 4, 1, 12)
	referenceRange := testRange(2, 15, 2, 23)

	prepared, ok := PrepareRename(snapshot, pos(2, 16))
	if !ok {
		t.Fatal("PrepareRename returned false")
	}
	preparedRange, ok := prepared.Value.(lsp318.Range)
	if !ok || preparedRange != referenceRange {
		t.Fatalf("prepare rename result = %#v, want %#v", prepared.Value, referenceRange)
	}
	if _, keywordOK := PrepareRename(snapshot, pos(1, 0)); keywordOK {
		t.Fatal("PrepareRename on keyword returned true")
	}

	changes, ok, err := Rename(snapshot, pos(1, 6), "salutation")
	if err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if !ok {
		t.Fatal("Rename returned ok=false")
	}
	edits := changes["file:///workspace/main.tiny"]
	if len(edits) != 2 {
		t.Fatalf("rename edits = %#v, want 2", edits)
	}
	wantEdits := []lsp318.TextEdit{
		{Range: tokenRange, NewText: "salutation"},
		{Range: referenceRange, NewText: "salutation"},
	}
	for index, wantEdit := range wantEdits {
		if edits[index] != wantEdit {
			t.Fatalf("rename edit[%d] = %#v, want %#v", index, edits[index], wantEdit)
		}
	}
	renamed, err := document.ApplyTextEdits(snapshot, edits)
	if err != nil {
		t.Fatalf("ApplyTextEdits(rename): %v", err)
	}
	wantText := "# Tiny fixture workspace for tiny-lsp.\nlet salutation = \"hello\"\nlet audience = salutation\n"
	if renamed != wantText {
		t.Fatalf("renamed text = %q, want %q", renamed, wantText)
	}

	for _, invalid := range []string{"1bad", "two words", "", "let"} {
		if _, _, renameErr := Rename(snapshot, pos(1, 6), invalid); !errors.Is(renameErr, ErrInvalidName) {
			t.Fatalf("Rename(%q) error = %v, want ErrInvalidName", invalid, renameErr)
		}
	}
	if _, ok, err := Rename(snapshot, pos(1, 0), "salutation"); err != nil || ok {
		t.Fatalf("Rename on keyword = ok %v err %v, want false nil", ok, err)
	}
}

func TestCodeActionQuickFixGolden(t *testing.T) {
	uri := "file:///workspace/broken.tiny"
	text := readFixture(t, "broken.tiny")
	snapshot := testSnapshot(t, uri, text)
	diagnostics := Diagnostics(snapshot)
	if len(diagnostics) != 2 {
		t.Fatalf("diagnostics = %#v, want 2", diagnostics)
	}
	duplicate := diagnostics[0]

	params := lsp318.CodeActionParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: uri},
		Range:        duplicate.Range,
		Context:      lsp318.CodeActionContext{Diagnostics: []lsp318.Diagnostic{duplicate}},
	}
	actions := CodeActions(snapshot, params)
	if len(actions) != 1 {
		t.Fatalf("code actions = %#v, want 1", actions)
	}
	action, ok := actions[0].Value.(lsp318.CodeAction)
	if !ok {
		t.Fatalf("action value = %T, want CodeAction", actions[0].Value)
	}
	if action.Title != `Remove duplicate declaration "greeting"` {
		t.Fatalf("action title = %q", action.Title)
	}
	if action.Kind == nil || *action.Kind != lsp318.CodeActionKindQuickFix {
		t.Fatalf("action kind = %v", action.Kind)
	}
	if action.IsPreferred == nil || !*action.IsPreferred {
		t.Fatalf("action isPreferred = %v, want true", action.IsPreferred)
	}
	if len(action.Diagnostics) != 1 || action.Diagnostics[0].Range != duplicate.Range ||
		diagnosticCode(action.Diagnostics[0]) != "TINY002" {
		t.Fatalf("action diagnostics = %#v", action.Diagnostics)
	}
	if action.Edit == nil {
		t.Fatal("action edit is nil")
	}
	edits := action.Edit.Changes[uri]
	if len(edits) != 1 {
		t.Fatalf("action edits = %#v, want 1", edits)
	}
	if edits[0].Range != testRange(2, 0, 3, 0) || edits[0].NewText != "" {
		t.Fatalf("action edit = %#v, want delete 2:0-3:0", edits[0])
	}
	applied, err := document.ApplyTextEdits(snapshot, edits)
	if err != nil {
		t.Fatalf("ApplyTextEdits(quick fix): %v", err)
	}
	want := "# A broken Tiny fixture document with a quick fix.\nlet greeting = \"hi\"\nlet message = missing\n"
	if applied != want {
		t.Fatalf("quick fix text = %q, want %q", applied, want)
	}

	noMatch := CodeActions(snapshot, lsp318.CodeActionParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: uri},
		Range:        testRange(0, 0, 0, 1),
	})
	if len(noMatch) != 0 {
		t.Fatalf("code actions outside diagnostic = %#v, want none", noMatch)
	}

	contextMatch := CodeActions(snapshot, lsp318.CodeActionParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: uri},
		Range:        testRange(0, 0, 0, 1),
		Context:      lsp318.CodeActionContext{Diagnostics: []lsp318.Diagnostic{duplicate}},
	})
	if len(contextMatch) != 1 {
		t.Fatalf("code actions matched by context diagnostic = %#v, want 1", contextMatch)
	}
}
