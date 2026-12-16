package jsonrpc

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// DefaultMaxFrameBytes is the default maximum body size accepted by a
// FrameReader (64 MiB).
const DefaultMaxFrameBytes = 64 << 20

const maxHeaderLineBytes = 8 * 1024

// FrameError reports a Content-Length framing violation with the zero-based
// byte offset in the input stream where the problem was detected.
type FrameError struct {
	Err    error
	Reason string
	Offset int64
}

// Error describes the framing violation and its stream offset.
func (e *FrameError) Error() string {
	if e == nil {
		return "jsonrpc: frame error"
	}
	if e.Err != nil {
		return fmt.Sprintf("jsonrpc: frame error at byte offset %d: %s: %v", e.Offset, e.Reason, e.Err)
	}
	return fmt.Sprintf("jsonrpc: frame error at byte offset %d: %s", e.Offset, e.Reason)
}

// Unwrap returns the underlying read error, if any.
func (e *FrameError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// FrameReader reads Content-Length framed JSON-RPC messages from an
// io.Reader. A FrameReader owns its stream position and is not safe for
// concurrent reads.
type FrameReader struct {
	br            *bufio.Reader
	offset        int64
	MaxFrameBytes int
}

// NewFrameReader wraps r with a reader that accepts Content-Length frames. The
// default body limit is DefaultMaxFrameBytes; set MaxFrameBytes before reading
// to change it.
func NewFrameReader(r io.Reader) *FrameReader {
	if r == nil {
		r = bytes.NewReader(nil)
	}
	return &FrameReader{
		br:            bufio.NewReader(r),
		MaxFrameBytes: DefaultMaxFrameBytes,
	}
}

// ReadFrame reads and returns the body of the next frame. It returns io.EOF
// when the input ends cleanly at a frame boundary. Any other failure is a
// *FrameError carrying the stream byte offset.
func (fr *FrameReader) ReadFrame() ([]byte, error) {
	if fr == nil || fr.br == nil {
		return nil, &FrameError{Offset: 0, Reason: "frame reader is not initialized"}
	}

	var (
		contentLength   int64
		haveLength      bool
		haveContentType bool
		lengthOffset    int64
		sawHeaderLine   bool
	)

	for firstLine := true; ; firstLine = false {
		line, lineStart, cleanEOF, err := fr.readLine(firstLine)
		if err != nil {
			return nil, err
		}
		if cleanEOF {
			return nil, io.EOF
		}
		if len(line) == 0 {
			if !sawHeaderLine {
				return nil, &FrameError{Offset: lineStart, Reason: "missing Content-Length header"}
			}
			break
		}
		sawHeaderLine = true
		if len(line) > maxHeaderLineBytes {
			return nil, &FrameError{Offset: lineStart, Reason: "frame header line is too long"}
		}

		name, value, valueOffset, parseErr := parseHeaderLine(line, lineStart)
		if parseErr != nil {
			return nil, parseErr
		}
		switch strings.ToLower(name) {
		case "content-length":
			if haveLength {
				return nil, &FrameError{Offset: lineStart, Reason: "duplicate Content-Length header"}
			}
			length, lenErr := parseContentLength(value, valueOffset)
			if lenErr != nil {
				return nil, lenErr
			}
			contentLength = length
			lengthOffset = valueOffset
			haveLength = true
		case "content-type":
			if haveContentType {
				return nil, &FrameError{Offset: lineStart, Reason: "duplicate Content-Type header"}
			}
			if ctErr := validateContentType(value, valueOffset); ctErr != nil {
				return nil, ctErr
			}
			haveContentType = true
		default:
			// Unknown headers are ignored by the framing layer.
		}
	}
	if !haveLength {
		return nil, &FrameError{Offset: fr.offset, Reason: "missing Content-Length header"}
	}

	limit := fr.MaxFrameBytes
	if limit <= 0 {
		limit = DefaultMaxFrameBytes
	}
	if contentLength > int64(limit) {
		return nil, &FrameError{
			Offset: lengthOffset,
			Reason: fmt.Sprintf("frame body length %d exceeds MaxFrameBytes %d", contentLength, limit),
		}
	}

	bodyStart := fr.offset
	body := make([]byte, int(contentLength))
	if contentLength > 0 {
		n, readErr := io.ReadFull(fr.br, body)
		fr.offset += int64(n)
		if readErr != nil {
			if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
				readErr = io.ErrUnexpectedEOF
			}
			return nil, &FrameError{Offset: fr.offset, Reason: "truncated frame body", Err: readErr}
		}
	}
	if idx := firstInvalidUTF8(body); idx >= 0 {
		return nil, &FrameError{
			Offset: bodyStart + int64(idx),
			Reason: "frame body is not valid UTF-8",
		}
	}
	return body, nil
}

// readLine reads one CRLF-terminated line. The returned bytes exclude the
// trailing CRLF. cleanEOF is true only when EOF arrives before any header byte.
func (fr *FrameReader) readLine(firstLine bool) (line []byte, lineStart int64, cleanEOF bool, err error) {
	lineStart = fr.offset
	for {
		b, readErr := fr.br.ReadByte()
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if len(line) == 0 && firstLine {
					return nil, lineStart, true, nil
				}
				return nil, lineStart, false, &FrameError{Offset: fr.offset, Reason: "truncated frame header", Err: io.ErrUnexpectedEOF}
			}
			return nil, lineStart, false, &FrameError{Offset: fr.offset, Reason: "read frame header", Err: readErr}
		}
		pos := fr.offset
		fr.offset++
		line = append(line, b)
		if b == '\n' {
			if len(line) < 2 || line[len(line)-2] != '\r' {
				return nil, lineStart, false, &FrameError{Offset: pos, Reason: "header line must end with CRLF"}
			}
			return line[:len(line)-2], lineStart, false, nil
		}
		if len(line) > maxHeaderLineBytes+2 {
			return nil, lineStart, false, &FrameError{Offset: lineStart, Reason: "frame header line is too long"}
		}
	}
}

