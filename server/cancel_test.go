package server_test

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/server"
)

type lockedLogBuffer struct {
	buf bytes.Buffer
	mu  sync.Mutex
}

func (b *lockedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestCancelRequestUsesHandlerErrorAndProducesOneResponse(t *testing.T) {
	baseline := leakCount()
	synctest.Test(t, func(t *testing.T) {
		logs := &lockedLogBuffer{}
		logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		started := make(chan struct{})
		seen := make(chan error, 1)
		srv := newTestServer(t, server.Options{Name: "cancel-error", Timeout: time.Second})
		if err := srv.HandleRawRequest("test/slow", func(ctx context.Context, _ *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			close(started)
			<-ctx.Done()
			seen <- ctx.Err()
			return nil, jsonrpc.NewError(jsonrpc.ContentModified, "document changed", nil)
		}); err != nil {
			t.Fatalf("HandleRawRequest: %v", err)
		}
		if err := srv.HandleRawRequest("test/ok", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
			return jsontext.Value(`true`), nil
		}); err != nil {
			t.Fatalf("HandleRawRequest(ok): %v", err)
		}
		h := startHarnessWithLogger(t, srv, logger)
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
		rpcErr := <-resultCh
		if rpcErr == nil || rpcErr.Code != jsonrpc.ContentModified || rpcErr.Message != "document changed" {
			t.Fatalf("cancelled request error = %+v, want handler ContentModified", rpcErr)
		}
		if err := <-seen; !errors.Is(err, context.Canceled) {
			t.Fatalf("handler context error = %v, want context.Canceled", err)
		}
		if result := callOK(t, h.client, "test/ok", `{}`); string(result) != "true" {
			t.Fatalf("test/ok after cancel = %s, want true", result)
		}
		synctest.Wait()
		if strings.Contains(logs.String(), "discarding response") {
			t.Fatalf("received duplicate response:\n%s", logs.String())
		}
	})
	waitForLeakCount(t, baseline)
}

func TestCancelWhileRequestWaitsForNotificationBarrier(t *testing.T) {
	baseline := leakCount()
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		var called atomic.Int64
		srv := newTestServer(t, server.Options{Name: "cancel-barrier"})
		if err := srv.HandleRawNotification("test/mutate", func(context.Context, *server.Session, jsontext.Value) error {
			close(entered)
			<-release
			return nil
		}); err != nil {
			t.Fatalf("HandleRawNotification: %v", err)
		}
		if err := srv.HandleRawRequest("test/slow", func(ctx context.Context, _ *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			called.Add(1)
			<-ctx.Done()
			return nil, ctx.Err()
		}); err != nil {
			t.Fatalf("HandleRawRequest: %v", err)
		}
		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, minimalInitialize)
		if err := h.client.Notify(context.Background(), "test/mutate", jsontext.Value(`{}`)); err != nil {
			t.Fatalf("test/mutate: %v", err)
		}
		<-entered

		resultCh := make(chan *jsonrpc.Error, 1)
		go func() {
			_, rpcErr := callRaw(h.client, "test/slow", `{}`)
			resultCh <- rpcErr
		}()
		synctest.Wait()
		if err := h.client.Notify(context.Background(), "$/cancelRequest", jsontext.Value(`{"id":2}`)); err != nil {
			t.Fatalf("$/cancelRequest: %v", err)
		}
		synctest.Wait()
		close(release)
		rpcErr := <-resultCh
		if rpcErr == nil || rpcErr.Code != jsonrpc.RequestCancelled {
			t.Fatalf("queued request error = %+v, want RequestCancelled", rpcErr)
		}
		if called.Load() != 0 {
			t.Fatalf("cancelled queued handler ran %d times, want 0", called.Load())
		}
	})
	waitForLeakCount(t, baseline)
}

