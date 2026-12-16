package document

import (
	"errors"
	"fmt"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

// ErrInvalidRange reports an inverted range or one that refers outside the
// document.
var ErrInvalidRange = errors.New("document: invalid range")

// RangeError describes why an LSP Range was rejected. Cause, when set, is the
// underlying position error.
type RangeError struct {
	Cause  error
	Reason string
	Start  lsp318.Position
	End    lsp318.Position
}

// Error returns a message naming the rejected range and reason.
func (e *RangeError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("document: invalid range %d:%d-%d:%d: %s: %v",
			e.Start.Line, e.Start.Character, e.End.Line, e.End.Character, e.Reason, e.Cause)
	}
	return fmt.Sprintf("document: invalid range %d:%d-%d:%d: %s",
		e.Start.Line, e.Start.Character, e.End.Line, e.End.Character, e.Reason)
}

// Unwrap returns the underlying position error when present.
func (e *RangeError) Unwrap() error { return e.Cause }

// Is matches ErrInvalidRange and any sentinel carried by Cause.
func (e *RangeError) Is(target error) bool {
	if target == ErrInvalidRange {
		return true
	}
	return e.Cause != nil && errors.Is(e.Cause, target)
}

// ComparePositions orders two positions by line and then character.
func ComparePositions(a, b lsp318.Position) int {
	switch {
	case a.Line < b.Line:
		return -1
	case a.Line > b.Line:
		return 1
	case a.Character < b.Character:
		return -1
	case a.Character > b.Character:
		return 1
	default:
		return 0
	}
}

// ValidateRange reports whether r is a valid non-inverted range in the
// snapshot under strict position rules.
func (s *Snapshot) ValidateRange(r lsp318.Range) error {
	_, _, err := s.RangeOffsets(r)
	return err
}

// ValidateRangeClamped reports whether r is a valid non-inverted range after
// clamping characters past a line's end to the line end.
func (s *Snapshot) ValidateRangeClamped(r lsp318.Range) error {
	_, _, err := s.RangeOffsetsClamped(r)
	return err
}

// RangeOffsets validates r strictly and returns its half-open UTF-8 byte
// offsets. An empty range at the end of the document is valid.
func (s *Snapshot) RangeOffsets(r lsp318.Range) (start, end int, err error) {
	return s.rangeOffsets(r, false)
}

// RangeOffsetsClamped validates r with protocol-facing clamping and returns its
// half-open UTF-8 byte offsets. An inverted range is still an error.
func (s *Snapshot) RangeOffsetsClamped(r lsp318.Range) (start, end int, err error) {
	return s.rangeOffsets(r, true)
}

func (s *Snapshot) rangeOffsets(r lsp318.Range, clamp bool) (start, end int, err error) {
	if ComparePositions(r.End, r.Start) < 0 {
		return 0, 0, &RangeError{Start: r.Start, End: r.End, Reason: "end before start"}
	}
	offset := s.OffsetAt
	if clamp {
		offset = s.OffsetAtClamped
	}
	start, err = offset(r.Start)
	if err != nil {
		return 0, 0, &RangeError{Start: r.Start, End: r.End, Reason: "invalid start position", Cause: err}
	}
	end, err = offset(r.End)
	if err != nil {
		return 0, 0, &RangeError{Start: r.Start, End: r.End, Reason: "invalid end position", Cause: err}
	}
	if end < start {
		return 0, 0, &RangeError{Start: r.Start, End: r.End, Reason: "end before start"}
	}
	return start, end, nil
}

// NormalizeRange clamps r to the snapshot's bounds and returns the equivalent
// range expressed in the snapshot's encoding. Inverted ranges are errors.
func (s *Snapshot) NormalizeRange(r lsp318.Range) (lsp318.Range, error) {
	start, end, err := s.RangeOffsetsClamped(r)
	if err != nil {
		return lsp318.Range{}, err
	}
	startPos, err := s.PositionAt(start)
	if err != nil {
		return lsp318.Range{}, err
	}
	endPos, err := s.PositionAt(end)
	if err != nil {
		return lsp318.Range{}, err
	}
	return lsp318.Range{Start: startPos, End: endPos}, nil
}

// ContainsRange reports whether outer covers inner using the snapshot's offset
// model. Both ranges must be valid under strict range validation.
func (s *Snapshot) ContainsRange(outer, inner lsp318.Range) (bool, error) {
	outerStart, outerEnd, err := s.RangeOffsets(outer)
	if err != nil {
		return false, err
	}
	innerStart, innerEnd, err := s.RangeOffsets(inner)
	if err != nil {
		return false, err
	}
	return outerStart <= innerStart && innerEnd <= outerEnd, nil
}
