package server_test

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"testing"

	"github.com/phillarmonic/parlando-lsp/internal/version"
	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

func TestServeLifecycleEnforcesInitializeAndShutdown(t *testing.T) {
	srv := newTestServer(t, server.Options{Name: "lifecycle-server"})
	if err := srv.HandleRequest(lsp318.TextDocumentHover, func(_ context.Context, _ *server.Session, _ lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		return protocol.NullOf[lsp318.Hover](), nil
	}); err != nil {
		t.Fatalf("HandleRequest: %v", err)
	}
	h := startHarness(t, srv)
	defer h.close(t)

	hoverParams := `{"textDocument":{"uri":"file:///a.go"},"position":{"line":0,"character":0}}`
	if rpcErr := callError(t, h.client, "textDocument/hover", hoverParams); rpcErr.Code != jsonrpc.ServerNotInitialized {
		t.Fatalf("hover before initialize code = %d, want %d", rpcErr.Code, jsonrpc.ServerNotInitialized)
	}
	if rpcErr := callError(t, h.client, "unknown/request", "{}"); rpcErr.Code != jsonrpc.ServerNotInitialized {
		t.Fatalf("unknown before initialize code = %d, want %d", rpcErr.Code, jsonrpc.ServerNotInitialized)
	}
	if rpcErr := callError(t, h.client, "shutdown", ""); rpcErr.Code != jsonrpc.ServerNotInitialized {
		t.Fatalf("shutdown before initialize code = %d, want %d", rpcErr.Code, jsonrpc.ServerNotInitialized)
	}
	if rpcErr := callError(t, h.client, "initialize", `{"processId":null,"rootUri":null,"capabilities":[]}`); rpcErr.Code != jsonrpc.InvalidParams {
		t.Fatalf("malformed initialize code = %d, want %d", rpcErr.Code, jsonrpc.InvalidParams)
	}

	resultRaw := callOK(t, h.client, "initialize", minimalInitialize)
	var result lsp318.InitializeResult
	if err := json.Unmarshal(resultRaw, &result); err != nil {
		t.Fatalf("decode InitializeResult: %v", err)
	}
	if result.ServerInfo == nil || result.ServerInfo.Name != "lifecycle-server" || result.ServerInfo.Version == nil || *result.ServerInfo.Version != version.Version {
		t.Fatalf("ServerInfo = %+v, want lifecycle-server %s", result.ServerInfo, version.Version)
	}
	if result.Capabilities.PositionEncoding == nil || *result.Capabilities.PositionEncoding != lsp318.PositionEncodingKindUTF16 {
		t.Fatalf("PositionEncoding = %v, want utf-16", result.Capabilities.PositionEncoding)
	}

	if err := h.client.Notify(context.Background(), "initialized", jsontext.Value(`{}`)); err != nil {
		t.Fatalf("initialized: %v", err)
	}
	if err := h.client.Notify(context.Background(), "initialized", jsontext.Value(`{}`)); err != nil {
		t.Fatalf("second initialized: %v", err)
	}
	if rpcErr := callError(t, h.client, "initialize", minimalInitialize); rpcErr.Code != jsonrpc.InvalidRequest {
		t.Fatalf("second initialize code = %d, want %d", rpcErr.Code, jsonrpc.InvalidRequest)
	}
	if result := callOK(t, h.client, "textDocument/hover", hoverParams); string(result) != "null" {
		t.Fatalf("hover result = %s, want null", result)
	}

	if result := callOK(t, h.client, "shutdown", ""); string(result) != "null" {
		t.Fatalf("shutdown result = %s, want null", result)
	}
	if rpcErr := callError(t, h.client, "textDocument/hover", hoverParams); rpcErr.Code != jsonrpc.InvalidRequest {
		t.Fatalf("hover after shutdown code = %d, want %d", rpcErr.Code, jsonrpc.InvalidRequest)
	}
	if rpcErr := callError(t, h.client, "unknown/request", "{}"); rpcErr.Code != jsonrpc.InvalidRequest {
		t.Fatalf("unknown after shutdown code = %d, want %d", rpcErr.Code, jsonrpc.InvalidRequest)
	}
	if rpcErr := callError(t, h.client, "shutdown", ""); rpcErr.Code != jsonrpc.InvalidRequest {
		t.Fatalf("second shutdown code = %d, want %d", rpcErr.Code, jsonrpc.InvalidRequest)
	}
	notifyExit(t, h.client)
	if err := h.waitServe(t); err != nil {
		t.Fatalf("Serve after clean exit = %v, want nil", err)
	}
}