func parseHeaderLine(line []byte, lineStart int64) (name, value string, valueOffset int64, err error) {
	colon := bytes.IndexByte(line, ':')
	if colon < 0 {
		return "", "", 0, &FrameError{Offset: lineStart, Reason: "malformed header line: missing colon"}
	}
	if colon == 0 {
		return "", "", 0, &FrameError{Offset: lineStart, Reason: "malformed header line: empty name"}
	}
	for i := range colon {
		if !isTokenByte(line[i]) {
			return "", "", 0, &FrameError{Offset: lineStart + int64(i), Reason: "malformed header name"}
		}
	}
	valueStart := len(line)
	for i := colon + 1; i < len(line); i++ {
		if line[i] != ' ' && line[i] != '\t' {
			valueStart = i
			break
		}
	}
	valueEnd := len(line)
	for valueEnd > valueStart && (line[valueEnd-1] == ' ' || line[valueEnd-1] == '\t') {
		valueEnd--
	}
	for i := colon + 1; i < len(line); i++ {
		if line[i] < 0x20 && line[i] != '\t' {
			return "", "", 0, &FrameError{Offset: lineStart + int64(i), Reason: "malformed header value"}
		}
		if line[i] == 0x7f || line[i] >= 0x80 {
			return "", "", 0, &FrameError{Offset: lineStart + int64(i), Reason: "malformed header value"}
		}
	}
	return string(line[:colon]), string(line[valueStart:valueEnd]), lineStart + int64(valueStart), nil
}

func parseContentLength(value string, valueOffset int64) (int64, error) {
	if value == "" {
		return 0, &FrameError{Offset: valueOffset, Reason: "Content-Length is empty"}
	}
	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return 0, &FrameError{
				Offset: valueOffset + int64(i),
				Reason: "Content-Length must be a non-negative decimal integer",
			}
		}
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, &FrameError{Offset: valueOffset, Reason: "Content-Length is out of range", Err: err}
	}
	return n, nil
}

func validateContentType(value string, valueOffset int64) error {
	if value == "" {
		return &FrameError{Offset: valueOffset, Reason: "Content-Type is empty"}
	}
	parts := strings.Split(value, ";")
	mediaType := strings.TrimSpace(parts[0])
	if mediaType == "" {
		return &FrameError{Offset: valueOffset, Reason: "Content-Type is missing a media type"}
	}
	for i, part := range parts[1:] {
		param := strings.TrimSpace(part)
		if param == "" {
			return &FrameError{Offset: valueOffset, Reason: "Content-Type has an empty parameter"}
		}
		key, val, ok := strings.Cut(param, "=")
		if !ok {
			return &FrameError{Offset: valueOffset, Reason: "malformed Content-Type parameter"}
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if key == "" || val == "" {
			return &FrameError{Offset: valueOffset, Reason: "malformed Content-Type parameter"}
		}
		if strings.EqualFold(key, "charset") {
			val = strings.Trim(val, "\"")
			if !strings.EqualFold(val, "utf-8") && !strings.EqualFold(val, "utf8") {
				return &FrameError{
					Offset: valueOffset,
					Reason: fmt.Sprintf("Content-Type charset %q is not utf-8 (parameter %d)", val, i+1),
				}
			}
		}
	}
	return nil
}

func firstInvalidUTF8(body []byte) int {
	for i := 0; i < len(body); {
		if body[i] < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRune(body[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return -1
}

func isTokenByte(b byte) bool {
	if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' {
		return true
	}
	switch b {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	default:
		return false
	}
}

// FrameWriter writes Content-Length framed messages to an io.Writer. Writes
// are serialized so concurrent calls never interleave frame bytes.
type FrameWriter struct {
	w  io.Writer
	mu sync.Mutex
}

// NewFrameWriter wraps w with a writer that emits canonical Content-Length
// frames and flushes after every frame when w provides Flush() error.
func NewFrameWriter(w io.Writer) *FrameWriter {
	return &FrameWriter{w: w}
}

// WriteFrame writes one frame with a decimal Content-Length header, CRLF line
// endings and the exact body bytes. The body must be valid UTF-8.
func (fw *FrameWriter) WriteFrame(body []byte) error {
	if fw == nil || fw.w == nil {
		return errors.New("jsonrpc: frame writer is not initialized")
	}
	if !utf8.Valid(body) {
		return errors.New("jsonrpc: frame body is not valid UTF-8")
	}
	header := make([]byte, 0, 32)
	header = append(header, "Content-Length: "...)
	header = strconv.AppendInt(header, int64(len(body)), 10)
	header = append(header, "\r\n\r\n"...)

	fw.mu.Lock()
	defer fw.mu.Unlock()

	if err := writeAll(fw.w, header); err != nil {
		return fmt.Errorf("jsonrpc: write frame header: %w", err)
	}
	if err := writeAll(fw.w, body); err != nil {
		return fmt.Errorf("jsonrpc: write frame body: %w", err)
	}
	if flusher, ok := fw.w.(interface{ Flush() error }); ok {
		if err := flusher.Flush(); err != nil {
			return fmt.Errorf("jsonrpc: flush frame: %w", err)
		}
	}
	return nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}
