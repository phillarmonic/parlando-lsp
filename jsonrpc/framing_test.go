package jsonrpc

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func frameBytes(body string) []byte {
	return []byte(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body))
}

func TestFrameWriterCanonicalAndFlush(t *testing.T) {
	t.Parallel()

	var stream bytes.Buffer
	buffered := bufio.NewWriter(&stream)
	writer := NewFrameWriter(buffered)

	body := `{"jsonrpc":"2.0","method":"héllo 😀"}`
	if err := writer.WriteFrame([]byte(body)); err != nil {
		t.Fatalf("WriteFrame() error = %v", err)
	}
	if buffered.Buffered() != 0 {
		t.Fatalf("buffered bytes after WriteFrame = %d, want 0 (flushed)", buffered.Buffered())
	}
	want := fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
	if stream.String() != want {
		t.Fatalf("frame = %q, want %q", stream.String(), want)
	}

	if err := writer.WriteFrame([]byte(`{}`)); err != nil {
		t.Fatalf("second WriteFrame() error = %v", err)
	}
	want += "Content-Length: 2\r\n\r\n{}"
	if stream.String() != want {
		t.Fatalf("two frames = %q, want %q", stream.String(), want)
	}
}

func TestFrameWriterValidationAndShortWrites(t *testing.T) {
	t.Parallel()

	if err := NewFrameWriter(nil).WriteFrame([]byte(`{}`)); err == nil {
		t.Fatal("WriteFrame() with nil writer error = nil, want error")
	}
	var nilWriter *FrameWriter
	if err := nilWriter.WriteFrame([]byte(`{}`)); err == nil {
		t.Fatal("WriteFrame() on nil FrameWriter error = nil, want error")
	}

	var invalid bytes.Buffer
	if err := NewFrameWriter(&invalid).WriteFrame([]byte{0xff}); err == nil {
		t.Fatal("WriteFrame(invalid UTF-8) error = nil, want error")
	}
	if invalid.Len() != 0 {
		t.Fatalf("invalid UTF-8 wrote %q, want no bytes", invalid.String())
	}

	full := frameBytes(`{"ok":true}`)
	short := &shortWriter{limit: 2, buf: &bytes.Buffer{}}
	if err := NewFrameWriter(short).WriteFrame([]byte(`{"ok":true}`)); err != nil {
		t.Fatalf("WriteFrame(short writer) error = %v", err)
	}
	if !bytes.Equal(short.buf.Bytes(), full) {
		t.Fatalf("short writer output = %q, want %q", short.buf.Bytes(), full)
	}

	stalled := &stalledWriter{}
	if err := NewFrameWriter(stalled).WriteFrame([]byte(`{}`)); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("WriteFrame(stalled writer) error = %v, want io.ErrShortWrite", err)
	}
}

func TestFrameReaderAcceptsFrames(t *testing.T) {
	t.Parallel()

	multi := `{"jsonrpc":"2.0","method":"λ"}`
	tests := []struct {
		name   string
		input  []byte
		bodies []string
	}{
		{
			name:   "single canonical frame",
			input:  frameBytes(`{"jsonrpc":"2.0"}`),
			bodies: []string{`{"jsonrpc":"2.0"}`},
		},
		{
			name:   "two frames with multibyte body",
			input:  append(frameBytes(multi), frameBytes(`{}`)...),
			bodies: []string{multi, `{}`},
		},
		{
			name:   "case-insensitive names optional content type and unknown header",
			input:  []byte("content-length: 4\r\ncontent-type: application/vscode-jsonrpc; charset=UTF-8\r\nx-vendor: ignored\r\n\r\nbody"),
			bodies: []string{"body"},
		},
		{
			name:   "quoted charset and extra parameter",
			input:  []byte("Content-Length: 4\r\nContent-Type: application/vscode-jsonrpc; charset=\"utf-8\"; boundary=x\r\n\r\nbody"),
			bodies: []string{"body"},
		},
		{
			name:   "content type without charset",
			input:  []byte("Content-Length: 4\r\nContent-Type: application/vscode-jsonrpc\r\n\r\nbody"),
			bodies: []string{"body"},
		},
		{
			name:   "leading zero length",
			input:  []byte("Content-Length: 04\r\n\r\nbody"),
			bodies: []string{"body"},
		},
		{
			name:   "zero length body",
			input:  []byte("Content-Length: 0\r\n\r\n"),
			bodies: []string{""},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reader := NewFrameReader(bytes.NewReader(tc.input))
			for i, want := range tc.bodies {
				body, err := reader.ReadFrame()
				if err != nil {
					t.Fatalf("ReadFrame() #%d error = %v", i, err)
				}
				if string(body) != want {
					t.Fatalf("ReadFrame() #%d = %q, want %q", i, body, want)
				}
			}
			if body, err := reader.ReadFrame(); !errors.Is(err, io.EOF) || body != nil {
				t.Fatalf("ReadFrame() at boundary = (%q, %v), want (nil, io.EOF)", body, err)
			}
			if _, err := reader.ReadFrame(); !errors.Is(err, io.EOF) {
				t.Fatalf("second ReadFrame() at boundary error = %v, want io.EOF", err)
			}
		})
	}
}