func TestServeReturnsErrExitWithoutShutdown(t *testing.T) {
	t.Run("exit without shutdown", func(t *testing.T) {
		srv := newTestServer(t, server.Options{Name: "test"})
		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, minimalInitialize)
		notifyExit(t, h.client)
		if err := h.waitServe(t); !errors.Is(err, server.ErrExitWithoutShutdown) {
			t.Fatalf("Serve = %v, want ErrExitWithoutShutdown", err)
		}
	})

	t.Run("stream closed first", func(t *testing.T) {
		srv := newTestServer(t, server.Options{Name: "test"})
		h := startHarness(t, srv)
		initializeSession(t, h, minimalInitialize)
		if err := h.client.Close(); err != nil {
			t.Fatalf("close client: %v", err)
		}
		if err := h.waitServe(t); !errors.Is(err, server.ErrExitWithoutShutdown) {
			t.Fatalf("Serve = %v, want ErrExitWithoutShutdown", err)
		}
	})
}

func TestInitializeSelectsEncodingAndValidates(t *testing.T) {
	srv := newTestServer(t, server.Options{Name: "encoding-server"})
	var handlerEncoding lsp318.PositionEncodingKind
	if err := srv.HandleRawRequest("test/encoding", func(_ context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		handlerEncoding = session.Encoding()
		encoded, err := json.Marshal(string(session.Encoding()))
		return jsontext.Value(encoded), err
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentHover, func(ctx context.Context, session *server.Session, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		snap, ok := session.Snapshot(params.TextDocument.URI)
		if !ok {
			return protocol.Nullable[lsp318.Hover]{}, errors.New("snapshot missing")
		}
		if snap.Encoding() != lsp318.PositionEncodingKindUTF32 {
			return protocol.Nullable[lsp318.Hover]{}, errors.New("snapshot encoding mismatch")
		}
		return protocol.NullOf[lsp318.Hover](), nil
	}); err != nil {
		t.Fatalf("HandleRequest: %v", err)
	}
	h := startHarness(t, srv)
	defer h.close(t)

	if rpcErr := callError(t, h.client, "initialize", `{"processId":-1,"rootUri":null,"capabilities":{}}`); rpcErr.Code != jsonrpc.InvalidParams {
		t.Fatalf("negative processId code = %d, want InvalidParams", rpcErr.Code)
	}
	if rpcErr := callError(t, h.client, "initialize", `{"processId":null,"rootUri":"not-a-uri","capabilities":{}}`); rpcErr.Code != jsonrpc.InvalidParams {
		t.Fatalf("invalid rootUri code = %d, want InvalidParams", rpcErr.Code)
	}
	resultRaw := initializeSession(t, h,
		`{"processId":null,"rootUri":null,"capabilities":{"general":{"positionEncodings":["unknown","utf-32","utf-8"]}}}`)
	var result lsp318.InitializeResult
	if err := json.Unmarshal(resultRaw, &result); err != nil {
		t.Fatalf("decode InitializeResult: %v", err)
	}
	if result.Capabilities.PositionEncoding == nil || *result.Capabilities.PositionEncoding != lsp318.PositionEncodingKindUTF32 {
		t.Fatalf("PositionEncoding = %v, want utf-32", result.Capabilities.PositionEncoding)
	}
	if err := h.client.Notify(context.Background(), "textDocument/didOpen", jsontext.Value(
		`{"textDocument":{"uri":"file:///a.go","languageId":"go","version":1,"text":"package main\n"}}`)); err != nil {
		t.Fatalf("didOpen: %v", err)
	}
	if result := callOK(t, h.client, "test/encoding", ""); string(result) != `"utf-32"` {
		t.Fatalf("test/encoding = %s, want utf-32", result)
	}
	if handlerEncoding != lsp318.PositionEncodingKindUTF32 {
		t.Fatalf("handler Encoding = %s, want utf-32", handlerEncoding)
	}
	if result := callOK(t, h.client, "textDocument/hover", `{"textDocument":{"uri":"file:///a.go"},"position":{"line":0,"character":0}}`); string(result) != "null" {
		t.Fatalf("hover result = %s, want null", result)
	}
}
