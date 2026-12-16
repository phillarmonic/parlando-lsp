package document

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

var (
	// ErrInvalidEdit reports a text edit whose range or offsets are invalid.
	ErrInvalidEdit = errors.New("document: invalid text edit")

	// ErrOverlappingEdits reports text edits whose ranges overlap.
	ErrOverlappingEdits = errors.New("document: overlapping text edits")

	// ErrUnsupportedSnippet reports a request to apply snippet edits as plain
	// text. Parlando validates snippet edits but does not expand them.
	ErrUnsupportedSnippet = errors.New("document: snippet edits are not expanded")
)

// EditError describes a rejected edit by its array index and range. OtherIndex
// and OtherRange identify the earlier overlapping edit when one is involved.
type EditError struct {
	Cause      error
	Reason     string
	Range      lsp318.Range
	OtherRange lsp318.Range
	Index      int
	OtherIndex int
}

// Error returns a message naming the edit index and ranges.
func (e *EditError) Error() string {
	if e.OtherIndex >= 0 {
		base := fmt.Sprintf("document: text edit %d (%d:%d-%d:%d) overlaps edit %d (%d:%d-%d:%d)",
			e.Index, e.Range.Start.Line, e.Range.Start.Character, e.Range.End.Line, e.Range.End.Character,
			e.OtherIndex, e.OtherRange.Start.Line, e.OtherRange.Start.Character, e.OtherRange.End.Line, e.OtherRange.End.Character)
		if e.Cause != nil && !errors.Is(e.Cause, ErrOverlappingEdits) {
			return base + ": " + e.Cause.Error()
		}
		return base
	}
	base := fmt.Sprintf("document: text edit %d (%d:%d-%d:%d): %s",
		e.Index, e.Range.Start.Line, e.Range.Start.Character, e.Range.End.Line, e.Range.End.Character, e.Reason)
	if e.Cause != nil {
		return base + ": " + e.Cause.Error()
	}
	return base
}

// Unwrap returns the underlying range, overlap or snippet error.
func (e *EditError) Unwrap() error { return e.Cause }

// Is matches ErrInvalidEdit and any sentinel carried by Cause.
func (e *EditError) Is(target error) bool {
	if target == ErrInvalidEdit {
		return true
	}
	return e.Cause != nil && errors.Is(e.Cause, target)
}

// OffsetTextEdit describes a text edit by half-open UTF-8 byte offsets in the
// original snapshot.
type OffsetTextEdit struct {
	NewText     string
	StartOffset int
	EndOffset   int
}

type resolvedEdit struct {
	newText     string
	start       int
	end         int
	index       int
	rangeValues lsp318.Range
}

// ApplyTextEdits validates and applies edits to snapshot under LSP rules.
// Every range refers to the original snapshot, ranges must not overlap,
// touching ranges are allowed, multiple inserts at one position keep array
// order, and an insert at a replacement start precedes the replacement text.
// Any invalid range or overlap aborts the whole operation.
func ApplyTextEdits(snapshot *Snapshot, edits []lsp318.TextEdit) (string, error) {
	if snapshot == nil {
		return "", errors.New("document: nil snapshot")
	}
	if len(edits) == 0 {
		return snapshot.Text(), nil
	}
	resolved, err := resolveTextEdits(snapshot, edits)
	if err != nil {
		return "", err
	}

	text := snapshot.Text()
	var out strings.Builder
	out.Grow(len(text))
	cursor := 0
	for _, edit := range resolved {
		out.WriteString(text[cursor:edit.start])
		out.WriteString(edit.newText)
		cursor = edit.end
	}
	out.WriteString(text[cursor:])
	return out.String(), nil
}

