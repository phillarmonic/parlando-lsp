package server_test

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"log/slog"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

func TestMiddlewareOrderAndPprofLabel(t *testing.T) {
	var mu sync.Mutex
	var events []string
	record := func(event string) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
	}
	makeMiddleware := func(name string) server.Middleware {
		return func(ctx context.Context, session *server.Session, method string, params jsontext.Value, next server.Next) (jsontext.Value, error) {
			if session == nil || method == "" {
				return nil, context.Canceled
			}
			record(name + "-before")
			result, err := next(ctx, params)
			record(name + "-after")
			return result, err
		}
	}
	srv := newTestServer(t, server.Options{
		Name:       "middleware",
		Middleware: []server.Middleware{makeMiddleware("m1"), makeMiddleware("m2")},
	})
	if err := srv.HandleRawRequest("test/labels", func(ctx context.Context, _ *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		record("handler")
		labels := make(map[string]string)
		pprof.ForLabels(ctx, func(key, value string) bool {
			labels[key] = value
			return true
		})
		if len(labels) != 1 || labels["lsp.method"] != "test/labels" {
			return nil, jsonrpc.NewError(jsonrpc.InternalError, "unexpected labels", nil)
		}
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	defer h.close(t)
	initializeSession(t, h, minimalInitialize)

	mu.Lock()
	events = nil
	mu.Unlock()
	if result := callOK(t, h.client, "test/labels", `{}`); string(result) != "true" {
		t.Fatalf("test/labels = %s, want true", result)
	}
	mu.Lock()
	got := append([]string(nil), events...)
	mu.Unlock()
	want := []string{"m1-before", "m2-before", "handler", "m2-after", "m1-after"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("middleware order = %v, want %v", got, want)
	}
}

type orderRecorder struct {
	events []string
	mu     sync.Mutex
}

func (r *orderRecorder) add(event string) {
	r.mu.Lock()
	r.events = append(r.events, event)
	r.mu.Unlock()
}

func (r *orderRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

func TestMutationNotificationsPrecedeLaterRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := &orderRecorder{}
		started := make(chan struct{})
		release := make(chan struct{})
		srv := newTestServer(t, server.Options{Name: "ordering"})
		if err := srv.HandleRawNotification("test/mutate", func(_ context.Context, _ *server.Session, _ jsontext.Value) error {
			close(started)
			<-release
			recorder.add("mutate")
			return nil
		}); err != nil {
			t.Fatalf("HandleRawNotification: %v", err)
		}
		if err := srv.HandleRawRequest("test/read", func(_ context.Context, _ *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			recorder.add("request")
			return jsontext.Value(`true`), nil
		}); err != nil {
			t.Fatalf("HandleRawRequest: %v", err)
		}
		if err := srv.HandleRawRequest("test/text", func(_ context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			snapshot, ok := session.Snapshot("file:///doc.go")
			if !ok {
				return nil, jsonrpc.NewError(jsonrpc.InternalError, "missing snapshot", nil)
			}
			return json.Marshal(snapshot.Text())
		}); err != nil {
			t.Fatalf("HandleRawRequest(text): %v", err)
		}
		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, minimalInitialize)

		if err := h.client.Notify(context.Background(), "test/mutate", jsontext.Value(`{}`)); err != nil {
			t.Fatalf("test/mutate: %v", err)
		}
		<-started
		type callResult struct {
			err error
		}
		requestDone := make(chan callResult, 1)
		go func() {
			_, rpcErr := callRaw(h.client, "test/read", `{}`)
			var err error
			if rpcErr != nil {
				err = rpcErr
			}
			requestDone <- callResult{err: err}
		}()
		synctest.Wait()
		select {
		case result := <-requestDone:
			t.Fatalf("request completed before notification: err=%v", result.err)
		default:
		}
		if got := recorder.snapshot(); len(got) != 0 {
			t.Fatalf("events before release = %v, want none", got)
		}
		close(release)
		result := <-requestDone
		if result.err != nil {
			t.Fatalf("test/read error: %v", result.err)
		}
		if got := strings.Join(recorder.snapshot(), ","); got != "mutate,request" {
			t.Fatalf("event order = %q, want mutate,request", got)
		}

		if err := h.client.Notify(context.Background(), "textDocument/didOpen", jsontext.Value(
			`{"textDocument":{"uri":"file:///doc.go","languageId":"go","version":1,"text":"old"}}`)); err != nil {
			t.Fatalf("didOpen: %v", err)
		}
		if err := h.client.Notify(context.Background(), "textDocument/didChange", jsontext.Value(
			`{"textDocument":{"uri":"file:///doc.go","version":2},"contentChanges":[{"text":"new"}]}`)); err != nil {
			t.Fatalf("didChange: %v", err)
		}
		if result := callOK(t, h.client, "test/text", `{}`); string(result) != `"new"` {
			t.Fatalf("snapshot text = %s, want new", result)
		}
	})
}