func TestFrameReaderEmptyInputIsCleanEOF(t *testing.T) {
	t.Parallel()

	reader := NewFrameReader(bytes.NewReader(nil))
	if body, err := reader.ReadFrame(); !errors.Is(err, io.EOF) || body != nil {
		t.Fatalf("ReadFrame() = (%q, %v), want (nil, io.EOF)", body, err)
	}
}

func TestFrameReaderRejectsInvalidFrames(t *testing.T) {
	t.Parallel()

	firstHeaderLine := "Content-Length: 2\r\n"
	secondHeaderAt := len(firstHeaderLine)
	cases := []struct {
		wantErr    error
		name       string
		input      []byte
		limit      int
		wantOffset int64
	}{
		{
			name:       "bare LF after header",
			input:      []byte("Content-Length: 2\n\r\n{}"),
			wantOffset: int64(strings.Index("Content-Length: 2\n\r\n{}", "\n")),
		},
		{
			name:       "bare LF terminator",
			input:      []byte("Content-Length: 2\r\n\n{}"),
			wantOffset: int64(len("Content-Length: 2\r\n")),
		},
		{
			name:       "missing colon",
			input:      []byte("Content-Length 2\r\n\r\n{}"),
			wantOffset: 0,
		},
		{
			name:       "empty header name",
			input:      []byte(": 2\r\n\r\n{}"),
			wantOffset: 0,
		},
		{
			name:       "invalid header name byte",
			input:      []byte("Content Length: 2\r\n\r\n{}"),
			wantOffset: int64(strings.Index("Content Length: 2\r\n\r\n{}", " ")),
		},
		{
			name:       "missing content length",
			input:      []byte("Content-Type: application/vscode-jsonrpc\r\n\r\n{}"),
			wantOffset: int64(strings.Index("Content-Type: application/vscode-jsonrpc\r\n\r\n{}", "{")),
		},
		{
			name:       "only unknown header",
			input:      []byte("X-Foo: bar\r\n\r\n{}"),
			wantOffset: int64(strings.Index("X-Foo: bar\r\n\r\n{}", "{")),
		},
		{
			name:       "empty header block",
			input:      []byte("\r\n{}"),
			wantOffset: 0,
		},
		{
			name:       "duplicate content length",
			input:      []byte(firstHeaderLine + "content-length: 2\r\n\r\n{}"),
			wantOffset: int64(secondHeaderAt),
		},
		{
			name:       "negative content length",
			input:      []byte("Content-Length: -2\r\n\r\n{}"),
			wantOffset: int64(strings.Index("Content-Length: -2\r\n\r\n{}", "-2")),
		},
		{
			name:       "plus content length",
			input:      []byte("Content-Length: +2\r\n\r\n{}"),
			wantOffset: int64(strings.Index("Content-Length: +2\r\n\r\n{}", "+2")),
		},
		{
			name:       "fractional content length",
			input:      []byte("Content-Length: 2.0\r\n\r\n{}"),
			wantOffset: int64(strings.Index("Content-Length: 2.0\r\n\r\n{}", ".")),
		},
		{
			name:       "non-decimal content length",
			input:      []byte("Content-Length: two\r\n\r\n{}"),
			wantOffset: int64(strings.Index("Content-Length: two\r\n\r\n{}", "two")),
		},
		{
			name:       "empty content length",
			input:      []byte("Content-Length:\r\n\r\n{}"),
			wantOffset: int64(len("Content-Length:")),
		},
		{
			name:       "overflowing content length",
			input:      []byte("Content-Length: 99999999999999999999999999\r\n\r\n{}"),
			wantOffset: int64(strings.Index("Content-Length: 99999999999999999999999999\r\n\r\n{}", "999")),
		},
		{
			name:       "body above configured limit",
			input:      []byte("Content-Length: 5\r\n\r\n"),
			limit:      4,
			wantOffset: int64(strings.Index("Content-Length: 5\r\n\r\n", "5")),
		},
		{
			name:       "huge body above default limit",
			input:      []byte("Content-Length: 999999999\r\n\r\n"),
			wantOffset: int64(strings.Index("Content-Length: 999999999\r\n\r\n", "999")),
		},
		{
			name:       "invalid content type charset",
			input:      []byte("Content-Length: 2\r\nContent-Type: application/vscode-jsonrpc; charset=latin1\r\n\r\n{}"),
			wantOffset: int64(strings.Index("Content-Length: 2\r\nContent-Type: application/vscode-jsonrpc; charset=latin1\r\n\r\n{}", "application")),
		},
		{
			name:       "duplicate content type",
			input:      []byte(firstHeaderLine + "Content-Type: application/vscode-jsonrpc\r\nContent-Type: application/vscode-jsonrpc\r\n\r\n{}"),
			wantOffset: int64(secondHeaderAt + len("Content-Type: application/vscode-jsonrpc\r\n")),
		},
		{
			name:       "malformed content type parameter",
			input:      []byte("Content-Length: 2\r\nContent-Type: application/vscode-jsonrpc; charset\r\n\r\n{}"),
			wantOffset: int64(strings.Index("Content-Length: 2\r\nContent-Type: application/vscode-jsonrpc; charset\r\n\r\n{}", "application")),
		},
		{
			name:       "stray garbage before header",
			input:      []byte("garbage\r\n\r\n{}"),
			wantOffset: 0,
		},
		{
			name:       "leading space before header",
			input:      []byte(" Content-Length: 2\r\n\r\n{}"),
			wantOffset: 0,
		},
		{
			name:       "truncated header",
			input:      []byte("Content-Length: 5\r\n"),
			wantOffset: int64(len("Content-Length: 5\r\n")),
			wantErr:    io.ErrUnexpectedEOF,
		},
		{
			name:       "truncated body",
			input:      []byte("Content-Length: 5\r\n\r\n{}"),
			wantOffset: int64(len("Content-Length: 5\r\n\r\n{}")),
			wantErr:    io.ErrUnexpectedEOF,
		},
		{
			name:       "overlong header line",
			input:      []byte(strings.Repeat("A", maxHeaderLineBytes+10) + "\r\n\r\n"),
			wantOffset: 0,
		},
		{
			name:       "invalid UTF-8 body",
			input:      append([]byte("Content-Length: 4\r\n\r\nab"), 0xff, 'c'),
			wantOffset: int64(len("Content-Length: 4\r\n\r\nab")),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reader := NewFrameReader(bytes.NewReader(tc.input))
			if tc.limit > 0 {
				reader.MaxFrameBytes = tc.limit
			}
			body, err := reader.ReadFrame()
			if err == nil {
				t.Fatalf("ReadFrame() = %q, nil; want error", body)
			}
			if body != nil {
				t.Fatalf("ReadFrame() body = %q, want nil on error", body)
			}
			frameErr, ok := errors.AsType[*FrameError](err)
			if !ok {
				t.Fatalf("ReadFrame() error type = %T (%v), want *FrameError", err, err)
			}
			if frameErr.Offset != tc.wantOffset {
				t.Fatalf("FrameError.Offset = %d, want %d (reason %q)", frameErr.Offset, tc.wantOffset, frameErr.Reason)
			}
			if frameErr.Reason == "" {
				t.Fatal("FrameError.Reason = empty, want description")
			}
			if !strings.Contains(frameErr.Error(), "byte offset") {
				t.Fatalf("FrameError.Error() = %q, want byte offset description", frameErr.Error())
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("ReadFrame() error = %v, want wrapping %v", err, tc.wantErr)
			}
		})
	}
}

