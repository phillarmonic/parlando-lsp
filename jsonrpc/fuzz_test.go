package jsonrpc

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"testing"
)

func FuzzFrameReader(f *testing.F) {
	valid := frameBytes(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	seeds := [][]byte{
		valid,
		append(frameBytes(`{"a":1}`), frameBytes(`{"b":2}`)...),
		[]byte("Content-Length: 2\n\r\n{}"),
		[]byte("Content-Length: 2\r\n\r\n{}"),
		[]byte("Content-Length: 0\r\n\r\n"),
		[]byte("Content-Length: 2\r\ncontent-length: 2\r\n\r\n{}"),
		[]byte("Content-Length: -1\r\n\r\n"),
		[]byte("Content-Length: 999999999999999999999999\r\n\r\n"),
		[]byte("Content-Length: 5\r\n\r\n{}"),
		[]byte("Content-Length: 5\r\n\r\n"),
		[]byte("Content-Length: 5"),
		[]byte("Content-Length: 5\r\n"),
		[]byte("Content-Length: 2\r\n"),
		[]byte("Content-Length 2\r\n\r\n{}"),
		[]byte("Content-Length: \r\n\r\n{}"),
		[]byte("Content-Length: 2\r\n\r\n"),
		[]byte("Content-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n{}"),
		[]byte("Content-Type: application/vscode-jsonrpc\r\nContent-Length: 2\r\n\r\n{}"),
		[]byte("Content-Type: text/plain\r\nContent-Length: 2\r\n\r\n{}"),
		[]byte("Content-Type: application/vscode-jsonrpc; charset=utf-16\r\nContent-Length: 2\r\n\r\n{}"),
		[]byte("content-type: application/vscode-jsonrpc; charset=UTF-16\r\nContent-Length: 2\r\n\r\n{}"),
		append([]byte("content-length: 4\r\ncontent-type: application/vscode-jsonrpc; charset=UTF-8\r\n\r\n"), 0xff, 'a', 'b', 'c'),
		[]byte("garbage\r\n\r\n{}"),
		[]byte("Content-Length: 3\r\n\r\nabc"),
		[]byte("Content-Length: 4097\r\n\r\n"),
		[]byte("Content-Length: 2\r\nX-Long: "),
		[]byte(":"),
		[]byte("\r\n\r\n"),
		{},
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		const maxFrame = 4096
		reader := NewFrameReader(bytes.NewReader(data))
		reader.MaxFrameBytes = maxFrame
		frames := 0
		for {
			body, err := reader.ReadFrame()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return
				}
				if err.Error() == "" {
					t.Fatalf("FrameError has empty message")
				}
				frameErr, ok := errors.AsType[*FrameError](err)
				if !ok {
					t.Fatalf("ReadFrame() error type = %T, want *FrameError", err)
				}
				if frameErr.Offset < 0 || frameErr.Offset > int64(len(data)) {
					t.Fatalf("FrameError.Offset = %d, input length %d", frameErr.Offset, len(data))
				}
				return
			}
			if len(body) > maxFrame {
				t.Fatalf("ReadFrame() returned %d bytes, limit %d", len(body), maxFrame)
			}
			// A framed body can be arbitrary bytes; JSON decoding must reject
			// bad bodies without panicking.
			if msg, decodeErr := DecodeMessage(body); decodeErr != nil {
				if decodeErr.Error() == "" {
					t.Fatalf("DecodeMessage() returned an error with empty message")
				}
				if _, ok := errors.AsType[*Error](decodeErr); !ok {
					t.Fatalf("DecodeMessage() error type = %T, want *Error", decodeErr)
				}
			} else if _, encodeErr := EncodeMessage(msg); encodeErr != nil {
				t.Fatalf("EncodeMessage(decoded frame) error = %v", encodeErr)
			}
			frames++
			if frames > len(data)+1 {
				t.Fatalf("frame count %d exceeds possible frames for %d bytes", frames, len(data))
			}
		}
	})
}