func TestPanicRecoveryReturnsInternalErrorAndLogs(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv := newTestServer(t, server.Options{Name: "panic", Logger: logger})
	if err := srv.HandleRawRequest("test/panic", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		panic("secret /tmp/source.go:42")
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	if err := srv.HandleRawNotification("test/panic-note", func(context.Context, *server.Session, jsontext.Value) error {
		panic("notification secret")
	}); err != nil {
		t.Fatalf("HandleRawNotification: %v", err)
	}
	if err := srv.HandleRawRequest("test/ok", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest(ok): %v", err)
	}
	h := startHarness(t, srv)
	defer h.close(t)
	initializeSession(t, h, minimalInitialize)

	rpcErr := callError(t, h.client, "test/panic", `{}`)
	if rpcErr.Code != jsonrpc.InternalError {
		t.Fatalf("panic error code = %d, want InternalError", rpcErr.Code)
	}
	if strings.Contains(rpcErr.Message, "secret") || strings.Contains(rpcErr.Message, "/tmp") || strings.Contains(rpcErr.Message, "goroutine") || strings.Contains(rpcErr.Message, "panic") {
		t.Fatalf("panic message leaked details: %q", rpcErr.Message)
	}
	if len(rpcErr.Data) != 0 {
		t.Fatalf("panic error data = %s, want none", rpcErr.Data)
	}
	if err := h.client.Notify(context.Background(), "test/panic-note", jsontext.Value(`{}`)); err != nil {
		t.Fatalf("test/panic-note: %v", err)
	}
	if result := callOK(t, h.client, "test/ok", `{}`); string(result) != "true" {
		t.Fatalf("test/ok after notification panic = %s, want true", result)
	}
	logText := logs.String()
	if !strings.Contains(logText, "test/panic") || !strings.Contains(logText, "id=2") {
		t.Fatalf("panic log missing method or request id:\n%s", logText)
	}
	if !strings.Contains(logText, "test/panic-note") || !strings.Contains(logText, "session=session-1") {
		t.Fatalf("notification panic log missing method or session:\n%s", logText)
	}
}

func TestOutboundCancellationAndTimeout(t *testing.T) {
	t.Run("cancel request", func(t *testing.T) {
		t.Helper()
		started := make(chan struct{})
		seen := make(chan error, 1)
		srv := newTestServer(t, server.Options{Name: "cancel"})
		if err := srv.HandleRawRequest("test/slow", func(ctx context.Context, _ *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			close(started)
			<-ctx.Done()
			seen <- ctx.Err()
			return nil, ctx.Err()
		}); err != nil {
			t.Fatalf("HandleRawRequest: %v", err)
		}
		if err := srv.HandleRawRequest("test/ok", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
			return jsontext.Value(`true`), nil
		}); err != nil {
			t.Fatalf("HandleRawRequest(ok): %v", err)
		}
		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, minimalInitialize)
		resultCh := make(chan *jsonrpc.Error, 1)
		go func() {
			_, rpcErr := callRaw(h.client, "test/slow", `{}`)
			resultCh <- rpcErr
		}()
		<-started
		if err := h.client.Notify(context.Background(), "$/cancelRequest", jsontext.Value(`{"id":2}`)); err != nil {
			t.Fatalf("$/cancelRequest: %v", err)
		}
		if err := <-seen; err == nil || !strings.Contains(err.Error(), "canceled") {
			t.Fatalf("handler context error = %v, want canceled", err)
		}
		rpcErr := <-resultCh
		if rpcErr == nil || rpcErr.Code != jsonrpc.RequestCancelled {
			t.Fatalf("cancelled request error = %+v, want RequestCancelled", rpcErr)
		}
		if result := callOK(t, h.client, "test/ok", `{}`); string(result) != "true" {
			t.Fatalf("test/ok after cancel = %s, want true", result)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			seen := make(chan error, 1)
			srv := newTestServer(t, server.Options{Name: "timeout", Timeout: 50 * time.Millisecond})
			if err := srv.HandleRawRequest("test/slow", func(ctx context.Context, _ *server.Session, _ jsontext.Value) (jsontext.Value, error) {
				<-ctx.Done()
				seen <- ctx.Err()
				return nil, ctx.Err()
			}); err != nil {
				t.Fatalf("HandleRawRequest: %v", err)
			}
			h := startHarness(t, srv)
			defer h.close(t)
			initializeSession(t, h, minimalInitialize)
			rpcErr := callError(t, h.client, "test/slow", `{}`)
			if rpcErr.Code != jsonrpc.RequestCancelled {
				t.Fatalf("timeout code = %d, want RequestCancelled", rpcErr.Code)
			}
			if rpcErr.Message != "request timed out" {
				t.Fatalf("timeout message = %q", rpcErr.Message)
			}
			if err := <-seen; !strings.Contains(err.Error(), "deadline") {
				t.Fatalf("handler context error = %v, want deadline exceeded", err)
			}
		})
	})
}