func TestFrameReaderMaxFrameBytesBoundary(t *testing.T) {
	t.Parallel()

	reader := NewFrameReader(bytes.NewReader(frameBytes(`12345`)))
	reader.MaxFrameBytes = 5
	body, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("ReadFrame() at limit error = %v", err)
	}
	if string(body) != "12345" {
		t.Fatalf("ReadFrame() = %q, want 12345", body)
	}
}

func TestFrameReaderOffsetsAcrossFrames(t *testing.T) {
	t.Parallel()

	first := frameBytes(`{"a":1}`)
	secondHeader := "Content-Length: 2\r\n\r\n"
	input := append(append([]byte{}, first...), []byte(secondHeader)...)
	input = append(input, 'a', 0xff)
	reader := NewFrameReader(bytes.NewReader(input))
	if _, err := reader.ReadFrame(); err != nil {
		t.Fatalf("first ReadFrame() error = %v", err)
	}
	_, err := reader.ReadFrame()
	frameErr, ok := errors.AsType[*FrameError](err)
	if !ok {
		t.Fatalf("second ReadFrame() error = %v, want *FrameError", err)
	}
	wantOffset := int64(len(first) + len(secondHeader) + 1)
	if frameErr.Offset != wantOffset {
		t.Fatalf("second FrameError.Offset = %d, want %d", frameErr.Offset, wantOffset)
	}
}

