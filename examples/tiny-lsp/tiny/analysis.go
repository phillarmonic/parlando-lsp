// Package tiny implements the deterministic Tiny fixture language used by the
// tiny-lsp example server. It contains only language analysis: declarations,
// references, diagnostics, completion, hover, navigation and symbols, with
// text edits in edits.go. It has no protocol transport, framing or lifecycle
// dependencies.
package tiny

import (
	"fmt"
	"slices"
	"strings"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

const (
	severityError   = lsp318.DiagnosticSeverityError
	severityWarning = lsp318.DiagnosticSeverityWarning

	codeUndefinedName = "TINY001"
	codeDuplicateName = "TINY002"
)

type sourceLine struct {
	text    string
	start   int
	end     int
	fullEnd int
	number  uint32
}

type declaration struct {
	name       string
	value      string
	nameStart  int
	nameEnd    int
	lineStart  int
	lineEnd    int
	fullEnd    int
	valueStart int
	valueEnd   int
	line       uint32
}

type reference struct {
	name  string
	start int
	end   int
	line  uint32
}

type analysis struct {
	text         string
	lines        []sourceLine
	declarations []declaration
	references   []reference
}

type occurrence struct {
	name    string
	start   int
	end     int
	line    uint32
	isDecl  bool
	declIdx int
}

type duplicateFinding struct {
	diag lsp318.Diagnostic
	decl declaration
}

func analyzeText(text string) analysis {
	result := analysis{text: text}
	parts := strings.Split(text, "\n")
	offset := 0
	for index, content := range parts {
		number := uint32(index)
		end := offset + len(content)
		fullEnd := end
		if index < len(parts)-1 {
			fullEnd = end + 1
		}
		line := sourceLine{
			text:    content,
			start:   offset,
			end:     end,
			fullEnd: fullEnd,
			number:  number,
		}
		result.lines = append(result.lines, line)
		result.parseLine(line)
		offset = fullEnd
	}
	return result
}

func (a *analysis) parseLine(line sourceLine) {
	content := line.text
	pos := 0
	for pos < len(content) && isSpace(content[pos]) {
		pos++
	}
	if pos == len(content) || content[pos] == '#' {
		return
	}
	if !strings.HasPrefix(content[pos:], "let") {
		return
	}
	afterKeyword := pos + len("let")
	if afterKeyword >= len(content) || !isSpace(content[afterKeyword]) {
		return
	}
	pos = afterKeyword
	for pos < len(content) && isSpace(content[pos]) {
		pos++
	}
	if pos >= len(content) || !isIdentStart(content[pos]) {
		return
	}
	nameStart := pos
	pos++
	for pos < len(content) && isIdentPart(content[pos]) {
		pos++
	}
	nameEnd := pos
	for pos < len(content) && isSpace(content[pos]) {
		pos++
	}
	if pos >= len(content) || content[pos] != '=' {
		return
	}
	pos++
	for pos < len(content) && isSpace(content[pos]) {
		pos++
	}
	decl := declaration{
		name:       content[nameStart:nameEnd],
		nameStart:  line.start + nameStart,
		nameEnd:    line.start + nameEnd,
		lineStart:  line.start,
		lineEnd:    line.end,
		fullEnd:    line.fullEnd,
		line:       line.number,
		valueStart: line.start + pos,
		valueEnd:   line.start + pos,
	}
	if pos < len(content) && content[pos] == '"' {
		pos++
		for pos < len(content) && content[pos] != '"' {
			pos++
		}
		if pos < len(content) && content[pos] == '"' {
			pos++
		}
		decl.value = content[decl.valueStart-line.start : pos]
		decl.valueEnd = line.start + pos
		a.declarations = append(a.declarations, decl)
		return
	}
	if pos < len(content) && isIdentStart(content[pos]) {
		valueStart := pos
		pos++
		for pos < len(content) && isIdentPart(content[pos]) {
			pos++
		}
		decl.value = content[valueStart:pos]
		decl.valueEnd = line.start + pos
		decl.valueStart = line.start + valueStart
		a.references = append(a.references, reference{
			name:  decl.value,
			start: decl.valueStart,
			end:   decl.valueEnd,
			line:  line.number,
		})
		a.declarations = append(a.declarations, decl)
		return
	}
	rest := strings.TrimSpace(content[pos:])
	if rest != "" {
		decl.value = rest
		decl.valueEnd = line.end
	} else {
		decl.valueEnd = decl.valueStart
	}
	a.declarations = append(a.declarations, decl)
}

func isSpace(value byte) bool {
	return value == ' ' || value == '\t' || value == '\r'
}

func isIdentStart(value byte) bool {
	return value == '_' || value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z'
}

func isIdentPart(value byte) bool {
	return isIdentStart(value) || value >= '0' && value <= '9'
}

// IsIdentifier reports whether name is a Tiny identifier that is not a keyword.
func IsIdentifier(name string) bool {
	if name == "" || name == "let" || !isIdentStart(name[0]) {
		return false
	}
	for index := 1; index < len(name); index++ {
		if !isIdentPart(name[index]) {
			return false
		}
	}
	return true
}

func (a analysis) occurrences() []occurrence {
	all := make([]occurrence, 0, len(a.declarations)+len(a.references))
	for index, decl := range a.declarations {
		all = append(all, occurrence{
			name:    decl.name,
			start:   decl.nameStart,
			end:     decl.nameEnd,
			line:    decl.line,
			isDecl:  true,
			declIdx: index,
		})
	}
	for _, ref := range a.references {
		all = append(all, occurrence{
			name:    ref.name,
			start:   ref.start,
			end:     ref.end,
			line:    ref.line,
			declIdx: -1,
		})
	}
	slices.SortStableFunc(all, func(left, right occurrence) int {
		if left.start != right.start {
			return left.start - right.start
		}
		if left.end != right.end {
			return left.end - right.end
		}
		if left.isDecl == right.isDecl {
			return 0
		}
		if left.isDecl {
			return -1
		}
		return 1
	})
	return all
}

func (a analysis) occurrenceAt(offset int) (occurrence, bool) {
	all := a.occurrences()
	for _, item := range all {
		if item.start <= offset && offset < item.end {
			return item, true
		}
	}
	if offset > 0 {
		previous := offset - 1
		for _, item := range all {
			if item.start <= previous && previous < item.end {
				return item, true
			}
		}
	}
	return occurrence{}, false
}

func (a analysis) declarationFor(name string) (declaration, bool) {
	for _, decl := range a.declarations {
		if decl.name == name {
			return decl, true
		}
	}
	return declaration{}, false
}

func (a analysis) matchingOccurrences(name string) []occurrence {
	var matches []occurrence
	for _, item := range a.occurrences() {
		if item.name == name {
			matches = append(matches, item)
		}
	}
	slices.SortStableFunc(matches, func(left, right occurrence) int {
		if left.start != right.start {
			return left.start - right.start
		}
		return left.end - right.end
	})
	return matches
}

func snapshotOffset(snapshot *document.Snapshot, position lsp318.Position) (int, bool) {
	if snapshot == nil {
		return 0, false
	}
	offset, err := snapshot.OffsetAtClamped(position)
	if err != nil {
		return 0, false
	}
	return offset, true
}

func snapshotRange(snapshot *document.Snapshot, start, end int) (lsp318.Range, bool) {
	if snapshot == nil {
		return lsp318.Range{}, false
	}
	startPosition, err := snapshot.PositionAt(start)
	if err != nil {
		return lsp318.Range{}, false
	}
	endPosition, err := snapshot.PositionAt(end)
	if err != nil {
		return lsp318.Range{}, false
	}
	return lsp318.Range{Start: startPosition, End: endPosition}, true
}

func tokenRange(snapshot *document.Snapshot, item occurrence) (lsp318.Range, bool) {
	return snapshotRange(snapshot, item.start, item.end)
}

func lineRange(snapshot *document.Snapshot, decl declaration) (lsp318.Range, bool) {
	return snapshotRange(snapshot, decl.lineStart, decl.lineEnd)
}

// Diagnostics returns the Tiny semantic diagnostics for snapshot. Undefined
// references are errors (TINY001) and repeated declarations are warnings
// (TINY002) with a removal quick fix.
func Diagnostics(snapshot *document.Snapshot) []lsp318.Diagnostic {
	if snapshot == nil {
		return nil
	}
	a := analyzeText(snapshot.Text())
	declared := make(map[string]struct{}, len(a.declarations))
	type entry struct {
		diag  lsp318.Diagnostic
		start int
	}
	var entries []entry
	source := "tiny"
	severityErrorValue := severityError
	severityWarningValue := severityWarning
	for _, ref := range a.references {
		if _, ok := declared[ref.name]; ok {
			continue
		}
		found := false
		for _, decl := range a.declarations {
			if decl.name == ref.name {
				found = true
				break
			}
		}
		if found {
			continue
		}
		rng, ok := snapshotRange(snapshot, ref.start, ref.end)
		if !ok {
			continue
		}
		entries = append(entries, entry{
			start: ref.start,
			diag: lsp318.Diagnostic{
				Range:    rng,
				Severity: &severityErrorValue,
				Code:     lsp318.NewDiagnosticCodeFromString(codeUndefinedName),
				Source:   &source,
				Message:  lsp318.NewDiagnosticMessageFromString(fmt.Sprintf("undefined name %q", ref.name)),
			},
		})
	}
	for _, decl := range a.declarations {
		if _, seen := declared[decl.name]; seen {
			rng, ok := snapshotRange(snapshot, decl.nameStart, decl.nameEnd)
			if !ok {
				continue
			}
			entries = append(entries, entry{
				start: decl.nameStart,
				diag: lsp318.Diagnostic{
					Range:    rng,
					Severity: &severityWarningValue,
					Code:     lsp318.NewDiagnosticCodeFromString(codeDuplicateName),
					Source:   &source,
					Message:  lsp318.NewDiagnosticMessageFromString(fmt.Sprintf("duplicate declaration %q", decl.name)),
				},
			})
			continue
		}
		declared[decl.name] = struct{}{}
	}
	slices.SortStableFunc(entries, func(left, right entry) int {
		if left.start != right.start {
			return left.start - right.start
		}
		return strings.Compare(diagnosticText(left.diag), diagnosticText(right.diag))
	})
	result := make([]lsp318.Diagnostic, len(entries))
	for index, item := range entries {
		result[index] = item.diag
	}
	return result
}

func diagnosticText(diag lsp318.Diagnostic) string {
	if value, ok := diag.Message.Value.(string); ok {
		return value
	}
	return ""
}

func diagnosticCodeText(diag lsp318.Diagnostic) string {
	if value, ok := diag.Code.Value.(string); ok {
		return value
	}
	return ""
}

// Hover returns documentation for the identifier at position. It returns false
// when position is not on an identifier of a declared symbol.
func Hover(snapshot *document.Snapshot, position lsp318.Position) (lsp318.Hover, bool) {
	offset, ok := snapshotOffset(snapshot, position)
	if !ok {
		return lsp318.Hover{}, false
	}
	a := analyzeText(snapshot.Text())
	item, ok := a.occurrenceAt(offset)
	if !ok {
		return lsp318.Hover{}, false
	}
	decl, ok := a.declarationFor(item.name)
	if !ok {
		return lsp318.Hover{}, false
	}
	rng, ok := tokenRange(snapshot, item)
	if !ok {
		return lsp318.Hover{}, false
	}
	value := fmt.Sprintf("**%s**\n\nTiny binding `let %s = %s`.", item.name, item.name, decl.value)
	return lsp318.Hover{
		Contents: lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
			Kind:  lsp318.MarkupKindMarkdown,
			Value: value,
		}),
		Range: &rng,
	}, true
}

