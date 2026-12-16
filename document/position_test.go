package document

import (
	"errors"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func mustSnapshot(t *testing.T, text string, encoding lsp318.PositionEncodingKind) *Snapshot {
	t.Helper()
	uri, err := ParseURI("file:///test/" + string(encoding) + ".txt")
	if err != nil {
		t.Fatalf("ParseURI: %v", err)
	}
	snap, err := NewSnapshot(uri, 1, text, encoding)
	if err != nil {
		t.Fatalf("NewSnapshot: %v", err)
	}
	return snap
}

func TestPositionEncodingConversions(t *testing.T) {
	text := "aé😀e\u0301\nx\r\n\nend"
	// Byte offsets of the rune boundaries on line 0:
	// a=0, é=1, 😀=3, e=7, combining acute=8, end=10.
	wants := map[lsp318.PositionEncodingKind][]struct {
		char   uint32
		offset int
	}{
		lsp318.PositionEncodingKindUTF8:  {{0, 0}, {1, 1}, {3, 3}, {7, 7}, {8, 8}, {10, 10}},
		lsp318.PositionEncodingKindUTF16: {{0, 0}, {1, 1}, {2, 3}, {4, 7}, {5, 8}, {6, 10}},
		lsp318.PositionEncodingKindUTF32: {{0, 0}, {1, 1}, {2, 3}, {3, 7}, {4, 8}, {5, 10}},
	}
	for encoding, cases := range wants {
		snap := mustSnapshot(t, text, encoding)
		for _, tc := range cases {
			pos := lsp318.Position{Line: 0, Character: tc.char}
			gotOffset, err := snap.OffsetAt(pos)
			if err != nil {
				t.Fatalf("%s OffsetAt(%v): %v", encoding, pos, err)
			}
			if gotOffset != tc.offset {
				t.Fatalf("%s OffsetAt(%v) = %d, want %d", encoding, pos, gotOffset, tc.offset)
			}
			gotPos, err := snap.PositionAt(tc.offset)
			if err != nil {
				t.Fatalf("%s PositionAt(%d): %v", encoding, tc.offset, err)
			}
			if gotPos != pos {
				t.Fatalf("%s PositionAt(%d) = %v, want %v", encoding, tc.offset, gotPos, pos)
			}
		}
		// Lines starting after LF, CRLF and LF: offsets 11, 14 and 15.
		lineCases := []struct {
			pos    lsp318.Position
			offset int
		}{
			{lsp318.Position{Line: 1, Character: 0}, 11},
			{lsp318.Position{Line: 1, Character: 1}, 12},
			{lsp318.Position{Line: 2, Character: 0}, 14},
			{lsp318.Position{Line: 3, Character: 0}, 15},
			{lsp318.Position{Line: 3, Character: 3}, 18},
		}
		for _, tc := range lineCases {
			gotOffset, err := snap.OffsetAt(tc.pos)
			if err != nil {
				t.Fatalf("%s OffsetAt(%v): %v", encoding, tc.pos, err)
			}
			if gotOffset != tc.offset {
				t.Fatalf("%s OffsetAt(%v) = %d, want %d", encoding, tc.pos, gotOffset, tc.offset)
			}
			gotPos, err := snap.PositionAt(tc.offset)
			if err != nil || gotPos != tc.pos {
				t.Fatalf("%s PositionAt(%d) = %v, %v, want %v", encoding, tc.offset, gotPos, err, tc.pos)
			}
		}
		gotPos, err := snap.PositionAt(len(text))
		if err != nil {
			t.Fatalf("%s PositionAt(end): %v", encoding, err)
		}
		if gotPos != (lsp318.Position{Line: 3, Character: 3}) {
			t.Fatalf("%s PositionAt(end) = %v", encoding, gotPos)
		}
	}
}

func TestPositionInvalidInsideCodePointAndSurrogate(t *testing.T) {
	text := "aé😀\nz"

	utf8Snap := mustSnapshot(t, text, lsp318.PositionEncodingKindUTF8)
	for _, character := range []uint32{2, 4, 5, 6} {
		_, err := utf8Snap.OffsetAt(lsp318.Position{Line: 0, Character: character})
		if !errors.Is(err, ErrInvalidPosition) {
			t.Fatalf("utf-8 character %d error = %v", character, err)
		}
		var posErr *PositionError
		var ok bool
		posErr, ok = errors.AsType[*PositionError](err)
		if !ok || posErr.Encoding != lsp318.PositionEncodingKindUTF8 || posErr.Reason == "" {
			t.Fatalf("utf-8 character %d error type = %#v", character, err)
		}
	}
	_, err := utf8Snap.PositionAt(2)
	if !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("byte offset inside é error = %v", err)
	}
	if _, ok := errors.AsType[*PositionError](err); !ok {
		t.Fatalf("PositionAt error type = %T", err)
	}

	utf16Snap := mustSnapshot(t, text, lsp318.PositionEncodingKindUTF16)
	// a is unit 0, é is unit 1, 😀 occupies units 2 and 3. Character 3 falls
	// between the high and low surrogate and must be rejected, not clamped.
	for _, clamp := range []bool{false, true} {
		var offsetErr error
		if clamp {
			_, offsetErr = utf16Snap.OffsetAtClamped(lsp318.Position{Line: 0, Character: 3})
		} else {
			_, offsetErr = utf16Snap.OffsetAt(lsp318.Position{Line: 0, Character: 3})
		}
		if !errors.Is(offsetErr, ErrInvalidPosition) {
			t.Fatalf("utf-16 surrogate split (clamp=%v) error = %v", clamp, offsetErr)
		}
		posErr, ok := errors.AsType[*PositionError](offsetErr)
		if !ok || !strings.Contains(posErr.Reason, "surrogate") {
			t.Fatalf("utf-16 error = %#v", offsetErr)
		}
	}
	offset, err := utf16Snap.OffsetAt(lsp318.Position{Line: 0, Character: 4})
	if err != nil || offset != 7 {
		t.Fatalf("utf-16 after emoji = %d, %v, want 7", offset, err)
	}
}