func TestTimeoutReturnsOnceAndLateHandlerIsIgnored(t *testing.T) {
	baseline := leakCount()
	synctest.Test(t, func(t *testing.T) {
		logs := &lockedLogBuffer{}
		logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		lateDone := make(chan struct{})
		seen := make(chan error, 1)
		srv := newTestServer(t, server.Options{
			Name:    "timeout-race",
			Timeout: 10 * time.Second,
			MethodTimeouts: map[string]time.Duration{
				"test/slow": 25 * time.Millisecond,
			},
		})
		if err := srv.HandleRawRequest("test/slow", func(ctx context.Context, _ *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			<-ctx.Done()
			seen <- ctx.Err()
			time.Sleep(100 * time.Millisecond)
			close(lateDone)
			return jsontext.Value(`"late"`), nil
		}); err != nil {
			t.Fatalf("HandleRawRequest: %v", err)
		}
		if err := srv.HandleRawRequest("test/ok", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
			return jsontext.Value(`true`), nil
		}); err != nil {
			t.Fatalf("HandleRawRequest(ok): %v", err)
		}
		h := startHarnessWithLogger(t, srv, logger)
		defer h.close(t)
		initializeSession(t, h, minimalInitialize)

		rpcErr := callError(t, h.client, "test/slow", `{}`)
		if rpcErr.Code != jsonrpc.RequestCancelled || rpcErr.Message != "request timed out" {
			t.Fatalf("timeout error = %+v, want RequestCancelled request timed out", rpcErr)
		}
		if err := <-seen; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("handler context error = %v, want deadline exceeded", err)
		}
		synctest.Sleep(150 * time.Millisecond)
		<-lateDone
		if result := callOK(t, h.client, "test/ok", `{}`); string(result) != "true" {
			t.Fatalf("test/ok after late handler = %s, want true", result)
		}
		synctest.Wait()
		if strings.Contains(logs.String(), "discarding response") {
			t.Fatalf("received duplicate response after timeout:\n%s", logs.String())
		}
	})
	waitForLeakCount(t, baseline)
}

func TestParentProcessExitCancelsHandlersAndWritesOneResponse(t *testing.T) {
	baseline := leakCount()
	synctest.Test(t, func(t *testing.T) {
		var alive atomic.Bool
		alive.Store(true)
		var polls atomic.Int64
		started := make(chan struct{})
		seen := make(chan error, 1)
		srv := newTestServer(t, server.Options{
			Name:                "parent-watch",
			WatchProcess:        true,
			ProcessPollInterval: 20 * time.Millisecond,
			ProcessAlive: func(processID int) bool {
				polls.Add(1)
				return processID == 4242 && alive.Load()
			},
		})
		if err := srv.HandleRawRequest("test/wait", func(ctx context.Context, _ *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			close(started)
			<-ctx.Done()
			seen <- ctx.Err()
			return nil, ctx.Err()
		}); err != nil {
			t.Fatalf("HandleRawRequest: %v", err)
		}
		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, `{"processId":4242,"rootUri":null,"capabilities":{}}`)

		resultCh := make(chan *jsonrpc.Error, 1)
		go func() {
			_, rpcErr := callRaw(h.client, "test/wait", `{}`)
			resultCh <- rpcErr
		}()
		<-started
		alive.Store(false)
		rpcErr := <-resultCh
		if rpcErr == nil || rpcErr.Code != jsonrpc.RequestCancelled {
			t.Fatalf("parent exit request error = %+v, want RequestCancelled", rpcErr)
		}
		if err := <-seen; !errors.Is(err, context.Canceled) {
			t.Fatalf("handler context error = %v, want context.Canceled", err)
		}
		if polls.Load() < 2 {
			t.Fatalf("process watcher polls = %d, want at least 2", polls.Load())
		}
	})
	waitForLeakCount(t, baseline)
}

func TestProcessWatchDisabledDoesNotPoll(t *testing.T) {
	baseline := leakCount()
	var polls atomic.Int64
	srv := newTestServer(t, server.Options{
		Name:                "parent-watch-off",
		ProcessPollInterval: time.Millisecond,
		ProcessAlive: func(int) bool {
			polls.Add(1)
			return false
		},
	})
	if err := srv.HandleRawRequest("test/ok", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	initializeSession(t, h, `{"processId":4242,"rootUri":null,"capabilities":{}}`)
	if result := callOK(t, h.client, "test/ok", `{}`); string(result) != "true" {
		t.Fatalf("test/ok = %s, want true", result)
	}
	h.close(t)
	if polls.Load() != 0 {
		t.Fatalf("process watcher polled %d times while disabled", polls.Load())
	}
	waitForLeakCount(t, baseline)
}