// Completion returns the fixed Tiny completion item set: unique declarations
// in document order followed by the declaration keyword.
func Completion(snapshot *document.Snapshot, _ lsp318.Position) []lsp318.CompletionItem {
	if snapshot == nil {
		return []lsp318.CompletionItem{}
	}
	a := analyzeText(snapshot.Text())
	items := make([]lsp318.CompletionItem, 0, len(a.declarations)+1)
	seen := make(map[string]struct{}, len(a.declarations))
	for _, decl := range a.declarations {
		if _, ok := seen[decl.name]; ok {
			continue
		}
		seen[decl.name] = struct{}{}
		kind := lsp318.CompletionItemKindVariable
		items = append(items, lsp318.CompletionItem{
			Label:  decl.name,
			Kind:   &kind,
			Detail: new(fmt.Sprintf("Tiny binding: let %s = %s", decl.name, decl.value)),
		})
	}
	keywordKind := lsp318.CompletionItemKindKeyword
	items = append(items, lsp318.CompletionItem{
		Label:  "let",
		Kind:   &keywordKind,
		Detail: new("Tiny declaration keyword"),
	})
	return items
}

// Resolve adds lazy documentation for a completion item returned by Completion.
func Resolve(item lsp318.CompletionItem) lsp318.CompletionItem {
	if !item.Documentation.IsZero() {
		return item
	}
	switch item.Label {
	case "let":
		item.Documentation = lsp318.NewCompletionItemDocumentationFromString("Declare a Tiny binding: let name = value.")
		return item
	case "":
		return item
	default:
		item.Documentation = lsp318.NewCompletionItemDocumentationFromString(fmt.Sprintf("Tiny binding %q.", item.Label))
		return item
	}
}

