package document

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func editRange(startLine, startChar, endLine, endChar uint32) lsp318.Range {
	return lsp318.Range{
		Start: lsp318.Position{Line: startLine, Character: startChar},
		End:   lsp318.Position{Line: endLine, Character: endChar},
	}
}

func TestApplyTextEditsOrderingAndTouching(t *testing.T) {
	snap := mustSnapshot(t, "abcdef\nsecond", lsp318.PositionEncodingKindUTF16)

	tests := []struct {
		name  string
		want  string
		edits []lsp318.TextEdit
	}{
		{
			name: "unsorted disjoint edits",
			edits: []lsp318.TextEdit{
				{Range: editRange(1, 0, 1, 6), NewText: "SECOND"},
				{Range: editRange(0, 1, 0, 3), NewText: "XY"},
			},
			want: "aXYdef\nSECOND",
		},
		{
			name: "replacement and deletion",
			edits: []lsp318.TextEdit{
				{Range: editRange(0, 0, 0, 2), NewText: ""},
				{Range: editRange(0, 4, 0, 6), NewText: "Z"},
			},
			want: "cdZ\nsecond",
		},
		{
			name: "touching ranges allowed",
			edits: []lsp318.TextEdit{
				{Range: editRange(0, 0, 0, 2), NewText: "A"},
				{Range: editRange(0, 2, 0, 4), NewText: "B"},
			},
			want: "ABef\nsecond",
		},
		{
			name: "multiple inserts keep array order",
			edits: []lsp318.TextEdit{
				{Range: editRange(0, 3, 0, 3), NewText: "1"},
				{Range: editRange(0, 3, 0, 3), NewText: "2"},
				{Range: editRange(0, 3, 0, 3), NewText: "3"},
			},
			want: "abc123def\nsecond",
		},
		{
			name: "insert at replacement start precedes replacement",
			edits: []lsp318.TextEdit{
				{Range: editRange(0, 1, 0, 3), NewText: "REPL"},
				{Range: editRange(0, 1, 0, 1), NewText: "INS"},
			},
			want: "aINSREPLdef\nsecond",
		},
		{
			name: "insert at replacement end follows replacement",
			edits: []lsp318.TextEdit{
				{Range: editRange(0, 1, 0, 3), NewText: "REPL"},
				{Range: editRange(0, 3, 0, 3), NewText: "INS"},
			},
			want: "aREPLINSdef\nsecond",
		},
		{
			name: "insert before existing edit at same start keeps insert order",
			edits: []lsp318.TextEdit{
				{Range: editRange(0, 0, 0, 1), NewText: "R"},
				{Range: editRange(0, 0, 0, 0), NewText: "I1"},
				{Range: editRange(0, 0, 0, 0), NewText: "I2"},
			},
			want: "I1I2Rbcdef\nsecond",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ApplyTextEdits(snap, test.edits)
			if err != nil {
				t.Fatalf("ApplyTextEdits: %v", err)
			}
			if got != test.want {
				t.Fatalf("ApplyTextEdits = %q, want %q", got, test.want)
			}
		})
	}

	got, err := ApplyTextEdits(snap, nil)
	if err != nil || got != snap.Text() {
		t.Fatalf("empty edits = %q, %v", got, err)
	}
}

func TestApplyTextEditsRejectsOverlapNamingBothEdits(t *testing.T) {
	snap := mustSnapshot(t, "abcdef", lsp318.PositionEncodingKindUTF16)
	edits := []lsp318.TextEdit{
		{Range: editRange(0, 1, 0, 4), NewText: "X"},
		{Range: editRange(0, 3, 0, 5), NewText: "Y"},
	}
	_, err := ApplyTextEdits(snap, edits)
	if !errors.Is(err, ErrOverlappingEdits) || !errors.Is(err, ErrInvalidEdit) {
		t.Fatalf("overlap error = %v, want ErrOverlappingEdits and ErrInvalidEdit", err)
	}
	editErr, ok := errors.AsType[*EditError](err)
	if !ok {
		t.Fatalf("overlap error type = %T", err)
	}
	if editErr.Index != 1 || editErr.OtherIndex != 0 {
		t.Fatalf("overlap indices = %d/%d, want 1/0", editErr.Index, editErr.OtherIndex)
	}
	if editErr.Range != edits[1].Range || editErr.OtherRange != edits[0].Range {
		t.Fatalf("overlap ranges = %v/%v", editErr.Range, editErr.OtherRange)
	}
	message := err.Error()
	for _, want := range []string{"edit 1", "edit 0", "0:3-0:5", "0:1-0:4"} {
		if !strings.Contains(message, want) {
			t.Fatalf("overlap message missing %q: %s", want, message)
		}
	}
}

