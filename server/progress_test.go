package server_test

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

type wireEvent struct {
	Method string
	Params string
	Kind   jsonrpc.MessageKind
}

type wireRecorder struct {
	sendErr error
	respond func(method string, params string) string
	events  []wireEvent
	mu      sync.Mutex
}

func (r *wireRecorder) handler() jsonrpc.Handler {
	return jsonrpc.HandlerFunc(func(ctx context.Context, conn *jsonrpc.Conn, msg *jsonrpc.Message) {
		r.mu.Lock()
		r.events = append(r.events, wireEvent{Kind: msg.Kind, Method: msg.Method, Params: string(msg.Params)})
		respond := r.respond
		r.mu.Unlock()
		if msg.Kind != jsonrpc.KindRequest {
			return
		}
		result := "null"
		if respond != nil {
			if response := respond(msg.Method, string(msg.Params)); response != "" {
				result = response
			}
		}
		if err := conn.Send(ctx, jsonrpc.NewResponse(msg.ID, jsontext.Value(result))); err != nil {
			r.mu.Lock()
			r.sendErr = err
			r.mu.Unlock()
		}
	})
}

func (r *wireRecorder) snapshot() []wireEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := append([]wireEvent(nil), r.events...)
	return result
}

func (r *wireRecorder) err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sendErr
}