func resolveTextEdits(snapshot *Snapshot, edits []lsp318.TextEdit) ([]resolvedEdit, error) {
	resolved := make([]resolvedEdit, len(edits))
	for i, edit := range edits {
		start, end, err := snapshot.RangeOffsets(edit.Range)
		if err != nil {
			return nil, &EditError{
				Index:  i,
				Range:  edit.Range,
				Reason: "invalid range",
				Cause:  err,
			}
		}
		resolved[i] = resolvedEdit{
			index:       i,
			start:       start,
			end:         end,
			newText:     edit.NewText,
			rangeValues: edit.Range,
		}
	}

	slices.SortStableFunc(resolved, func(a, b resolvedEdit) int {
		if a.start != b.start {
			return a.start - b.start
		}
		aInsert := a.start == a.end
		bInsert := b.start == b.end
		if aInsert != bInsert {
			if aInsert {
				return -1
			}
			return 1
		}
		return a.index - b.index
	})

	previous := -1
	for i, edit := range resolved {
		if previous >= 0 {
			prev := resolved[previous]
			if prev.end > edit.start {
				return nil, &EditError{
					Index:      edit.index,
					OtherIndex: prev.index,
					Range:      edit.rangeValues,
					OtherRange: prev.rangeValues,
					Reason:     "overlapping ranges",
					Cause:      ErrOverlappingEdits,
				}
			}
		}
		if edit.end > edit.start {
			previous = i
		}
	}
	return resolved, nil
}

// FormattingEdits converts byte-offset edits to validated TextEdits for the
// client. Ranges are resolved strictly against snapshot and must not overlap.
func FormattingEdits(snapshot *Snapshot, edits []OffsetTextEdit) ([]lsp318.TextEdit, error) {
	if snapshot == nil {
		return nil, errors.New("document: nil snapshot")
	}
	textEdits := make([]lsp318.TextEdit, len(edits))
	length := len(snapshot.Text())
	for i, edit := range edits {
		if edit.StartOffset < 0 || edit.EndOffset < edit.StartOffset || edit.EndOffset > length {
			return nil, &EditError{
				Index:  i,
				Reason: "invalid offset range",
				Cause:  ErrInvalidRange,
			}
		}
		start, err := snapshot.PositionAt(edit.StartOffset)
		if err != nil {
			return nil, &EditError{
				Index:  i,
				Reason: "invalid start offset",
				Cause:  err,
			}
		}
		end, err := snapshot.PositionAt(edit.EndOffset)
		if err != nil {
			return nil, &EditError{
				Index:  i,
				Reason: "invalid end offset",
				Cause:  err,
			}
		}
		textEdits[i] = lsp318.TextEdit{
			Range:   lsp318.Range{Start: start, End: end},
			NewText: edit.NewText,
		}
	}
	if _, err := resolveTextEdits(snapshot, textEdits); err != nil {
		return nil, err
	}
	return textEdits, nil
}

// RenameEdits validates range edits for a rename result and returns them for
// the client. Invalid ranges and overlaps are rejected before returning.
func RenameEdits(snapshot *Snapshot, edits []lsp318.TextEdit) ([]lsp318.TextEdit, error) {
	if snapshot == nil {
		return nil, errors.New("document: nil snapshot")
	}
	if _, err := resolveTextEdits(snapshot, edits); err != nil {
		return nil, err
	}
	return slices.Clone(edits), nil
}

// ValidateSnippetEdits validates LSP 3.18 snippet edits for the same range and
// overlap rules as plain text edits. Snippets are not expanded.
func ValidateSnippetEdits(snapshot *Snapshot, edits []lsp318.SnippetTextEdit) error {
	if snapshot == nil {
		return errors.New("document: nil snapshot")
	}
	plain := make([]lsp318.TextEdit, len(edits))
	for i, edit := range edits {
		if edit.Snippet.Kind != "snippet" {
			return &EditError{
				Index:  i,
				Range:  edit.Range,
				Reason: fmt.Sprintf("snippet kind is %q, want \"snippet\"", edit.Snippet.Kind),
				Cause:  ErrInvalidEdit,
			}
		}
		plain[i] = lsp318.TextEdit{Range: edit.Range, NewText: edit.Snippet.Value}
	}
	_, err := resolveTextEdits(snapshot, plain)
	return err
}

// ApplySnippetEdits validates snippet edits, then reports that snippet
// expansion is not supported as plain text.
func ApplySnippetEdits(snapshot *Snapshot, edits []lsp318.SnippetTextEdit) (string, error) {
	if snapshot == nil {
		return "", errors.New("document: nil snapshot")
	}
	if err := ValidateSnippetEdits(snapshot, edits); err != nil {
		return "", err
	}
	if len(edits) == 0 {
		return snapshot.Text(), nil
	}
	return "", &EditError{
		Index:  0,
		Range:  edits[0].Range,
		Reason: "snippet edits cannot be applied as plain text",
		Cause:  ErrUnsupportedSnippet,
	}
}
