package document

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

// ErrInvalidPosition reports a position, character offset or byte offset that
// cannot be represented in the document's encoding.
var ErrInvalidPosition = errors.New("document: invalid position")

// ErrInvalidEncoding reports an unsupported LSP position encoding.
var ErrInvalidEncoding = errors.New("document: invalid position encoding")

// PositionError describes a position or offset that is out of range, splits a
// code point or surrogate pair, or points between the CR and LF of a CRLF pair.
type PositionError struct {
	Encoding  lsp318.PositionEncodingKind
	Reason    string
	Offset    int
	Line      uint32
	Character uint32
}

// Error returns a message naming the rejected position or offset and reason.
func (e *PositionError) Error() string {
	var target string
	switch {
	case e.Reason != "" && (e.Offset != 0 || e.Encoding == ""):
		target = e.Reason
	case e.Encoding != "":
		target = fmt.Sprintf("%s position %d:%d", e.Encoding, e.Line, e.Character)
	default:
		target = fmt.Sprintf("line %d", e.Line)
	}
	if e.Reason != "" && target != e.Reason {
		return fmt.Sprintf("document: invalid position %s: %s", target, e.Reason)
	}
	return "document: invalid position " + target
}

// Unwrap returns ErrInvalidPosition so errors.Is matches the sentinel.
func (e *PositionError) Unwrap() error { return ErrInvalidPosition }

// normalizeEncoding applies the LSP default of UTF-16 for an empty encoding
// and rejects unknown values.
func normalizeEncoding(encoding lsp318.PositionEncodingKind) (lsp318.PositionEncodingKind, error) {
	switch encoding {
	case "":
		return lsp318.PositionEncodingKindUTF16, nil
	case lsp318.PositionEncodingKindUTF8,
		lsp318.PositionEncodingKindUTF16,
		lsp318.PositionEncodingKindUTF32:
		return encoding, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidEncoding, encoding)
	}
}

// lineByteOffset converts a line-relative character offset in encoding to a
// line-relative UTF-8 byte offset. When clamp is true, a character past the
// line's end resolves to the line end; otherwise it is an error. A character
// inside a UTF-8 code point or a UTF-16 surrogate pair is always an error.
func lineByteOffset(content string, line uint32, character uint32, encoding lsp318.PositionEncodingKind, clamp bool) (int, error) {
	fail := func(reason string) (int, error) {
		return 0, &PositionError{
			Line:      line,
			Character: character,
			Encoding:  encoding,
			Reason:    reason,
		}
	}
	if encoding == lsp318.PositionEncodingKindUTF8 {
		if uint64(character) > uint64(len(content)) {
			if clamp {
				return len(content), nil
			}
			return fail("character past line end")
		}
		offset := int(character)
		if !isUTF8Boundary(content, offset) {
			return fail("character splits a UTF-8 code point")
		}
		return offset, nil
	}

	widthOf := func(r rune) uint32 {
		if encoding == lsp318.PositionEncodingKindUTF16 && r > 0xFFFF {
			return 2
		}
		return 1
	}

	var units uint32
	for i := 0; i < len(content); {
		if units == character {
			return i, nil
		}
		r, size := utf8.DecodeRuneInString(content[i:])
		width := widthOf(r)
		if uint64(character) < uint64(units)+uint64(width) {
			if width == 2 && character == units+1 {
				return fail("character falls inside a UTF-16 surrogate pair")
			}
			return fail("character is inside a code point")
		}
		units += width
		i += size
	}
	if units == character {
		return len(content), nil
	}
	if clamp {
		return len(content), nil
	}
	return fail("character past line end")
}

// isUTF8Boundary reports whether byte offset is on a code point boundary in
// content, counting each invalid byte as its own one-byte code point.
func isUTF8Boundary(content string, offset int) bool {
	if offset <= 0 || offset >= len(content) {
		return true
	}
	for i := 0; i < len(content); {
		if i == offset {
			return true
		}
		_, size := utf8.DecodeRuneInString(content[i:])
		if i+size > offset {
			return false
		}
		i += size
	}
	return true
}