func TestPositionClampingAndOutOfRange(t *testing.T) {
	text := "hello\n\nend"
	for _, encoding := range []lsp318.PositionEncodingKind{
		lsp318.PositionEncodingKindUTF8,
		lsp318.PositionEncodingKindUTF16,
		lsp318.PositionEncodingKindUTF32,
	} {
		snap := mustSnapshot(t, text, encoding)
		pos := lsp318.Position{Line: 0, Character: 99}
		if _, err := snap.OffsetAt(pos); !errors.Is(err, ErrInvalidPosition) {
			t.Fatalf("%s strict past-end error = %v", encoding, err)
		}
		offset, err := snap.OffsetAtClamped(pos)
		if err != nil || offset != 5 {
			t.Fatalf("%s clamped offset = %d, %v, want 5", encoding, offset, err)
		}
		emptyLine := lsp318.Position{Line: 1, Character: 5}
		if _, emptyErr := snap.OffsetAt(emptyLine); !errors.Is(emptyErr, ErrInvalidPosition) {
			t.Fatalf("%s strict empty line error = %v", encoding, emptyErr)
		}
		offset, err = snap.OffsetAtClamped(emptyLine)
		if err != nil || offset != 6 {
			t.Fatalf("%s clamped empty line offset = %d, %v, want 6", encoding, offset, err)
		}
		outOfLine := lsp318.Position{Line: 9, Character: 0}
		if _, err := snap.OffsetAt(outOfLine); !errors.Is(err, ErrInvalidPosition) {
			t.Fatalf("%s line out of range error = %v", encoding, err)
		}
		if _, err := snap.OffsetAtClamped(outOfLine); !errors.Is(err, ErrInvalidPosition) {
			t.Fatalf("%s clamped line out of range error = %v", encoding, err)
		}
		if _, err := snap.PositionAt(-1); !errors.Is(err, ErrInvalidPosition) {
			t.Fatalf("%s PositionAt(-1) error = %v", encoding, err)
		}
		if _, err := snap.PositionAt(len(text) + 1); !errors.Is(err, ErrInvalidPosition) {
			t.Fatalf("%s PositionAt past end error = %v", encoding, err)
		}
	}
}

func TestPositionNeverBetweenCRLF(t *testing.T) {
	text := "a\r\nb"
	for _, encoding := range []lsp318.PositionEncodingKind{
		lsp318.PositionEncodingKindUTF8,
		lsp318.PositionEncodingKindUTF16,
		lsp318.PositionEncodingKindUTF32,
	} {
		snap := mustSnapshot(t, text, encoding)
		_, err := snap.PositionAt(2) // between \r and \n
		if !errors.Is(err, ErrInvalidPosition) {
			t.Fatalf("%s between CRLF error = %v", encoding, err)
		}
		posErr, ok := errors.AsType[*PositionError](err)
		if !ok || !strings.Contains(posErr.Reason, "CR and LF") {
			t.Fatalf("%s error = %#v", encoding, err)
		}
		// The character past the line content clamps to before the \r.
		offset, err := snap.OffsetAtClamped(lsp318.Position{Line: 0, Character: 5})
		if err != nil || offset != 1 {
			t.Fatalf("%s clamp CRLF = %d, %v, want 1", encoding, offset, err)
		}
		if _, err := snap.PositionAt(1); err != nil {
			t.Fatalf("%s PositionAt before CR: %v", encoding, err)
		}
		if _, err := snap.PositionAt(3); err != nil {
			t.Fatalf("%s PositionAt line start: %v", encoding, err)
		}
	}
}

