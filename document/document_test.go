package document

import (
	"errors"
	"sync"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func pos(line, character uint32) lsp318.Position {
	return lsp318.Position{Line: line, Character: character}
}

func TestRangeValidation(t *testing.T) {
	text := "aé😀\nend\r\n"
	snap := mustSnapshot(t, text, lsp318.PositionEncodingKindUTF16)
	if snap.Lines().LineCount() != 3 {
		t.Fatalf("LineCount = %d, want 3 (trailing terminator creates empty line)", snap.Lines().LineCount())
	}
	valid := []lsp318.Range{
		{Start: pos(0, 0), End: pos(0, 4)},
		{Start: pos(0, 1), End: pos(0, 4)},
		{Start: pos(0, 4), End: pos(0, 4)},
		{Start: pos(0, 4), End: pos(1, 3)},
		{Start: pos(2, 0), End: pos(2, 0)}, // empty range at document end
	}
	for _, r := range valid {
		if err := snap.ValidateRange(r); err != nil {
			t.Fatalf("ValidateRange(%v): %v", r, err)
		}
		start, end, err := snap.RangeOffsets(r)
		if err != nil || end < start {
			t.Fatalf("RangeOffsets(%v) = %d,%d,%v", r, start, end, err)
		}
	}

	inverted := []lsp318.Range{
		{Start: pos(0, 2), End: pos(0, 1)},
		{Start: pos(1, 0), End: pos(0, 4)},
	}
	for _, r := range inverted {
		err := snap.ValidateRange(r)
		if !errors.Is(err, ErrInvalidRange) {
			t.Fatalf("ValidateRange(%v) error = %v, want ErrInvalidRange", r, err)
		}
		rangeErr, ok := errors.AsType[*RangeError](err)
		if !ok || rangeErr.Start != r.Start || rangeErr.End != r.End || rangeErr.Reason == "" {
			t.Fatalf("inverted range error = %#v", err)
		}
	}

	outOfLine := []lsp318.Range{
		{Start: pos(9, 0), End: pos(9, 1)},
		{Start: pos(0, 0), End: pos(3, 0)},
	}
	for _, r := range outOfLine {
		err := snap.ValidateRange(r)
		if !errors.Is(err, ErrInvalidRange) || !errors.Is(err, ErrInvalidPosition) {
			t.Fatalf("ValidateRange(%v) error = %v", r, err)
		}
		if _, ok := errors.AsType[*RangeError](err); !ok {
			t.Fatalf("error type = %T, want *RangeError", err)
		}
	}

	// UTF-16 character 3 falls inside the emoji surrogate pair.
	splitSurrogate := lsp318.Range{Start: pos(0, 2), End: pos(0, 3)}
	if err := snap.ValidateRange(splitSurrogate); !errors.Is(err, ErrInvalidRange) || !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("split surrogate error = %v", err)
	}

	clamped := lsp318.Range{Start: pos(1, 99), End: pos(2, 0)}
	if err := snap.ValidateRange(clamped); !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("strict clamped range error = %v", err)
	}
	if err := snap.ValidateRangeClamped(clamped); err != nil {
		t.Fatalf("ValidateRangeClamped: %v", err)
	}
	normalized, err := snap.NormalizeRange(clamped)
	if err != nil {
		t.Fatalf("NormalizeRange: %v", err)
	}
	if normalized.Start != pos(1, 3) || normalized.End != pos(2, 0) {
		t.Fatalf("NormalizeRange = %v, want {1:3}-{2:0}", normalized)
	}
	if err := snap.ValidateRangeClamped(lsp318.Range{Start: pos(0, 99), End: pos(0, 5)}); !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("inverted raw range clamped error = %v", err)
	}
}

func TestRangeOffsetsAndContainment(t *testing.T) {
	text := "ab\ncdé"
	snap := mustSnapshot(t, text, lsp318.PositionEncodingKindUTF8)
	r := lsp318.Range{Start: pos(0, 1), End: pos(1, 4)}
	start, end, err := snap.RangeOffsets(r)
	if err != nil {
		t.Fatalf("RangeOffsets: %v", err)
	}
	if start != 1 || end != len(text) {
		t.Fatalf("RangeOffsets = %d,%d, want 1,%d", start, end, len(text))
	}
	if compare := ComparePositions(pos(0, 1), pos(0, 2)); compare >= 0 {
		t.Fatalf("ComparePositions same line = %d", compare)
	}
	if compare := ComparePositions(pos(1, 0), pos(0, 9)); compare <= 0 {
		t.Fatalf("ComparePositions line order = %d", compare)
	}
	if compare := ComparePositions(pos(0, 1), pos(0, 1)); compare != 0 {
		t.Fatalf("ComparePositions equal = %d", compare)
	}
	outer := lsp318.Range{Start: pos(0, 0), End: pos(1, 4)}
	inner := lsp318.Range{Start: pos(0, 1), End: pos(1, 2)}
	contains, err := snap.ContainsRange(outer, inner)
	if err != nil || !contains {
		t.Fatalf("ContainsRange outer,inner = %v, %v", contains, err)
	}
	contains, err = snap.ContainsRange(inner, outer)
	if err != nil || contains {
		t.Fatalf("ContainsRange inner,outer = %v, %v", contains, err)
	}
	if _, err := snap.ContainsRange(outer, lsp318.Range{Start: pos(5, 0), End: pos(5, 0)}); !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("ContainsRange invalid inner error = %v", err)
	}
}

func TestSnapshotConcurrentReads(t *testing.T) {
	text := "αβ😀\r\nline two\nline three"
	snap := mustSnapshot(t, text, lsp318.PositionEncodingKindUTF16)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				offset, err := snap.OffsetAt(lsp318.Position{Line: 0, Character: 1})
				if err != nil {
					t.Errorf("OffsetAt: %v", err)
					return
				}
				got, err := snap.PositionAt(offset)
				if err != nil || got != (lsp318.Position{Line: 0, Character: 1}) {
					t.Errorf("PositionAt = %v, %v", got, err)
					return
				}
				if snap.Lines().LineCount() != 3 {
					t.Errorf("LineCount = %d", snap.Lines().LineCount())
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestNewSnapshotRejectsZeroURI(t *testing.T) {
	if _, err := NewSnapshot(URI{}, 0, "", ""); !errors.Is(err, ErrInvalidURI) {
		t.Fatalf("NewSnapshot zero URI error = %v", err)
	}
}