// characterUnits counts encoding units in content, which must end on a code
// point boundary.
func characterUnits(content string, encoding lsp318.PositionEncodingKind) uint32 {
	switch encoding {
	case lsp318.PositionEncodingKindUTF8:
		return uint32(len(content)) //nolint:gosec // the text fits the LSP character range used by the caller.
	case lsp318.PositionEncodingKindUTF32:
		return uint32(utf8.RuneCountInString(content)) //nolint:gosec // the text fits the LSP character range used by the caller.
	default:
		var units uint32
		for i := 0; i < len(content); {
			r, size := utf8.DecodeRuneInString(content[i:])
			if r > 0xFFFF {
				units += 2
			} else {
				units++
			}
			i += size
		}
		return units
	}
}

// OffsetAt converts a protocol position to a UTF-8 byte offset, rejecting
// positions that are out of range or split a code point or surrogate pair.
func (s *Snapshot) OffsetAt(pos lsp318.Position) (int, error) {
	return s.offsetAt(pos, false)
}

// OffsetAtClamped converts a protocol position to a UTF-8 byte offset, clamping
// a character past the line's end to the line end. Positions on a missing line
// and positions that split a code point or surrogate pair are still errors.
func (s *Snapshot) OffsetAtClamped(pos lsp318.Position) (int, error) {
	return s.offsetAt(pos, true)
}

func (s *Snapshot) offsetAt(pos lsp318.Position, clamp bool) (int, error) {
	start, end, err := s.lines.LineOffsets(pos.Line)
	if err != nil {
		return 0, err
	}
	content := s.text[start:end]
	rel, err := lineByteOffset(content, pos.Line, pos.Character, s.encoding, clamp)
	if err != nil {
		return 0, err
	}
	return start + rel, nil
}

// PositionAt converts a UTF-8 byte offset to a protocol position in the
// snapshot's encoding. An offset inside a code point or between the CR and LF
// of a CRLF pair is a typed PositionError.
func (s *Snapshot) PositionAt(byteOffset int) (lsp318.Position, error) {
	if byteOffset < 0 || byteOffset > len(s.text) {
		return lsp318.Position{}, &PositionError{
			Offset:   byteOffset,
			Encoding: s.encoding,
			Reason:   "byte offset out of range",
		}
	}
	line, err := s.lines.ByteOffsetLine(byteOffset)
	if err != nil {
		return lsp318.Position{}, err
	}
	start, end, err := s.lines.LineOffsets(line)
	if err != nil {
		return lsp318.Position{}, err
	}
	if byteOffset > end {
		nextStart := s.lines.nextLineStart(int(line))
		if byteOffset < nextStart {
			return lsp318.Position{}, &PositionError{
				Line:     line,
				Offset:   byteOffset,
				Encoding: s.encoding,
				Reason:   "byte offset falls between the CR and LF of a CRLF pair",
			}
		}
	}
	// Walk the line content to byteOffset, reporting an offset that splits a
	// multi-byte code point.
	content := s.text[start:end]
	pos := byteOffset - start
	if pos > len(content) || !isUTF8Boundary(content, pos) {
		return lsp318.Position{}, &PositionError{
			Line:     line,
			Offset:   byteOffset,
			Encoding: s.encoding,
			Reason:   "byte offset falls inside a UTF-8 code point",
		}
	}
	return lsp318.Position{
		Line:      line,
		Character: characterUnits(content[:pos], s.encoding),
	}, nil
}

// PositionAtRuneOffset converts a Unicode code point offset in the whole text
// to a protocol position in the snapshot's encoding.
func (s *Snapshot) PositionAtRuneOffset(runeOffset int) (lsp318.Position, error) {
	if runeOffset < 0 {
		return lsp318.Position{}, &PositionError{
			Offset:   runeOffset,
			Encoding: s.encoding,
			Reason:   "rune offset out of range",
		}
	}
	if runeOffset == 0 {
		return s.PositionAt(0)
	}
	count := 0
	for i := 0; i < len(s.text); {
		_, size := utf8.DecodeRuneInString(s.text[i:])
		i += size
		count++
		if count == runeOffset {
			return s.PositionAt(i)
		}
	}
	if count == runeOffset {
		return s.PositionAt(len(s.text))
	}
	return lsp318.Position{}, &PositionError{
		Offset:   runeOffset,
		Encoding: s.encoding,
		Reason:   "rune offset out of range",
	}
}

// RuneOffsetAt converts a protocol position to a Unicode code point offset in
// the whole text.
func (s *Snapshot) RuneOffsetAt(pos lsp318.Position) (int, error) {
	byteOffset, err := s.OffsetAt(pos)
	if err != nil {
		return 0, err
	}
	return utf8.RuneCountInString(s.text[:byteOffset]), nil
}