func TestApplyTextEditsRejectsInsertInsideReplacement(t *testing.T) {
	snap := mustSnapshot(t, "abcdef", lsp318.PositionEncodingKindUTF16)
	edits := []lsp318.TextEdit{
		{Range: editRange(0, 1, 0, 5), NewText: "R"},
		{Range: editRange(0, 3, 0, 3), NewText: "I"},
	}
	_, err := ApplyTextEdits(snap, edits)
	if !errors.Is(err, ErrOverlappingEdits) {
		t.Fatalf("insert inside replacement error = %v", err)
	}
}

func TestApplyTextEditsRejectsInvalidRangeNamingEdit(t *testing.T) {
	snap := mustSnapshot(t, "abc\ndef", lsp318.PositionEncodingKindUTF16)
	edits := []lsp318.TextEdit{
		{Range: editRange(0, 0, 0, 1), NewText: "A"},
		{Range: editRange(5, 0, 5, 1), NewText: "B"},
	}
	text, err := ApplyTextEdits(snap, edits)
	if text != "" {
		t.Fatalf("failed ApplyTextEdits returned text %q", text)
	}
	if !errors.Is(err, ErrInvalidRange) || !errors.Is(err, ErrInvalidEdit) {
		t.Fatalf("invalid range error = %v, want ErrInvalidRange and ErrInvalidEdit", err)
	}
	editErr, ok := errors.AsType[*EditError](err)
	if !ok || editErr.Index != 1 || editErr.Range != edits[1].Range {
		t.Fatalf("invalid range error = %#v", err)
	}
	if !strings.Contains(err.Error(), "edit 1") || !strings.Contains(err.Error(), "5:0-5:1") {
		t.Fatalf("invalid range message missing index/range: %s", err)
	}
}

func TestApplyTextEditsUnicodeAndCRLF(t *testing.T) {
	snap := mustSnapshot(t, "a😀\r\nbé", lsp318.PositionEncodingKindUTF16)
	// Replace the emoji (two UTF-16 units) and insert at CRLF-safe line end.
	got, err := ApplyTextEdits(snap, []lsp318.TextEdit{
		{Range: editRange(0, 1, 0, 3), NewText: "🙂"},
		{Range: editRange(1, 2, 1, 2), NewText: "!"},
	})
	if err != nil {
		t.Fatalf("ApplyTextEdits unicode: %v", err)
	}
	if got != "a🙂\r\nbé!" {
		t.Fatalf("unicode result = %q", got)
	}
}

func TestFormattingAndRenameEdits(t *testing.T) {
	snap := mustSnapshot(t, "ab\ncd", lsp318.PositionEncodingKindUTF16)
	formatted, err := FormattingEdits(snap, []OffsetTextEdit{
		{StartOffset: 3, EndOffset: 5, NewText: "CD"},
		{StartOffset: 0, EndOffset: 1, NewText: "A"},
	})
	if err != nil {
		t.Fatalf("FormattingEdits: %v", err)
	}
	if len(formatted) != 2 {
		t.Fatalf("FormattingEdits length = %d", len(formatted))
	}
	if formatted[0].Range != editRange(1, 0, 1, 2) || formatted[0].NewText != "CD" {
		t.Fatalf("formatted[0] = %+v", formatted[0])
	}
	if formatted[1].Range != editRange(0, 0, 0, 1) || formatted[1].NewText != "A" {
		t.Fatalf("formatted[1] = %+v", formatted[1])
	}

	if _, overlapErr := FormattingEdits(snap, []OffsetTextEdit{
		{StartOffset: 0, EndOffset: 3, NewText: "x"},
		{StartOffset: 2, EndOffset: 4, NewText: "y"},
	}); !errors.Is(overlapErr, ErrOverlappingEdits) {
		t.Fatalf("FormattingEdits overlap error = %v", overlapErr)
	}
	if _, boundsErr := FormattingEdits(snap, []OffsetTextEdit{
		{StartOffset: 0, EndOffset: 99, NewText: "x"},
	}); !errors.Is(boundsErr, ErrInvalidRange) {
		t.Fatalf("FormattingEdits invalid offset error = %v", boundsErr)
	}
	if _, spanErr := FormattingEdits(snap, []OffsetTextEdit{
		{StartOffset: 0, EndOffset: 4, NewText: "x"},
	}); spanErr != nil {
		t.Fatalf("FormattingEdits spanning lines: %v", spanErr)
	}

	renameEdits := []lsp318.TextEdit{
		{Range: editRange(0, 0, 0, 2), NewText: "xy"},
		{Range: editRange(1, 0, 1, 2), NewText: "zw"},
	}
	got, err := RenameEdits(snap, renameEdits)
	if err != nil {
		t.Fatalf("RenameEdits: %v", err)
	}
	if len(got) != len(renameEdits) || got[1] != renameEdits[1] {
		t.Fatalf("RenameEdits = %#v", got)
	}
	renameEdits[0].NewText = "mutated"
	if got[0].NewText != "xy" {
		t.Fatal("RenameEdits did not return a copy")
	}
	if _, err := RenameEdits(snap, []lsp318.TextEdit{
		{Range: editRange(0, 0, 0, 2), NewText: "x"},
		{Range: editRange(0, 1, 1, 1), NewText: "y"},
	}); !errors.Is(err, ErrOverlappingEdits) {
		t.Fatalf("RenameEdits overlap error = %v", err)
	}
}