// Definition returns the first declaration of the identifier at position.
func Definition(snapshot *document.Snapshot, position lsp318.Position) []lsp318.Location {
	offset, ok := snapshotOffset(snapshot, position)
	if !ok {
		return nil
	}
	a := analyzeText(snapshot.Text())
	item, ok := a.occurrenceAt(offset)
	if !ok {
		return nil
	}
	decl, ok := a.declarationFor(item.name)
	if !ok {
		return nil
	}
	rng, ok := snapshotRange(snapshot, decl.nameStart, decl.nameEnd)
	if !ok {
		return nil
	}
	return []lsp318.Location{{URI: snapshot.URI().String(), Range: rng}}
}

// References returns every occurrence of the identifier at position, including
// declarations when includeDeclaration is true.
func References(snapshot *document.Snapshot, position lsp318.Position, includeDeclaration bool) []lsp318.Location {
	offset, ok := snapshotOffset(snapshot, position)
	if !ok {
		return nil
	}
	a := analyzeText(snapshot.Text())
	item, ok := a.occurrenceAt(offset)
	if !ok {
		return nil
	}
	occurrences := a.matchingOccurrences(item.name)
	locations := make([]lsp318.Location, 0, len(occurrences))
	for _, current := range occurrences {
		if current.isDecl && !includeDeclaration {
			continue
		}
		rng, rangeOK := tokenRange(snapshot, current)
		if !rangeOK {
			continue
		}
		locations = append(locations, lsp318.Location{
			URI:   snapshot.URI().String(),
			Range: rng,
		})
	}
	return locations
}