func TestWorkDoneProgressCreatesTokenAndOrdersBeginReportEnd(t *testing.T) {
	baseline := leakCount()
	recorder := &wireRecorder{}
	srv := newTestServer(t, server.Options{Name: "progress"})
	var tokenSeen lsp318.ProgressToken
	if err := srv.HandleRawRequest("test/work", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		progress, err := session.StartWorkDoneProgress(ctx, lsp318.ProgressToken{}, lsp318.WorkDoneProgressBegin{
			Title:      "Indexing",
			Message:    new("starting"),
			Percentage: new(uint32(10)),
		})
		if err != nil {
			return nil, err
		}
		if !progress.Supported() {
			return nil, errors.New("progress should be supported")
		}
		tokenSeen = progress.Token()
		if err = progress.Report(ctx, lsp318.WorkDoneProgressReport{Message: new("halfway"), Percentage: new(uint32(50))}); err != nil {
			return nil, err
		}
		if err = progress.End(ctx, lsp318.WorkDoneProgressEnd{Message: new("done")}); err != nil {
			return nil, err
		}
		if err = progress.End(ctx, lsp318.WorkDoneProgressEnd{Message: new("again")}); err != nil {
			return nil, err
		}
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	initializeSession(t, h, `{"processId":null,"rootUri":null,"capabilities":{"window":{"workDoneProgress":true}}}`)
	if err := h.client.SetHandler(recorder.handler()); err != nil {
		t.Fatalf("SetHandler: %v", err)
	}
	if result := callOK(t, h.client, "test/work", `{}`); string(result) != "true" {
		t.Fatalf("test/work = %s, want true", result)
	}
	h.close(t)
	if err := recorder.err(); err != nil {
		t.Fatalf("client response send error: %v", err)
	}
	events := recorder.snapshot()
	if len(events) != 4 {
		t.Fatalf("wire events = %+v, want create plus begin/report/end", events)
	}
	if events[0].Kind != jsonrpc.KindRequest || events[0].Method != "window/workDoneProgress/create" {
		t.Fatalf("first event = %+v, want window/workDoneProgress/create request", events[0])
	}
	if !strings.Contains(events[0].Params, `"token":"parlando/progress/1"`) {
		t.Fatalf("create params = %s, want server token", events[0].Params)
	}
	if tokenSeen.Value != "parlando/progress/1" {
		t.Fatalf("returned token = %#v, want parlando/progress/1", tokenSeen)
	}
	wantKinds := []string{"begin", "report", "end"}
	for i, wantKind := range wantKinds {
		event := events[i+1]
		if event.Kind != jsonrpc.KindNotification || event.Method != "$/progress" {
			t.Fatalf("event %d = %+v, want $/progress notification", i+1, event)
		}
		var params lsp318.ProgressParams
		if err := json.Unmarshal(jsontext.Value(event.Params), &params); err != nil {
			t.Fatalf("decode progress params: %v", err)
		}
		if params.Token.Value != "parlando/progress/1" {
			t.Fatalf("progress token = %#v, want parlando/progress/1", params.Token)
		}
		var value struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(params.Value.Bytes(), &value); err != nil {
			t.Fatalf("decode progress value: %v", err)
		}
		if value.Kind != wantKind {
			t.Fatalf("progress %d kind = %q, want %q", i, value.Kind, wantKind)
		}
	}
	waitForLeakCount(t, baseline)
}

func TestWorkDoneProgressClientTokenSkipsCreateAndEndsOnce(t *testing.T) {
	baseline := leakCount()
	recorder := &wireRecorder{}
	srv := newTestServer(t, server.Options{Name: "progress-client-token"})
	if err := srv.HandleRawRequest("test/work", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		progress, err := session.StartWorkDoneProgress(ctx, lsp318.NewProgressTokenFromString("client-token"), lsp318.WorkDoneProgressBegin{Title: "Build"})
		if err != nil {
			return nil, err
		}
		if err = progress.Report(ctx, lsp318.WorkDoneProgressReport{Message: new("working")}); err != nil {
			return nil, err
		}
		var group sync.WaitGroup
		errs := make(chan error, 8)
		for range 8 {
			group.Go(func() {
				errs <- progress.End(ctx, lsp318.WorkDoneProgressEnd{Message: new("finished")})
			})
		}
		group.Wait()
		close(errs)
		for endErr := range errs {
			if endErr != nil {
				return nil, endErr
			}
		}
		if err = progress.Report(ctx, lsp318.WorkDoneProgressReport{Message: new("after")}); !errors.Is(err, server.ErrProgressEnded) {
			return nil, errors.New("report after end should return ErrProgressEnded")
		}
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	initializeSession(t, h, `{"processId":null,"rootUri":null,"capabilities":{"window":{"workDoneProgress":true}}}`)
	if err := h.client.SetHandler(recorder.handler()); err != nil {
		t.Fatalf("SetHandler: %v", err)
	}
	if result := callOK(t, h.client, "test/work", `{}`); string(result) != "true" {
		t.Fatalf("test/work = %s, want true", result)
	}
	h.close(t)
	events := recorder.snapshot()
	if len(events) != 3 {
		t.Fatalf("wire events = %+v, want begin/report/one end without create", events)
	}
	wantKinds := []string{"begin", "report", "end"}
	for i, event := range events {
		if event.Kind != jsonrpc.KindNotification || event.Method != "$/progress" {
			t.Fatalf("event %d = %+v, want $/progress", i, event)
		}
		if !strings.Contains(event.Params, `"token":"client-token"`) {
			t.Fatalf("event %d params = %s, want client token", i, event.Params)
		}
		if !strings.Contains(event.Params, `"kind":"`+wantKinds[i]+`"`) {
			t.Fatalf("event %d params = %s, want kind %s", i, event.Params, wantKinds[i])
		}
	}
	waitForLeakCount(t, baseline)
}

func TestProgressUnsupportedEmitsNothing(t *testing.T) {
	baseline := leakCount()
	recorder := &wireRecorder{}
	srv := newTestServer(t, server.Options{Name: "progress-unsupported"})
	if err := srv.HandleRawRequest("test/work", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		work, err := session.StartWorkDoneProgress(ctx, lsp318.ProgressToken{}, lsp318.WorkDoneProgressBegin{Title: "Hidden"})
		if err != nil {
			return nil, err
		}
		if work.Supported() {
			return nil, errors.New("work progress reported supported")
		}
		if err = work.Report(ctx, lsp318.WorkDoneProgressReport{Message: new("hidden")}); err != nil {
			return nil, err
		}
		if err = work.End(ctx, lsp318.WorkDoneProgressEnd{}); err != nil {
			return nil, err
		}
		partial, err := session.StartPartialResultProgress(lsp318.NewProgressTokenFromString("partial"))
		if err != nil {
			return nil, err
		}
		if partial.Supported() {
			return nil, errors.New("partial progress reported supported")
		}
		if err = partial.Report(ctx, "chunk"); err != nil {
			return nil, err
		}
		partial.End(ctx)
		partial.End(ctx)
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	initializeSession(t, h, minimalInitialize)
	if err := h.client.SetHandler(recorder.handler()); err != nil {
		t.Fatalf("SetHandler: %v", err)
	}
	if result := callOK(t, h.client, "test/work", `{}`); string(result) != "true" {
		t.Fatalf("test/work = %s, want true", result)
	}
	h.close(t)
	if events := recorder.snapshot(); len(events) != 0 {
		t.Fatalf("unsupported client received wire events: %+v", events)
	}
	waitForLeakCount(t, baseline)
}

func TestPartialResultProgressGatesReportsAndReleasesTokenOnce(t *testing.T) {
	baseline := leakCount()
	recorder := &wireRecorder{}
	srv := newTestServer(t, server.Options{Name: "partial-progress"})
	if err := srv.HandleRawRequest("test/partial", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
		if _, err := session.StartPartialResultProgress(lsp318.ProgressToken{}); !errors.Is(err, server.ErrInvalidProgressToken) {
			return nil, errors.New("zero partial token should return ErrInvalidProgressToken")
		}
		if _, err := session.StartPartialResultProgress(lsp318.ProgressToken{Value: int64(7)}); !errors.Is(err, server.ErrInvalidProgressToken) {
			return nil, errors.New("invalid token type should return ErrInvalidProgressToken")
		}
		token := lsp318.NewProgressTokenFromString("partial-token")
		progress, err := session.StartPartialResultProgress(token)
		if err != nil {
			return nil, err
		}
		if !progress.Supported() || progress.Token().Value != "partial-token" {
			return nil, errors.New("partial progress token/support mismatch")
		}
		if _, err = session.StartPartialResultProgress(token); !errors.Is(err, server.ErrProgressTokenInUse) {
			return nil, errors.New("duplicate active token should return ErrProgressTokenInUse")
		}
		if err = progress.Report(ctx, "one"); err != nil {
			return nil, err
		}
		if err = progress.Report(ctx, []int{2, 3}); err != nil {
			return nil, err
		}
		progress.End(ctx)
		progress.End(ctx)
		if err = progress.Report(ctx, "late"); !errors.Is(err, server.ErrProgressEnded) {
			return nil, errors.New("report after partial end should fail")
		}
		reused, err := session.StartPartialResultProgress(token)
		if err != nil {
			return nil, err
		}
		if err = reused.Report(ctx, "reused"); err != nil {
			return nil, err
		}
		reused.End(ctx)
		return jsontext.Value(`true`), nil
	}); err != nil {
		t.Fatalf("HandleRawRequest: %v", err)
	}
	h := startHarness(t, srv)
	initializeSession(t, h, `{"processId":null,"rootUri":null,"capabilities":{"window":{"workDoneProgress":true}}}`)
	if err := h.client.SetHandler(recorder.handler()); err != nil {
		t.Fatalf("SetHandler: %v", err)
	}
	if result := callOK(t, h.client, "test/partial", `{}`); string(result) != "true" {
		t.Fatalf("test/partial = %s, want true", result)
	}
	h.close(t)
	events := recorder.snapshot()
	if len(events) != 3 {
		t.Fatalf("wire events = %+v, want three partial reports", events)
	}
	wantValues := []string{`"one"`, `[2,3]`, `"reused"`}
	for i, event := range events {
		if event.Kind != jsonrpc.KindNotification || event.Method != "$/progress" {
			t.Fatalf("event %d = %+v, want $/progress", i, event)
		}
		var params lsp318.ProgressParams
		if err := json.Unmarshal(jsontext.Value(event.Params), &params); err != nil {
			t.Fatalf("decode progress params: %v", err)
		}
		if params.Token.Value != "partial-token" {
			t.Fatalf("event %d token = %#v, want partial-token", i, params.Token)
		}
		if string(params.Value.Bytes()) != wantValues[i] {
			t.Fatalf("event %d value = %s, want %s", i, params.Value.Bytes(), wantValues[i])
		}
	}
	waitForLeakCount(t, baseline)
}

func TestProgressTerminatesOnCancelledRequest(t *testing.T) {
	baseline := leakCount()
	synctest.Test(t, func(t *testing.T) {
		recorder := &wireRecorder{}
		started := make(chan struct{})
		srv := newTestServer(t, server.Options{Name: "progress-cancel"})
		if err := srv.HandleRawRequest("test/work", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			progress, err := session.StartWorkDoneProgress(ctx, lsp318.NewProgressTokenFromString("cancel-token"), lsp318.WorkDoneProgressBegin{Title: "Waiting"})
			if err != nil {
				return nil, err
			}
			defer func() { _ = progress.End(ctx, lsp318.WorkDoneProgressEnd{}) }()
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}); err != nil {
			t.Fatalf("HandleRawRequest: %v", err)
		}
		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, `{"processId":null,"rootUri":null,"capabilities":{"window":{"workDoneProgress":true}}}`)
		if err := h.client.SetHandler(recorder.handler()); err != nil {
			t.Fatalf("SetHandler: %v", err)
		}
		resultCh := make(chan *jsonrpc.Error, 1)
		go func() {
			_, rpcErr := callRaw(h.client, "test/work", `{}`)
			resultCh <- rpcErr
		}()
		<-started
		if err := h.client.Notify(context.Background(), "$/cancelRequest", jsontext.Value(`{"id":2}`)); err != nil {
			t.Fatalf("$/cancelRequest: %v", err)
		}
		rpcErr := <-resultCh
		if rpcErr == nil || rpcErr.Code != jsonrpc.RequestCancelled {
			t.Fatalf("cancel error = %+v, want RequestCancelled", rpcErr)
		}
		synctest.Wait()
		events := recorder.snapshot()
		if len(events) != 2 {
			t.Fatalf("wire events = %+v, want begin and one end", events)
		}
		for i, wantKind := range []string{"begin", "end"} {
			if events[i].Kind != jsonrpc.KindNotification || events[i].Method != "$/progress" || !strings.Contains(events[i].Params, `"kind":"`+wantKind+`"`) {
				t.Fatalf("event %d = %+v, want progress %s", i, events[i], wantKind)
			}
		}
	})
	waitForLeakCount(t, baseline)
}