func TestServeContextCancellationCancelsHandlers(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	srv := newTestServer(t, server.Options{Name: "cancel-ctx"})
	if err := srv.HandleRawRequest("test/wait", func(ctx context.Context, _ *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	defer h.close(t)
	initializeSession(t, h, minimalInitialize)
	requestDone := make(chan struct{})
	go func() {
		_, _ = callRaw(h.client, "test/wait", `{}`)
		close(requestDone)
	}()
	<-started
	h.cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatalf("handler context was not cancelled")
	}
	if err := h.waitServe(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("Serve after context cancel = %v, want context.Canceled", err)
	}
	select {
	case <-requestDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("client call did not finish after cancellation")
	}
}

func TestServeExistingConnectionAndNoLeaks(t *testing.T) {
	baseline := leakCount()
	if baseline < 0 {
		t.Fatalf("goroutineleak profile unavailable")
	}
	srv := newTestServer(t, server.Options{Name: "existing"})
	if err := srv.HandleRequest(lsp318.TextDocumentHover, func(context.Context, *server.Session, lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		return protocol.NullOf[lsp318.Hover](), nil
	}); err != nil {
		t.Fatalf("HandleRequest: %v", err)
	}
	h := startExistingConnHarness(t, srv)
	defer h.close(t)
	initializeSession(t, h, minimalInitialize)
	if result := callOK(t, h.client, "textDocument/hover", `{"textDocument":{"uri":"file:///a.go"},"position":{"line":0,"character":0}}`); string(result) != "null" {
		t.Fatalf("hover = %s, want null", result)
	}
	if result := callOK(t, h.client, "shutdown", ""); string(result) != "null" {
		t.Fatalf("shutdown = %s, want null", result)
	}
	notifyExit(t, h.client)
	if err := h.waitServe(t); err != nil {
		t.Fatalf("Serve existing conn = %v, want nil", err)
	}
	h.close(t)

	after := leakCount()
	if after > baseline {
		t.Fatalf("leaked goroutines: baseline %d, after %d", baseline, after)
	}
}