// DocumentSymbols returns one variable symbol per Tiny declaration.
func DocumentSymbols(snapshot *document.Snapshot) []lsp318.DocumentSymbol {
	if snapshot == nil {
		return nil
	}
	a := analyzeText(snapshot.Text())
	symbols := make([]lsp318.DocumentSymbol, 0, len(a.declarations))
	for _, decl := range a.declarations {
		rangeValue, ok := lineRange(snapshot, decl)
		if !ok {
			continue
		}
		selection, ok := snapshotRange(snapshot, decl.nameStart, decl.nameEnd)
		if !ok {
			continue
		}
		symbols = append(symbols, lsp318.DocumentSymbol{
			Name:           decl.name,
			Detail:         new(fmt.Sprintf("let %s = %s", decl.name, decl.value)),
			Kind:           lsp318.SymbolKindVariable,
			Range:          rangeValue,
			SelectionRange: selection,
		})
	}
	return symbols
}

// WorkspaceSymbols returns matching declarations from the supplied snapshots.
// Query matching is a case-insensitive substring match; an empty query returns
// every declaration.
func WorkspaceSymbols(snapshots []*document.Snapshot, query string) []lsp318.SymbolInformation {
	ordered := make([]*document.Snapshot, 0, len(snapshots))
	for _, snapshot := range snapshots {
		if snapshot != nil {
			ordered = append(ordered, snapshot)
		}
	}
	slices.SortStableFunc(ordered, func(left, right *document.Snapshot) int {
		return strings.Compare(left.URI().String(), right.URI().String())
	})
	lowerQuery := strings.ToLower(query)
	symbols := []lsp318.SymbolInformation{}
	for _, snapshot := range ordered {
		a := analyzeText(snapshot.Text())
		for _, decl := range a.declarations {
			if !matchesQuery(decl.name, lowerQuery) {
				continue
			}
			rangeValue, ok := lineRange(snapshot, decl)
			if !ok {
				continue
			}
			symbols = append(symbols, lsp318.SymbolInformation{
				Name: decl.name,
				Kind: lsp318.SymbolKindVariable,
				Location: lsp318.Location{
					URI:   snapshot.URI().String(),
					Range: rangeValue,
				},
			})
		}
	}
	return symbols
}

func matchesQuery(name, lowerQuery string) bool {
	if lowerQuery == "" {
		return true
	}
	return strings.Contains(strings.ToLower(name), lowerQuery)
}