func FuzzDecodeMessage(f *testing.F) {
	seeds := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":1,"result":null}`,
		`{"jsonrpc":"2.0","id":"abc","result":{"ok":true}}`,
		`{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"parse error"}}`,
		`{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"bad","data":[1,2,3]}}`,
		`{"jsonrpc":"2.0","id":3,"result":"héllo 😀 e\u0301"}`,
		`{"jsonrpc":"2.0","id":4,"method":"λ","params":[null,true,-1.5]} `,
		`{"jsonrpc":"2.0","id":5,"result":{"extra":"kept"}}`,
		`[]`,
		`[{"jsonrpc":"2.0","id":1,"method":"a"}]`,
		`{"jsonrpc":"1.0","id":1,"method":"a"}`,
		`{"jsonrpc":"2.0","method":""}`,
		`{"jsonrpc":"2.0","id":1,"method":"a","result":1}`,
		`{"jsonrpc":"2.0","id":1,"method":"a","params":"bad"}`,
		`{"jsonrpc":"2.0","id":1,"result":1,"error":{"code":1,"message":"x"}}`,
		`{"jsonrpc":"2.0","id":1}`,
		`{"jsonrpc":"2.0","method":"a","id":null}`,
		`{"jsonrpc":"2.0","id":1,"method":"a","unknown":{"deep":[1,2,3]}}`,
		`{"jsonrpc":"2.0","id":1,"result":1,"jsonrpc":"2.0"}`,
		`{"jsonrpc":"2.0","id":1.0e+2,"result":1}`,
		`{"jsonrpc":"2.0","id":-0,"result":1}`,
		`{"jsonrpc":"2.0","id":1,"error":{"code":999999999999999999999,"message":"big"}}`,
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":""}}`,
		`{"jsonrpc":"2.0","id":1,"error":null}`,
		`{"jsonrpc":"2.0","id":1,"result":1} trailing`,
		"\xff",
		``,
		`{`,
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			t.Skip("oversized fuzz input")
		}
		msg, err := DecodeMessage(data)
		if err != nil {
			if err.Error() == "" {
				t.Fatalf("DecodeMessage() returned an error with empty message")
			}
			protoErr, ok := errors.AsType[*Error](err)
			if !ok {
				t.Fatalf("DecodeMessage() error type = %T, want *Error", err)
			}
			if protoErr.Message == "" {
				t.Fatalf("DecodeMessage() Error.Message is empty")
			}
			return
		}
		if msg == nil {
			t.Fatal("DecodeMessage() returned nil message and nil error")
		}
		encoded, encodeErr := EncodeMessage(msg)
		if encodeErr != nil {
			t.Fatalf("EncodeMessage() error = %v", encodeErr)
		}
		if !jsontext.Value(encoded).IsValid() {
			t.Fatalf("EncodeMessage() returned invalid JSON: %s", encoded)
		}
		again, encodeErr := EncodeMessage(msg)
		if encodeErr != nil || !bytes.Equal(encoded, again) {
			t.Fatalf("EncodeMessage() is not deterministic: %q vs %q, %v", encoded, again, encodeErr)
		}
		roundTripped, decodeErr := DecodeMessage(encoded)
		if decodeErr != nil {
			t.Fatalf("DecodeMessage(EncodeMessage()) error = %v (encoded %s)", decodeErr, encoded)
		}
		reencoded, encodeErr := EncodeMessage(roundTripped)
		if encodeErr != nil || !bytes.Equal(encoded, reencoded) {
			t.Fatalf("re-encode changed bytes: %q -> %q, %v", encoded, reencoded, encodeErr)
		}
		if roundTripped.Kind != msg.Kind || roundTripped.Method != msg.Method {
			t.Fatalf("round trip changed kind/method: %v/%q -> %v/%q", msg.Kind, msg.Method, roundTripped.Kind, roundTripped.Method)
		}
	})
}
