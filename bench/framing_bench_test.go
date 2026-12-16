package bench_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
)

func benchmarkFrameBody() []byte {
	return []byte(`{"jsonrpc":"2.0","id":1,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///workspace/main.tiny"},"position":{"line":12,"character":4},"context":{"triggerKind":1}}}`)
}

func benchmarkFramedBody(body []byte) []byte {
	var buf bytes.Buffer
	if err := jsonrpc.NewFrameWriter(&buf).WriteFrame(body); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func BenchmarkFrameReader(b *testing.B) {
	body := benchmarkFrameBody()
	frame := benchmarkFramedBody(body)
	stream := bytes.Repeat(frame, 256)
	fr := jsonrpc.NewFrameReader(bytes.NewReader(stream))
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		read, err := fr.ReadFrame()
		if errors.Is(err, io.EOF) {
			fr = jsonrpc.NewFrameReader(bytes.NewReader(stream))
			read, err = fr.ReadFrame()
		}
		if err != nil {
			b.Fatalf("ReadFrame: %v", err)
		}
		if len(read) != len(body) {
			b.Fatalf("ReadFrame length = %d, want %d", len(read), len(body))
		}
	}
}

func BenchmarkFrameWriter(b *testing.B) {
	body := benchmarkFrameBody()
	fw := jsonrpc.NewFrameWriter(io.Discard)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		if err := fw.WriteFrame(body); err != nil {
			b.Fatalf("WriteFrame: %v", err)
		}
	}
}