func TestSnippetEditsValidatedButNotExpanded(t *testing.T) {
	snap := mustSnapshot(t, "hello world", lsp318.PositionEncodingKindUTF16)
	valid := []lsp318.SnippetTextEdit{
		{
			Range:   editRange(0, 0, 0, 5),
			Snippet: lsp318.StringValue{Kind: "snippet", Value: "Hi ${1:there}"},
		},
		{
			Range:   editRange(0, 6, 0, 11),
			Snippet: lsp318.StringValue{Kind: "snippet", Value: "friend"},
		},
	}
	if err := ValidateSnippetEdits(snap, valid); err != nil {
		t.Fatalf("ValidateSnippetEdits valid: %v", err)
	}
	got, err := ApplySnippetEdits(snap, valid)
	if got != "" {
		t.Fatalf("ApplySnippetEdits returned text %q", got)
	}
	if !errors.Is(err, ErrUnsupportedSnippet) || !errors.Is(err, ErrInvalidEdit) {
		t.Fatalf("ApplySnippetEdits error = %v, want ErrUnsupportedSnippet", err)
	}
	editErr, ok := errors.AsType[*EditError](err)
	if !ok || editErr.Index != 0 || editErr.Range != valid[0].Range {
		t.Fatalf("snippet error = %#v", err)
	}

	overlap := []lsp318.SnippetTextEdit{
		valid[0],
		{
			Range:   editRange(0, 4, 0, 8),
			Snippet: lsp318.StringValue{Kind: "snippet", Value: "x"},
		},
	}
	if overlapErr := ValidateSnippetEdits(snap, overlap); !errors.Is(overlapErr, ErrOverlappingEdits) {
		t.Fatalf("ValidateSnippetEdits overlap error = %v", overlapErr)
	}
	badKind := []lsp318.SnippetTextEdit{{
		Range:   editRange(0, 0, 0, 1),
		Snippet: lsp318.StringValue{Kind: "plain", Value: "x"},
	}}
	if kindErr := ValidateSnippetEdits(snap, badKind); !errors.Is(kindErr, ErrInvalidEdit) {
		t.Fatalf("ValidateSnippetEdits bad kind error = %v", kindErr)
	}
	empty, err := ApplySnippetEdits(snap, nil)
	if err != nil || empty != snap.Text() {
		t.Fatalf("ApplySnippetEdits empty = %q, %v", empty, err)
	}
}

