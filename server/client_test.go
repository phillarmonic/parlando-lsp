package server_test

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
	"github.com/phillarmonic/parlando-lsp/workspace"
)

type pendingClientRequest struct {
	message string
	id      jsonrpc.ID
}

func TestClientCallCorrelatesTypedResponse(t *testing.T) {
	baseline := leakCount()
	recorder := &wireRecorder{
		respond: func(method string, _ string) string {
			if method == lsp318.WindowShowMessageRequest.Method() {
				return `{"title":"Retry"}`
			}
			return "null"
		},
	}
	srv := newTestServer(t, server.Options{Name: "client-call"})
	if err := srv.HandleRawRequest("test/ask", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		result, err := session.Client().Call(ctx, lsp318.WindowShowMessageRequest, lsp318.ShowMessageRequestParams{
			Type:    lsp318.MessageTypeInfo,
			Message: "Proceed?",
			Actions: []lsp318.MessageActionItem{{Title: "Yes"}},
		})
		if err != nil {
			return nil, err
		}
		action, ok := result.Get()
		if !ok || action.Title != "Retry" {
			return nil, errors.New("unexpected typed client result")
		}
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	initializeSession(t, h, minimalInitialize)
	if err := h.client.SetHandler(recorder.handler()); err != nil {
		t.Fatalf("SetHandler: %v", err)
	}
	if result := callOK(t, h.client, "test/ask", `{}`); string(result) != "true" {
		t.Fatalf("test/ask = %s, want true", result)
	}
	h.close(t)
	if err := recorder.err(); err != nil {
		t.Fatalf("client response send error: %v", err)
	}
	events := recorder.snapshot()
	if len(events) != 1 || events[0].Method != "window/showMessageRequest" || events[0].Kind != jsonrpc.KindRequest {
		t.Fatalf("client requests = %+v, want one window/showMessageRequest", events)
	}
	var params lsp318.ShowMessageRequestParams
	if err := json.Unmarshal(jsontext.Value(events[0].Params), &params); err != nil {
		t.Fatalf("decode request params: %v", err)
	}
	if params.Message != "Proceed?" || len(params.Actions) != 1 || params.Actions[0].Title != "Yes" {
		t.Fatalf("request params = %+v, want encoded typed params", params)
	}
	waitForLeakCount(t, baseline)
}

func TestClientCallCorrelatesOutOfOrderResponses(t *testing.T) {
	baseline := leakCount()
	var mu sync.Mutex
	var requests []pendingClientRequest
	srv := newTestServer(t, server.Options{Name: "client-out-of-order"})
	if err := srv.HandleRawRequest("test/two", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		results := make(chan string, 2)
		errs := make(chan error, 2)
		var group sync.WaitGroup
		for _, message := range []string{"first", "second"} {
			group.Go(func() {
				result, err := session.Client().Call(ctx, lsp318.WindowShowMessageRequest, lsp318.ShowMessageRequestParams{
					Type:    lsp318.MessageTypeInfo,
					Message: message,
				})
				if err != nil {
					errs <- err
					return
				}
				action, ok := result.Get()
				if !ok {
					errs <- errors.New("missing client action")
					return
				}
				results <- action.Title
			})
		}
		group.Wait()
		close(errs)
		close(results)
		for err := range errs {
			return nil, err
		}
		seen := make(map[string]bool)
		for title := range results {
			seen[title] = true
		}
		if !seen["reply-first"] || !seen["reply-second"] || len(seen) != 2 {
			return nil, errors.New("out-of-order responses correlated to wrong calls")
		}
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	initializeSession(t, h, minimalInitialize)
	if err := h.client.SetHandler(jsonrpc.HandlerFunc(func(ctx context.Context, conn *jsonrpc.Conn, msg *jsonrpc.Message) {
		if msg.Kind != jsonrpc.KindRequest {
			return
		}
		var params lsp318.ShowMessageRequestParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return
		}
		mu.Lock()
		requests = append(requests, pendingClientRequest{id: msg.ID, message: params.Message})
		pending := slices.Clone(requests)
		mu.Unlock()
		if len(pending) != 2 {
			return
		}
		for _, request := range slices.Backward(pending) {
			response := jsontext.Value(`{"title":"reply-` + request.message + `"}`)
			if err := conn.Send(ctx, jsonrpc.NewResponse(request.id, response)); err != nil {
				return
			}
		}
	})); err != nil {
		t.Fatalf("SetHandler: %v", err)
	}
	// Register the handler after initialization, then call the server method.
	if result := callOK(t, h.client, "test/two", `{}`); string(result) != "true" {
		t.Fatalf("test/two = %s, want true", result)
	}
	h.close(t)
	mu.Lock()
	got := len(requests)
	mu.Unlock()
	if got != 2 {
		t.Fatalf("client requests = %d, want 2", got)
	}
	waitForLeakCount(t, baseline)
}

func TestClientCallReturnsTypedJSONRPCError(t *testing.T) {
	baseline := leakCount()
	clientErrCh := make(chan error, 1)
	srv := newTestServer(t, server.Options{Name: "client-error"})
	if err := srv.HandleRawRequest("test/fail", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		_, err := session.Client().Call(ctx, lsp318.WindowShowMessageRequest, lsp318.ShowMessageRequestParams{
			Type:    lsp318.MessageTypeError,
			Message: "fail",
		})
		clientErrCh <- err
		return nil, err
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	defer h.close(t)
	initializeSession(t, h, minimalInitialize)
	if err := h.client.SetHandler(jsonrpc.HandlerFunc(func(ctx context.Context, conn *jsonrpc.Conn, msg *jsonrpc.Message) {
		if msg.Kind == jsonrpc.KindRequest {
			_ = conn.Send(ctx, jsonrpc.NewErrorResponse(msg.ID, jsonrpc.NewError(jsonrpc.RequestFailed, "client said no", nil)))
		}
	})); err != nil {
		t.Fatalf("SetHandler: %v", err)
	}
	rpcErr := callError(t, h.client, "test/fail", `{}`)
	if rpcErr.Code != jsonrpc.RequestFailed || rpcErr.Message != "client said no" {
		t.Fatalf("server response error = %+v, want propagated RequestFailed", rpcErr)
	}
	clientErr := <-clientErrCh
	typed, ok := errors.AsType[*server.ClientError](clientErr)
	if !ok {
		t.Fatalf("client error = %T %v, want *server.ClientError", clientErr, clientErr)
	}
	if typed.Method != lsp318.WindowShowMessageRequest.Method() {
		t.Fatalf("client error method = %q", typed.Method)
	}
	rpcCause, ok := errors.AsType[*jsonrpc.Error](clientErr)
	if !ok || rpcCause.Code != jsonrpc.RequestFailed || rpcCause.Message != "client said no" {
		t.Fatalf("wrapped client error = %+v, want *jsonrpc.Error", rpcCause)
	}
	waitForLeakCount(t, baseline)
}

func TestClientCallClosedConnectionFailsPendingCallTyped(t *testing.T) {
	baseline := leakCount()
	synctest.Test(t, func(t *testing.T) {
		requestSeen := make(chan struct{})
		callErrCh := make(chan error, 1)
		srv := newTestServer(t, server.Options{Name: "client-closed"})
		if err := srv.HandleRawRequest("test/pending", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			_, err := session.Client().Call(ctx, lsp318.WindowShowMessageRequest, lsp318.ShowMessageRequestParams{
				Type:    lsp318.MessageTypeInfo,
				Message: "wait",
			})
			callErrCh <- err
			return nil, err
		}); err != nil {
			t.Fatalf("HandleRawRequest: %v", err)
		}
		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, minimalInitialize)
		if err := h.client.SetHandler(jsonrpc.HandlerFunc(func(_ context.Context, _ *jsonrpc.Conn, msg *jsonrpc.Message) {
			if msg.Kind == jsonrpc.KindRequest {
				close(requestSeen)
			}
		})); err != nil {
			t.Fatalf("SetHandler: %v", err)
		}
		rawDone := make(chan struct{})
		go func() {
			_, _ = callRaw(h.client, "test/pending", `{}`)
			close(rawDone)
		}()
		<-requestSeen
		if err := h.client.Close(); err != nil {
			t.Fatalf("client.Close: %v", err)
		}
		callErr := <-callErrCh
		if callErr == nil {
			t.Fatalf("pending client call succeeded, want closure error")
		}
		if _, ok := errors.AsType[*server.ClientError](callErr); !ok {
			t.Fatalf("pending call error = %T %v, want *server.ClientError", callErr, callErr)
		}
		if !errors.Is(callErr, server.ErrClientClosed) {
			t.Fatalf("pending call error = %v, want ErrClientClosed", callErr)
		}
		<-rawDone
		synctest.Wait()
	})
	waitForLeakCount(t, baseline)
}