func TestFrameReaderWrapsUnderlyingReadErrors(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")
	header := "Content-Length: 3\r\n\r\n"
	tests := []struct {
		name       string
		data       []byte
		wantOffset int64
	}{
		{name: "before header", data: nil, wantOffset: 0},
		{name: "mid header", data: []byte("Content-Len"), wantOffset: int64(len("Content-Len"))},
		{name: "mid body", data: []byte(header + "ab"), wantOffset: int64(len(header) + 2)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reader := NewFrameReader(&errorAfterReader{data: tc.data, err: boom})
			_, err := reader.ReadFrame()
			frameErr, ok := errors.AsType[*FrameError](err)
			if !ok {
				t.Fatalf("ReadFrame() error = %v, want *FrameError", err)
			}
			if !errors.Is(err, boom) {
				t.Fatalf("ReadFrame() error = %v, want wrapping boom", err)
			}
			if frameErr.Offset != tc.wantOffset {
				t.Fatalf("FrameError.Offset = %d, want %d", frameErr.Offset, tc.wantOffset)
			}
		})
	}
}

func TestFrameReaderUninitialized(t *testing.T) {
	t.Parallel()

	for _, reader := range []*FrameReader{nil, {}} {
		body, err := reader.ReadFrame()
		if err == nil || body != nil {
			t.Fatalf("ReadFrame() on uninitialized reader = (%q, %v), want error", body, err)
		}
		if _, ok := errors.AsType[*FrameError](err); !ok {
			t.Fatalf("ReadFrame() error type = %T, want *FrameError", err)
		}
	}
}

func TestFrameWriterConcurrentNoInterleave(t *testing.T) {
	t.Parallel()

	const (
		workers    = 16
		perWorker  = 25
		totalFrame = workers * perWorker
	)
	var stream bytes.Buffer
	writer := NewFrameWriter(&stream)

	var wg sync.WaitGroup
	wg.Add(workers)
	for worker := range workers {
		go func() {
			defer wg.Done()
			for seq := range perWorker {
				body := fmt.Sprintf(`{"worker":%d,"seq":%d}`, worker, seq)
				if err := writer.WriteFrame([]byte(body)); err != nil {
					t.Errorf("WriteFrame(%d, %d) error = %v", worker, seq, err)
					return
				}
			}
		}()
	}
	wg.Wait()

	reader := NewFrameReader(bytes.NewReader(stream.Bytes()))
	seen := make(map[string]struct{}, totalFrame)
	for {
		body, err := reader.ReadFrame()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("ReadFrame() error = %v", err)
		}
		seen[string(body)] = struct{}{}
	}
	if len(seen) != totalFrame {
		t.Fatalf("decoded %d unique frames, want %d", len(seen), totalFrame)
	}
	for worker := range workers {
		for seq := range perWorker {
			want := fmt.Sprintf(`{"worker":%d,"seq":%d}`, worker, seq)
			if _, ok := seen[want]; !ok {
				t.Fatalf("missing frame %q", want)
			}
		}
	}
}

func TestFrameReaderWriterDoNotLeakGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	var stream bytes.Buffer
	writer := NewFrameWriter(&stream)
	for i := range 10 {
		if err := writer.WriteFrame([]byte(fmt.Sprintf(`{"n":%d}`, i))); err != nil {
			t.Fatalf("WriteFrame() error = %v", err)
		}
	}
	reader := NewFrameReader(bytes.NewReader(stream.Bytes()))
	for {
		if _, err := reader.ReadFrame(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("ReadFrame() error = %v", err)
		}
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines increased from %d to %d", before, after)
	}
}

type shortWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *shortWriter) Write(p []byte) (int, error) {
	if len(p) > w.limit {
		p = p[:w.limit]
	}
	return w.buf.Write(p)
}

type stalledWriter struct{}

func (stalledWriter) Write([]byte) (int, error) { return 0, nil }

type errorAfterReader struct {
	err  error
	data []byte
}

func (r *errorAfterReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}
