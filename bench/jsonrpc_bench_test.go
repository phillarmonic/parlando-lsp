package bench_test

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
)

const completionParams = `{"textDocument":{"uri":"file:///workspace/main.tiny"},"position":{"line":12,"character":4},"context":{"triggerKind":1}}`

func benchmarkRequest() *jsonrpc.Message {
	return jsonrpc.NewRequest(jsonrpc.IntegerID(1), "textDocument/completion", jsontext.Value(completionParams))
}

// BenchmarkJsonettoMessageEncode measures jsonrpc.EncodeMessage, whose
// envelope is built through Jsonetto.
func BenchmarkJsonettoMessageEncode(b *testing.B) {
	msg := benchmarkRequest()
	encoded, err := jsonrpc.EncodeMessage(msg)
	if err != nil {
		b.Fatalf("EncodeMessage: %v", err)
	}
	b.SetBytes(int64(len(encoded)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := jsonrpc.EncodeMessage(msg); err != nil {
			b.Fatalf("EncodeMessage: %v", err)
		}
	}
}

// BenchmarkJsonettoMessageDecode measures jsonrpc.DecodeMessage, which decodes
// the envelope through Jsonetto.
func BenchmarkJsonettoMessageDecode(b *testing.B) {
	encoded, err := jsonrpc.EncodeMessage(benchmarkRequest())
	if err != nil {
		b.Fatalf("EncodeMessage: %v", err)
	}
	b.SetBytes(int64(len(encoded)))
	b.ReportAllocs()
	for b.Loop() {
		msg, err := jsonrpc.DecodeMessage(encoded)
		if err != nil {
			b.Fatalf("DecodeMessage: %v", err)
		}
		if msg.Method != "textDocument/completion" {
			b.Fatalf("decoded method = %q", msg.Method)
		}
	}
}
