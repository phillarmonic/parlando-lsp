package document

import "fmt"

// LineIndex records the UTF-8 byte offsets of every line in a document. It
// recognizes "\n", "\r\n" and lone "\r" terminators, and a trailing terminator
// creates an empty final line. A LineIndex is immutable.
type LineIndex struct {
	starts []int
	ends   []int
	length int
}

// NewLineIndex builds a line index for text.
func NewLineIndex(text string) LineIndex {
	starts := []int{0}
	ends := make([]int, 0, 4)
	for i := 0; i < len(text); {
		switch text[i] {
		case '\r':
			ends = append(ends, i)
			if i+1 < len(text) && text[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			starts = append(starts, i)
		case '\n':
			ends = append(ends, i)
			i++
			starts = append(starts, i)
		default:
			i++
		}
	}
	ends = append(ends, len(text))
	return LineIndex{starts: starts, ends: ends, length: len(text)}
}

// LineCount returns the number of lines. An empty document has one empty line.
func (ix LineIndex) LineCount() int { return len(ix.starts) }

// LineStart returns the byte offset where line begins.
func (ix LineIndex) LineStart(line uint32) (int, error) {
	if uint64(line) >= uint64(len(ix.starts)) {
		return 0, ix.lineError(line)
	}
	return ix.starts[line], nil
}

// LineEnd returns the byte offset where line's content ends, before its line
// terminator.
func (ix LineIndex) LineEnd(line uint32) (int, error) {
	if uint64(line) >= uint64(len(ix.ends)) {
		return 0, ix.lineError(line)
	}
	return ix.ends[line], nil
}

// LineOffsets returns the start and content-end byte offsets of line.
func (ix LineIndex) LineOffsets(line uint32) (start, end int, err error) {
	if uint64(line) >= uint64(len(ix.starts)) {
		return 0, 0, ix.lineError(line)
	}
	return ix.starts[line], ix.ends[line], nil
}

// ByteOffsetLine returns the line containing byteOffset.
func (ix LineIndex) ByteOffsetLine(byteOffset int) (uint32, error) {
	if byteOffset < 0 || byteOffset > ix.length {
		return 0, &PositionError{Offset: byteOffset, Reason: "byte offset out of range"}
	}
	// Find the last line whose start is at or before byteOffset.
	low, high := 0, len(ix.starts)
	for low < high {
		mid := low + (high-low)/2
		if ix.starts[mid] <= byteOffset {
			low = mid + 1
		} else {
			high = mid
		}
	}
	line := max(low-1, 0)
	return uint32(line), nil
}

func (ix LineIndex) lineError(line uint32) error {
	return &PositionError{Line: line, Reason: fmt.Sprintf("line %d out of range for %d lines", line, len(ix.starts))}
}

func (ix LineIndex) nextLineStart(line int) int {
	if line+1 >= len(ix.starts) {
		return ix.length
	}
	return ix.starts[line+1]
}