func TestClientProxyImplementsWorkspaceConfigurationSource(t *testing.T) {
	baseline := leakCount()
	recorder := &wireRecorder{
		respond: func(method string, _ string) string {
			if method == lsp318.WorkspaceConfiguration.Method() {
				return `[{"enabled":true}]`
			}
			return "null"
		},
	}
	srv := newTestServer(t, server.Options{Name: "client-config"})
	if err := srv.HandleRawRequest("test/config", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		var source workspace.ConfigurationSource = session.Client()
		config := workspace.NewConfiguration(workspace.ConfigurationOptions{Source: source, Supported: true})
		value, err := config.Get(ctx, "tiny")
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(value.Bytes())) != `{"enabled":true}` {
			return nil, errors.New("unexpected configuration value")
		}
		cached, err := config.Get(ctx, "tiny")
		if err != nil || strings.TrimSpace(string(cached.Bytes())) != `{"enabled":true}` {
			return nil, errors.New("configuration cache miss")
		}
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	initializeSession(t, h, minimalInitialize)
	if err := h.client.SetHandler(recorder.handler()); err != nil {
		t.Fatalf("SetHandler: %v", err)
	}
	if result := callOK(t, h.client, "test/config", `{}`); string(result) != "true" {
		t.Fatalf("test/config = %s, want true", result)
	}
	h.close(t)
	events := recorder.snapshot()
	if len(events) != 1 || events[0].Method != "workspace/configuration" || events[0].Kind != jsonrpc.KindRequest {
		t.Fatalf("client requests = %+v, want one workspace/configuration call", events)
	}
	if !strings.Contains(events[0].Params, `{"items":[{"section":"tiny"}]}`) {
		t.Fatalf("configuration params = %s", events[0].Params)
	}
	waitForLeakCount(t, baseline)
}

func TestClientCallRejectsInvalidDescriptor(t *testing.T) {
	srv := newTestServer(t, server.Options{Name: "client-invalid"})
	if err := srv.HandleRawRequest("test/invalid", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		_, err := session.Client().Call(ctx, lsp318.TextDocumentHover, lsp318.HoverParams{})
		if !errors.Is(err, server.ErrInvalidClientMethod) {
			return nil, errors.New("wrong-direction method should return ErrInvalidClientMethod")
		}
		if _, ok := errors.AsType[*server.ClientError](err); !ok {
			return nil, errors.New("wrong-direction error should be *ClientError")
		}
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	defer h.close(t)
	initializeSession(t, h, minimalInitialize)
	if result := callOK(t, h.client, "test/invalid", `{}`); string(result) != "true" {
		t.Fatalf("test/invalid = %s, want true", result)
	}
}