func TestRuneOffsets(t *testing.T) {
	text := "aé😀\r\nz"
	snap := mustSnapshot(t, text, lsp318.PositionEncodingKindUTF16)
	runes := []struct {
		runeOffset int
		line       uint32
		char       uint32
	}{
		{0, 0, 0},
		{1, 0, 1},
		{2, 0, 2},
		{3, 0, 4},
	}
	for _, tc := range runes {
		pos, err := snap.PositionAtRuneOffset(tc.runeOffset)
		if err != nil {
			t.Fatalf("PositionAtRuneOffset(%d): %v", tc.runeOffset, err)
		}
		if pos.Line != tc.line || pos.Character != tc.char {
			t.Fatalf("PositionAtRuneOffset(%d) = %v, want %d:%d", tc.runeOffset, pos, tc.line, tc.char)
		}
		got, err := snap.RuneOffsetAt(pos)
		if err != nil || got != tc.runeOffset {
			t.Fatalf("RuneOffsetAt(%v) = %d, %v, want %d", pos, got, err, tc.runeOffset)
		}
	}
	// Rune offset 4 is the boundary between \r and \n, which no position may
	// occupy.
	if _, err := snap.PositionAtRuneOffset(4); !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("PositionAtRuneOffset(4) error = %v", err)
	}
	pos, err := snap.PositionAtRuneOffset(5)
	if err != nil || pos != (lsp318.Position{Line: 1, Character: 0}) {
		t.Fatalf("PositionAtRuneOffset(5) = %v, %v", pos, err)
	}
	if got, runeErr := snap.RuneOffsetAt(pos); runeErr != nil || got != 5 {
		t.Fatalf("RuneOffsetAt(line 1 start) = %d, %v", got, runeErr)
	}
	end, err := snap.PositionAtRuneOffset(6)
	if err != nil || end != (lsp318.Position{Line: 1, Character: 1}) {
		t.Fatalf("PositionAtRuneOffset(end) = %v, %v", end, err)
	}
	if _, err := snap.PositionAtRuneOffset(-1); !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("negative rune offset error = %v", err)
	}
	if _, err := snap.PositionAtRuneOffset(7); !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("past-end rune offset error = %v", err)
	}
}

func TestInvalidUTF8TextIsHandledAsSingleBytes(t *testing.T) {
	text := "a\xffb"
	for _, encoding := range []lsp318.PositionEncodingKind{
		lsp318.PositionEncodingKindUTF8,
		lsp318.PositionEncodingKindUTF16,
		lsp318.PositionEncodingKindUTF32,
	} {
		snap := mustSnapshot(t, text, encoding)
		for offset := range len(text) + 1 {
			pos, err := snap.PositionAt(offset)
			if err != nil {
				t.Fatalf("%s PositionAt(%d): %v", encoding, offset, err)
			}
			if pos.Character != uint32(offset) {
				t.Fatalf("%s PositionAt(%d).Character = %d", encoding, offset, pos.Character)
			}
			back, err := snap.OffsetAt(pos)
			if err != nil || back != offset {
				t.Fatalf("%s OffsetAt(PositionAt(%d)) = %d, %v", encoding, offset, back, err)
			}
			runes, err := snap.RuneOffsetAt(pos)
			if err != nil || runes != offset {
				t.Fatalf("%s RuneOffsetAt(%d) = %d, %v", encoding, offset, runes, err)
			}
			runePos, err := snap.PositionAtRuneOffset(offset)
			if err != nil || runePos != pos {
				t.Fatalf("%s PositionAtRuneOffset(%d) = %v, %v", encoding, offset, runePos, err)
			}
		}
	}
}

func TestSnapshotEncodingDefaultAndValidation(t *testing.T) {
	uri, err := ParseURI("file:///test.txt")
	if err != nil {
		t.Fatalf("ParseURI: %v", err)
	}
	snap, err := NewSnapshot(uri, 3, "abc", "")
	if err != nil {
		t.Fatalf("NewSnapshot default encoding: %v", err)
	}
	if snap.Encoding() != lsp318.PositionEncodingKindUTF16 {
		t.Fatalf("default encoding = %q, want utf-16", snap.Encoding())
	}
	if _, err := NewSnapshot(uri, 1, "abc", lsp318.PositionEncodingKind("utf-7")); !errors.Is(err, ErrInvalidEncoding) {
		t.Fatalf("bad encoding error = %v", err)
	}
	if _, err := NewSnapshot(URI{}, 1, "abc", ""); !errors.Is(err, ErrInvalidURI) {
		t.Fatalf("zero URI error = %v", err)
	}
}

