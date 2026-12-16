package document

import (
	"errors"
	"testing"
)

func TestLineIndexTerminators(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		starts []int
		ends   []int
	}{
		{name: "empty", text: "", starts: []int{0}, ends: []int{0}},
		{name: "single", text: "abc", starts: []int{0}, ends: []int{3}},
		{name: "lf", text: "a\nb", starts: []int{0, 2}, ends: []int{1, 3}},
		{name: "crlf", text: "a\r\nb", starts: []int{0, 3}, ends: []int{1, 4}},
		{name: "cr", text: "a\rb", starts: []int{0, 2}, ends: []int{1, 3}},
		{name: "trailing lf", text: "a\n", starts: []int{0, 2}, ends: []int{1, 2}},
		{name: "trailing crlf", text: "a\r\n", starts: []int{0, 3}, ends: []int{1, 3}},
		{name: "trailing cr", text: "a\r", starts: []int{0, 2}, ends: []int{1, 2}},
		{name: "empty lines", text: "\n\n", starts: []int{0, 1, 2}, ends: []int{0, 1, 2}},
		{name: "mixed", text: "a\r\nb\rc\nd", starts: []int{0, 3, 5, 7}, ends: []int{1, 4, 6, 8}},
		{name: "cr then lf split", text: "\r\n\r", starts: []int{0, 2, 3}, ends: []int{0, 2, 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ix := NewLineIndex(tt.text)
			if ix.LineCount() != len(tt.starts) {
				t.Fatalf("LineCount = %d, want %d", ix.LineCount(), len(tt.starts))
			}
			for line := range tt.starts {
				start, err := ix.LineStart(uint32(line))
				if err != nil {
					t.Fatalf("LineStart(%d): %v", line, err)
				}
				end, err := ix.LineEnd(uint32(line))
				if err != nil {
					t.Fatalf("LineEnd(%d): %v", line, err)
				}
				s, e, err := ix.LineOffsets(uint32(line))
				if err != nil || s != start || e != end {
					t.Fatalf("LineOffsets(%d) = %d,%d,%v", line, s, e, err)
				}
				if start != tt.starts[line] || end != tt.ends[line] {
					t.Fatalf("line %d = [%d,%d), want [%d,%d)", line, start, end, tt.starts[line], tt.ends[line])
				}
			}
			_, err := ix.LineStart(uint32(len(tt.starts)))
			if !errors.Is(err, ErrInvalidPosition) {
				t.Fatalf("out of range LineStart error = %v", err)
			}
			if _, ok := errors.AsType[*PositionError](err); !ok {
				t.Fatalf("error is %T, want *PositionError", err)
			}
		})
	}
}

func TestLineIndexByteOffsetLine(t *testing.T) {
	text := "ab\r\ncd\nef"
	ix := NewLineIndex(text)
	wants := []struct {
		offset int
		line   uint32
	}{
		{0, 0}, {1, 0}, {2, 0}, {3, 0}, {4, 1}, {5, 1}, {6, 1}, {7, 2}, {8, 2}, {9, 2},
	}
	for _, want := range wants {
		line, err := ix.ByteOffsetLine(want.offset)
		if err != nil {
			t.Fatalf("ByteOffsetLine(%d): %v", want.offset, err)
		}
		if line != want.line {
			t.Fatalf("ByteOffsetLine(%d) = %d, want %d", want.offset, line, want.line)
		}
	}
	if _, err := ix.ByteOffsetLine(-1); !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("ByteOffsetLine(-1) error = %v", err)
	}
	if _, err := ix.ByteOffsetLine(len(text) + 1); !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("ByteOffsetLine past end error = %v", err)
	}
}