func TestApplyTextEditsPropertyRoundTrip(t *testing.T) {
	tokens := []string{"a", "é", "😀", "中", "\n", "\r\n", "\r", " "}
	for seed := range uint64(12) {
		rng := rand.New(rand.NewPCG(seed, 0x5eed))
		var original strings.Builder
		count := 4 + rng.IntN(18)
		for range count {
			original.WriteString(tokens[rng.IntN(len(tokens))])
		}
		text := original.String()
		snap := mustSnapshot(t, text, lsp318.PositionEncodingKindUTF16)

		// Build token boundaries so every generated offset is a valid position.
		boundaries := []int{0}
		offset := 0
		for offset < len(text) {
			// Advance by one token known from the constructed text.
			next := -1
			for _, token := range tokens {
				if strings.HasPrefix(text[offset:], token) {
					next = offset + len(token)
					break
				}
			}
			if next < 0 {
				t.Fatalf("seed %d: no token at %d in %q", seed, offset, text)
			}
			offset = next
			boundaries = append(boundaries, offset)
		}

		var edits []lsp318.TextEdit
		var expected strings.Builder
		cursor := 0
		editCount := rng.IntN(5)
		for i := range editCount {
			startIdx := rng.IntN(len(boundaries))
			endIdx := startIdx + rng.IntN(len(boundaries)-startIdx)
			start := boundaries[startIdx]
			end := boundaries[endIdx]
			if start < cursor {
				continue
			}
			expected.WriteString(text[cursor:start])
			replacement := fmt.Sprintf("<%d:%d>", seed, i)
			expected.WriteString(replacement)
			startPos, err := snap.PositionAt(start)
			if err != nil {
				t.Fatalf("seed %d: PositionAt(%d): %v", seed, start, err)
			}
			endPos, err := snap.PositionAt(end)
			if err != nil {
				t.Fatalf("seed %d: PositionAt(%d): %v", seed, end, err)
			}
			edits = append(edits, lsp318.TextEdit{
				Range:   lsp318.Range{Start: startPos, End: endPos},
				NewText: replacement,
			})
			cursor = end
		}
		expected.WriteString(text[cursor:])

		got, err := ApplyTextEdits(snap, edits)
		if err != nil {
			t.Fatalf("seed %d: ApplyTextEdits: %v", seed, err)
		}
		if got != expected.String() {
			t.Fatalf("seed %d: result %q, want %q (text %q)", seed, got, expected.String(), text)
		}

		// Position round-trip on every boundary in each encoding.
		for _, encoding := range []lsp318.PositionEncodingKind{
			lsp318.PositionEncodingKindUTF16,
			lsp318.PositionEncodingKindUTF8,
			lsp318.PositionEncodingKindUTF32,
		} {
			encoded := mustSnapshot(t, text, encoding)
			for _, boundary := range boundaries {
				p, err := encoded.PositionAt(boundary)
				if err != nil {
					t.Fatalf("seed %d: %s PositionAt(%d): %v", seed, encoding, boundary, err)
				}
				back, err := encoded.OffsetAt(p)
				if err != nil || back != boundary {
					t.Fatalf("seed %d: %s round trip %d -> %v -> %d, %v", seed, encoding, boundary, p, back, err)
				}
			}
		}
	}
}

func TestApplyTextEditsEncodingInvariantProperty(t *testing.T) {
	tokens := []string{"a", "é", "😀", "👩\u200d💻", "e\u0301", "中", "\n", "\r\n", "\r", "\t"}
	encodings := []lsp318.PositionEncodingKind{
		lsp318.PositionEncodingKindUTF8,
		lsp318.PositionEncodingKindUTF16,
		lsp318.PositionEncodingKindUTF32,
	}
	for seed := range uint64(16) {
		rng := rand.New(rand.NewPCG(seed, 0xed17))
		var original strings.Builder
		for range 4 + rng.IntN(16) {
			original.WriteString(tokens[rng.IntN(len(tokens))])
		}
		text := original.String()

		// Collect token boundaries once so every encoding addresses the same
		// logical spans.
		boundaries := []int{0}
		for offset := 0; offset < len(text); {
			next := -1
			for _, token := range tokens {
				if strings.HasPrefix(text[offset:], token) {
					next = offset + len(token)
					break
				}
			}
			if next < 0 {
				t.Fatalf("seed %d: no token at %d in %q", seed, offset, text)
			}
			offset = next
			boundaries = append(boundaries, offset)
		}

		type span struct {
			start int
			end   int
			index int
		}
		var spans []span
		cursor := 0
		for i := range rng.IntN(4) {
			startIdx := rng.IntN(len(boundaries))
			endIdx := startIdx + rng.IntN(len(boundaries)-startIdx)
			start, end := boundaries[startIdx], boundaries[endIdx]
			if start < cursor {
				continue
			}
			spans = append(spans, span{start: start, end: end, index: i})
			cursor = end
		}

		var want strings.Builder
		cursor = 0
		for _, s := range spans {
			want.WriteString(text[cursor:s.start])
			fmt.Fprintf(&want, "[%d]", s.index)
			cursor = s.end
		}
		want.WriteString(text[cursor:])

		for _, encoding := range encodings {
			snap := mustSnapshot(t, text, encoding)
			edits := make([]lsp318.TextEdit, 0, len(spans))
			for _, s := range spans {
				startPos, err := snap.PositionAt(s.start)
				if err != nil {
					t.Fatalf("seed %d: %s PositionAt(%d): %v", seed, encoding, s.start, err)
				}
				endPos, err := snap.PositionAt(s.end)
				if err != nil {
					t.Fatalf("seed %d: %s PositionAt(%d): %v", seed, encoding, s.end, err)
				}
				edits = append(edits, lsp318.TextEdit{
					Range:   lsp318.Range{Start: startPos, End: endPos},
					NewText: fmt.Sprintf("[%d]", s.index),
				})
			}
			got, err := ApplyTextEdits(snap, edits)
			if err != nil {
				t.Fatalf("seed %d: %s ApplyTextEdits: %v", seed, encoding, err)
			}
			if got != want.String() {
				t.Fatalf("seed %d: %s result %q, want %q (text %q)", seed, encoding, got, want.String(), text)
			}
		}
	}
}
