package server_test

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

func TestHandleRequestInfersTypesAndRejectsDuplicates(t *testing.T) {
	srv := newTestServer(t, server.Options{Name: "registry"})
	var calls atomic.Int32
	handler := func(_ context.Context, _ *server.Session, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		calls.Add(1)
		if params.TextDocument.URI != "file:///a.go" {
			return protocol.Nullable[lsp318.Hover]{}, errors.New("unexpected URI")
		}
		return protocol.Some(lsp318.Hover{Contents: lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{Kind: lsp318.MarkupKindPlainText, Value: "hover"})}), nil
	}
	if err := srv.HandleRequest(lsp318.TextDocumentHover, handler); err != nil {
		t.Fatalf("HandleRequest: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentHover, handler); !errors.Is(err, server.ErrDuplicateMethod) {
		t.Fatalf("duplicate HandleRequest = %v, want ErrDuplicateMethod", err)
	}
	if err := srv.HandleRawRequest(lsp318.TextDocumentHover.Method(), func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return nil, nil
	}); !errors.Is(err, server.ErrDuplicateMethod) {
		t.Fatalf("raw duplicate = %v, want ErrDuplicateMethod", err)
	}
	if err := srv.HandleNotification(lsp318.TextDocumentDidOpen, func(context.Context, *server.Session, lsp318.DidOpenTextDocumentParams) error {
		return nil
	}); !errors.Is(err, server.ErrDuplicateMethod) {
		t.Fatalf("built-in document sync duplicate = %v, want ErrDuplicateMethod", err)
	}
	if err := srv.HandleRequest(lsp318.Initialize, func(context.Context, *server.Session, lsp318.InitializeParams) (lsp318.InitializeResult, error) {
		return lsp318.InitializeResult{}, nil
	}); !errors.Is(err, server.ErrRuntimeMethod) {
		t.Fatalf("initialize registration = %v, want ErrRuntimeMethod", err)
	}
	if err := srv.HandleRawRequest("initialize", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return nil, nil
	}); !errors.Is(err, server.ErrRuntimeMethod) {
		t.Fatalf("raw initialize registration = %v, want ErrRuntimeMethod", err)
	}
	if err := srv.HandleRawRequest("$/custom", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return nil, nil
	}); !errors.Is(err, server.ErrRuntimeMethod) {
		t.Fatalf("$/ registration = %v, want ErrRuntimeMethod", err)
	}
	if err := srv.HandleNotification(lsp318.WindowLogMessage, func(context.Context, *server.Session, lsp318.LogMessageParams) error {
		return nil
	}); !errors.Is(err, server.ErrInvalidDirection) {
		t.Fatalf("server-to-client notification registration = %v, want ErrInvalidDirection", err)
	}
	if err := srv.HandleRawRequest("", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return nil, nil
	}); !errors.Is(err, server.ErrInvalidMethod) {
		t.Fatalf("empty method registration = %v, want ErrInvalidMethod", err)
	}
	if err := srv.HandleRawRequest(" test/method", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return nil, nil
	}); !errors.Is(err, server.ErrInvalidMethod) {
		t.Fatalf("padded method registration = %v, want ErrInvalidMethod", err)
	}
	var nilHandler server.RawRequestHandler
	if err := srv.HandleRawRequest("test/nil", nilHandler); !errors.Is(err, server.ErrNilHandler) {
		t.Fatalf("nil handler registration = %v, want ErrNilHandler", err)
	}
	customDescriptor := protocol.NewRequest[protocol.NoParams, protocol.Null](protocol.MethodMeta{
		Method:    "custom/typed-nil",
		Direction: protocol.ClientToServer,
	})
	var nilTyped server.RequestHandler[protocol.NoParams, protocol.Null]
	if err := srv.HandleRequest(customDescriptor, nilTyped); !errors.Is(err, server.ErrNilHandler) {
		t.Fatalf("nil typed handler registration = %v, want ErrNilHandler", err)
	}
	if err := srv.HandleRawNotification("test/note", func(context.Context, *server.Session, jsontext.Value) error {
		return nil
	}); err != nil {
		t.Fatalf("HandleRawNotification: %v", err)
	}
	if err := srv.HandleRawNotification("test/note", func(context.Context, *server.Session, jsontext.Value) error {
		return nil
	}); !errors.Is(err, server.ErrDuplicateMethod) {
		t.Fatalf("duplicate raw notification = %v, want ErrDuplicateMethod", err)
	}

	h := startHarness(t, srv)
	defer h.close(t)
	initializeSession(t, h, minimalInitialize)
	if err := srv.HandleRawRequest("too/late", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return nil, nil
	}); !errors.Is(err, server.ErrServerStarted) {
		t.Fatalf("registration after Serve = %v, want ErrServerStarted", err)
	}

	result := callOK(t, h.client, "textDocument/hover", `{"textDocument":{"uri":"file:///a.go"},"position":{"line":0,"character":0}}`)
	var hover lsp318.Hover
	if err := json.Unmarshal(result, &hover); err != nil {
		t.Fatalf("decode hover: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("handler calls = %d, want 1", calls.Load())
	}
	if rpcErr := callError(t, h.client, "textDocument/hover", `{"textDocument":{"uri":123},"position":{"line":0,"character":0}}`); rpcErr.Code != jsonrpc.InvalidParams {
		t.Fatalf("malformed params code = %d, want InvalidParams", rpcErr.Code)
	}
	if calls.Load() != 1 {
		t.Fatalf("handler called on malformed params: calls = %d", calls.Load())
	}
	if rpcErr := callError(t, h.client, "unknown/method", "{}"); rpcErr.Code != jsonrpc.MethodNotFound {
		t.Fatalf("unknown request code = %d, want MethodNotFound", rpcErr.Code)
	}
}

func TestRawRequestAndNotification(t *testing.T) {
	srv := newTestServer(t, server.Options{Name: "raw"})
	if err := srv.HandleRawRequest("custom/echo", func(_ context.Context, _ *server.Session, params jsontext.Value) (jsontext.Value, error) {
		return params, nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	notificationParams := make(chan string, 1)
	if err := srv.HandleRawNotification("custom/note", func(_ context.Context, _ *server.Session, params jsontext.Value) error {
		notificationParams <- string(params)
		return nil
	}); err != nil {
		t.Fatalf("HandleRawNotification: %v", err)
	}
	h := startHarness(t, srv)
	defer h.close(t)
	initializeSession(t, h, minimalInitialize)
	if result := callOK(t, h.client, "custom/echo", `{"value":7}`); string(result) != `{"value":7}` {
		t.Fatalf("custom/echo = %s, want original params", result)
	}
	if err := h.client.Notify(context.Background(), "custom/note", jsontext.Value(`{"text":"hello"}`)); err != nil {
		t.Fatalf("custom/note: %v", err)
	}
	if got := <-notificationParams; got != `{"text":"hello"}` {
		t.Fatalf("notification params = %s", got)
	}
	if err := h.client.Notify(context.Background(), "unknown/note", jsontext.Value(`{}`)); err != nil {
		t.Fatalf("unknown note: %v", err)
	}
	if result := callOK(t, h.client, "custom/echo", ""); string(result) != `null` {
		t.Fatalf("custom/echo absent params = %s, want null", result)
	}
}