func TestSnapshotAccessorsAndImmutability(t *testing.T) {
	uri, err := ParseURI("file:///immutable.txt")
	if err != nil {
		t.Fatalf("ParseURI: %v", err)
	}
	original := "first\nsecond"
	snap, err := NewSnapshot(uri, 7, original, lsp318.PositionEncodingKindUTF8)
	if err != nil {
		t.Fatalf("NewSnapshot: %v", err)
	}
	if snap.URI() != uri || !snap.URI().Equal(uri) {
		t.Fatalf("URI = %v", snap.URI())
	}
	if snap.Version() != 7 || snap.Text() != original {
		t.Fatalf("Version=%d Text=%q", snap.Version(), snap.Text())
	}
	if snap.Lines().LineCount() != 2 {
		t.Fatalf("LineCount = %d", snap.Lines().LineCount())
	}
	// A snapshot is immutable: creating a later snapshot and reading the
	// original's line index and text leaves the original untouched.
	later, err := NewSnapshot(uri, 8, "changed\ncontent\nmore", lsp318.PositionEncodingKindUTF8)
	if err != nil {
		t.Fatalf("NewSnapshot later: %v", err)
	}
	if later.Version() != 8 || later.Lines().LineCount() != 3 {
		t.Fatalf("later snapshot version=%d lines=%d", later.Version(), later.Lines().LineCount())
	}
	if snap.Version() != 7 || snap.Text() != original || snap.Lines().LineCount() != 2 {
		t.Fatalf("original snapshot changed: version=%d text=%q lines=%d", snap.Version(), snap.Text(), snap.Lines().LineCount())
	}
	if got, err := snap.PositionAt(0); err != nil || got != (lsp318.Position{}) {
		t.Fatalf("PositionAt(0) = %v, %v", got, err)
	}
}

func TestPositionRoundTripProperty(t *testing.T) {
	tokens := []string{"a", "b", "é", "😀", "e\u0301", "👩\u200d💻", "\n", "\r", "\r\n", "\t", " "}
	rng := rand.New(rand.NewSource(20261215))
	encodings := []lsp318.PositionEncodingKind{
		lsp318.PositionEncodingKindUTF8,
		lsp318.PositionEncodingKindUTF16,
		lsp318.PositionEncodingKindUTF32,
	}
	for iter := range 200 {
		var b strings.Builder
		for range rng.Intn(12) {
			b.WriteString(tokens[rng.Intn(len(tokens))])
		}
		text := b.String()
		snaps := make([]*Snapshot, len(encodings))
		for i, encoding := range encodings {
			snaps[i] = mustSnapshot(t, text, encoding)
		}
		for offset := 0; offset <= len(text); {
			next := offset + 1
			if offset < len(text) {
				_, size := utf8.DecodeRuneInString(text[offset:])
				next = offset + size
			}
			betweenCRLF := offset < len(text) && offset > 0 && text[offset-1] == '\r' && text[offset] == '\n'
			if betweenCRLF {
				for _, snap := range snaps {
					if _, err := snap.PositionAt(offset); !errors.Is(err, ErrInvalidPosition) {
						t.Fatalf("iter %d: PositionAt(%d) in %q error = %v, want invalid", iter, offset, text, err)
					}
				}
			} else {
				var sharedLine uint32
				for i, snap := range snaps {
					pos, err := snap.PositionAt(offset)
					if err != nil {
						t.Fatalf("iter %d: %s PositionAt(%d) in %q: %v", iter, encodings[i], offset, text, err)
					}
					if i == 0 {
						sharedLine = pos.Line
					} else if pos.Line != sharedLine {
						t.Fatalf("iter %d: encodings disagree on line at %d in %q", iter, offset, text)
					}
					back, err := snap.OffsetAt(pos)
					if err != nil || back != offset {
						t.Fatalf("iter %d: %s OffsetAt(PositionAt(%d)) = %d, %v in %q", iter, encodings[i], offset, back, err, text)
					}
					runeOffset, err := snap.RuneOffsetAt(pos)
					if err != nil {
						t.Fatalf("iter %d: RuneOffsetAt: %v", iter, err)
					}
					runePos, err := snap.PositionAtRuneOffset(runeOffset)
					if err != nil || runePos != pos {
						t.Fatalf("iter %d: %s rune round-trip %v -> %d -> %v, %v in %q", iter, encodings[i], pos, runeOffset, runePos, err, text)
					}
				}
			}
			offset = next
		}
	}
}
