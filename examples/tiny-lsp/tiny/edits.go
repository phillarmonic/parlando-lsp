package tiny

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

// ErrInvalidName reports a rename target that is not a valid Tiny identifier.
var ErrInvalidName = errors.New("tiny: invalid identifier")

// Format returns the edits that normalize whitespace in a Tiny document.
func Format(snapshot *document.Snapshot) []lsp318.TextEdit {
	if snapshot == nil {
		return nil
	}
	text := snapshot.Text()
	if text == "" {
		return []lsp318.TextEdit{}
	}
	formatted := formatText(text)
	if formatted == text {
		return []lsp318.TextEdit{}
	}
	edits, err := document.FormattingEdits(snapshot, []document.OffsetTextEdit{{
		StartOffset: 0,
		EndOffset:   len(text),
		NewText:     formatted,
	}})
	if err != nil {
		return nil
	}
	return edits
}

func formatText(text string) string {
	hasTrailingNewline := strings.HasSuffix(text, "\n")
	rawLines := strings.Split(text, "\n")
	if hasTrailingNewline {
		rawLines = rawLines[:len(rawLines)-1]
	}
	lines := make([]string, len(rawLines))
	for index, raw := range rawLines {
		lines[index] = formatLine(raw)
	}
	formatted := strings.Join(lines, "\n")
	if len(lines) > 0 || hasTrailingNewline {
		formatted += "\n"
	}
	return formatted
}

func formatLine(raw string) string {
	line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
	if line == "" || strings.HasPrefix(line, "#") {
		return line
	}
	a := analyzeText(line)
	if len(a.declarations) == 1 {
		decl := a.declarations[0]
		if decl.value == "" {
			return "let " + decl.name + " ="
		}
		return "let " + decl.name + " = " + decl.value
	}
	return line
}

// PrepareRename returns the identifier range at position when it names a Tiny
// symbol occurrence.
func PrepareRename(snapshot *document.Snapshot, position lsp318.Position) (lsp318.PrepareRenameResult, bool) {
	offset, ok := snapshotOffset(snapshot, position)
	if !ok {
		return lsp318.PrepareRenameResult{}, false
	}
	a := analyzeText(snapshot.Text())
	item, ok := a.occurrenceAt(offset)
	if !ok {
		return lsp318.PrepareRenameResult{}, false
	}
	rng, ok := tokenRange(snapshot, item)
	if !ok {
		return lsp318.PrepareRenameResult{}, false
	}
	return lsp318.NewPrepareRenameResultFromRange(rng), true
}

// Rename returns text edits replacing every occurrence of the symbol at
// position with newName. The boolean is false when position is not on a Tiny
// symbol occurrence.
func Rename(snapshot *document.Snapshot, position lsp318.Position, newName string) (map[string][]lsp318.TextEdit, bool, error) {
	offset, ok := snapshotOffset(snapshot, position)
	if !ok {
		return nil, false, nil
	}
	a := analyzeText(snapshot.Text())
	item, ok := a.occurrenceAt(offset)
	if !ok {
		return nil, false, nil
	}
	if !IsIdentifier(newName) {
		return nil, false, fmt.Errorf("%w: %q is not a Tiny identifier", ErrInvalidName, newName)
	}
	occurrences := a.matchingOccurrences(item.name)
	edits := make([]lsp318.TextEdit, 0, len(occurrences))
	for _, current := range occurrences {
		rng, rangeOK := tokenRange(snapshot, current)
		if !rangeOK {
			continue
		}
		edits = append(edits, lsp318.TextEdit{Range: rng, NewText: newName})
	}
	if len(edits) == 0 {
		return nil, false, nil
	}
	slices.SortStableFunc(edits, func(left, right lsp318.TextEdit) int {
		return comparePositions(left.Range.Start, right.Range.Start)
	})
	return map[string][]lsp318.TextEdit{snapshot.URI().String(): edits}, true, nil
}

func comparePositions(left, right lsp318.Position) int {
	if left.Line != right.Line {
		if left.Line < right.Line {
			return -1
		}
		return 1
	}
	if left.Character != right.Character {
		if left.Character < right.Character {
			return -1
		}
		return 1
	}
	return 0
}

func duplicateDiagnostics(snapshot *document.Snapshot) []duplicateFinding {
	if snapshot == nil {
		return nil
	}
	a := analyzeText(snapshot.Text())
	seen := make(map[string]struct{}, len(a.declarations))
	source := "tiny"
	severity := severityWarning
	var findings []duplicateFinding
	for _, decl := range a.declarations {
		if _, exists := seen[decl.name]; !exists {
			seen[decl.name] = struct{}{}
			continue
		}
		rng, ok := snapshotRange(snapshot, decl.nameStart, decl.nameEnd)
		if !ok {
			continue
		}
		findings = append(findings, duplicateFinding{
			decl: decl,
			diag: lsp318.Diagnostic{
				Range:    rng,
				Severity: &severity,
				Code:     lsp318.NewDiagnosticCodeFromString(codeDuplicateName),
				Source:   &source,
				Message:  lsp318.NewDiagnosticMessageFromString(fmt.Sprintf("duplicate declaration %q", decl.name)),
			},
		})
	}
	return findings
}

// CodeActions returns a quick fix removing each duplicate declaration matched
// by the request range or supplied diagnostic context.
func CodeActions(snapshot *document.Snapshot, params lsp318.CodeActionParams) []lsp318.TextDocumentCodeActionResult {
	if snapshot == nil {
		return []lsp318.TextDocumentCodeActionResult{}
	}
	findings := duplicateDiagnostics(snapshot)
	actions := make([]lsp318.TextDocumentCodeActionResult, 0, len(findings))
	quickFixKind := lsp318.CodeActionKindQuickFix
	preferred := true
	uri := snapshot.URI().String()
	for _, finding := range findings {
		if !codeActionMatches(params, finding.diag) {
			continue
		}
		rng, ok := snapshotRange(snapshot, finding.decl.lineStart, finding.decl.fullEnd)
		if !ok {
			continue
		}
		edit := lsp318.WorkspaceEdit{
			Changes: map[string][]lsp318.TextEdit{
				uri: {{Range: rng, NewText: ""}},
			},
		}
		actions = append(actions, lsp318.NewTextDocumentCodeActionResultFromCodeAction(lsp318.CodeAction{
			Title:       fmt.Sprintf("Remove duplicate declaration %q", finding.decl.name),
			Kind:        &quickFixKind,
			Diagnostics: []lsp318.Diagnostic{finding.diag},
			IsPreferred: &preferred,
			Edit:        &edit,
		}))
	}
	return actions
}

func codeActionMatches(params lsp318.CodeActionParams, diag lsp318.Diagnostic) bool {
	if rangesOverlap(params.Range, diag.Range) {
		return true
	}
	for _, contextDiag := range params.Context.Diagnostics {
		if diagnosticCodeText(contextDiag) == codeDuplicateName && rangesOverlap(contextDiag.Range, diag.Range) {
			return true
		}
	}
	return false
}

func rangesOverlap(left, right lsp318.Range) bool {
	return comparePositions(left.Start, right.End) <= 0 && comparePositions(right.Start, left.End) <= 0
}
