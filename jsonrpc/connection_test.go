package jsonrpc

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type lockedBuffer struct {
	buf bytes.Buffer
	mu  sync.Mutex
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type callOutcome struct {
	err    error
	result jsontext.Value
}

func newConnPair(t *testing.T, handler Handler, logger *slog.Logger) (*Conn, net.Conn, *FrameReader, *FrameWriter) {
	t.Helper()
	connSide, peerSide := net.Pipe()
	rpcConn, err := NewConn(ConnOptions{Stream: connSide, Handler: handler, Logger: logger})
	if err != nil {
		_ = connSide.Close()
		_ = peerSide.Close()
		t.Fatalf("NewConn() error = %v", err)
	}
	t.Cleanup(func() {
		_ = rpcConn.Close()
		_ = peerSide.Close()
	})
	return rpcConn, peerSide, NewFrameReader(peerSide), NewFrameWriter(peerSide)
}

func readPeerMessage(t *testing.T, reader *FrameReader) *Message {
	t.Helper()
	body, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("peer ReadFrame() error = %v", err)
	}
	msg, err := DecodeMessage(body)
	if err != nil {
		t.Fatalf("peer DecodeMessage() error = %v", err)
	}
	return msg
}

func writePeerMessage(t *testing.T, writer *FrameWriter, msg *Message) {
	t.Helper()
	body, err := EncodeMessage(msg)
	if err != nil {
		t.Fatalf("EncodeMessage() error = %v", err)
	}
	if err := writer.WriteFrame(body); err != nil {
		t.Fatalf("peer WriteFrame() error = %v", err)
	}
}

func parseGoroutineLeakCount(t *testing.T, profile string) int {
	t.Helper()
	const prefix = "goroutineleak profile: total "
	_, rest, found := strings.Cut(profile, prefix)
	if !found {
		t.Fatalf("goroutineleak profile missing header: %q", profile)
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		t.Fatalf("goroutineleak profile missing count: %q", profile)
	}
	count, err := strconv.Atoi(fields[0])
	if err != nil {
		t.Fatalf("goroutineleak count %q: %v", fields[0], err)
	}
	return count
}

func assertNoGoroutineLeaks(t *testing.T, baseline int) {
	t.Helper()
	profile := pprof.Lookup("goroutineleak")
	if profile == nil {
		t.Fatal("goroutineleak profile is unavailable")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		var buf bytes.Buffer
		if err := profile.WriteTo(&buf, 1); err != nil {
			t.Fatalf("goroutineleak WriteTo() error = %v", err)
		}
		leaked := parseGoroutineLeakCount(t, buf.String())
		current := runtime.NumGoroutine()
		if leaked == 0 && current <= baseline {
			return
		}
		if time.Now().After(deadline) {
			stacks := make([]byte, 1<<20)
			n := runtime.Stack(stacks, true)
			t.Fatalf("goroutine leak: profile=%d goroutines=%d want <= %d\nprofile:\n%s\nstacks:\n%s",
				leaked, current, baseline, buf.String(), stacks[:n])
		}
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}
}

func discardHandler() Handler {
	return HandlerFunc(func(context.Context, *Conn, *Message) {})
}

func TestConnCorrelatesOutOfOrderResponsesAndLogsUnknownSettledIDs(t *testing.T) {
	baseline := runtime.NumGoroutine()
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	rpcConn, peerConn, peerReader, peerWriter := newConnPair(t, discardHandler(), logger)

	const callCount = 4
	outcomes := make(chan callOutcome, callCount)
	for i := range callCount {
		go func() {
			params := jsontext.Value(fmt.Sprintf("{\"n\":%d}", i))
			result, err := rpcConn.Call(context.Background(), "test/echo", params)
			outcomes <- callOutcome{result: result, err: err}
		}()
	}

	requests := make([]*Message, 0, callCount)
	seenIDs := make(map[string]struct{}, callCount)
	for range callCount {
		req := readPeerMessage(t, peerReader)
		if !req.IsRequest() || req.Method != "test/echo" {
			t.Fatalf("peer got %+v, want request test/echo", req)
		}
		if !req.ID.IsNumber() {
			t.Fatalf("request id = %q, want numeric", req.ID.Raw())
		}
		idKey := string(req.ID.Raw())
		if _, duplicate := seenIDs[idKey]; duplicate {
			t.Fatalf("duplicate outbound id %s", idKey)
		}
		seenIDs[idKey] = struct{}{}
		requests = append(requests, req)
	}

	// Answer in reverse receipt order so every response settles out of order.
	for _, req := range slices.Backward(requests) {
		writePeerMessage(t, peerWriter, NewResponse(req.ID, req.Params))
	}

	resultsByN := make(map[string]callOutcome, callCount)
	for range callCount {
		outcome := <-outcomes
		if outcome.err != nil {
			t.Fatalf("Call() error = %v", outcome.err)
		}
		resultsByN[string(outcome.result)] = outcome
	}
	for i := range callCount {
		want := fmt.Sprintf("{\"n\":%d}", i)
		if _, ok := resultsByN[want]; !ok {
			t.Fatalf("missing result %s; got %v", want, resultsByN)
		}
	}

	// Unknown and already-settled responses must be discarded and logged
	// without disturbing a later call.
	writePeerMessage(t, peerWriter, NewResponse(IntegerID(999), jsontext.Value("{\"unknown\":true}")))
	writePeerMessage(t, peerWriter, NewResponse(requests[0].ID, jsontext.Value("{\"duplicate\":true}")))

	nextOutcome := make(chan callOutcome, 1)
	go func() {
		result, err := rpcConn.Call(context.Background(), "test/after", jsontext.Value("{\"ok\":1}"))
		nextOutcome <- callOutcome{result: result, err: err}
	}()
	nextReq := readPeerMessage(t, peerReader)
	if !nextReq.IsRequest() || nextReq.Method != "test/after" {
		t.Fatalf("peer got %+v, want request test/after", nextReq)
	}
	writePeerMessage(t, peerWriter, NewResponse(nextReq.ID, jsontext.Value("{\"still\":\"works\"}")))
	next := <-nextOutcome
	if next.err != nil {
		t.Fatalf("Call() after stray responses error = %v", next.err)
	}
	if string(next.result) != "{\"still\":\"works\"}" {
		t.Fatalf("result = %s, want still works", next.result)
	}
	logged := logs.String()
	if got := strings.Count(logged, "discarding response for unknown or settled id"); got < 2 {
		t.Fatalf("unknown/settled response log count = %d, want at least 2; logs:\n%s", got, logged)
	}
	if !strings.Contains(logged, "id=999") || !strings.Contains(logged, "id="+string(requests[0].ID.Raw())) {
		t.Fatalf("logs missing discarded ids:\n%s", logged)
	}

	if err := rpcConn.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := rpcConn.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	_ = peerConn.Close()
	assertNoGoroutineLeaks(t, baseline)
}

func TestConnOutboundCancellationEmitsCancelRequestOnce(t *testing.T) {
	baseline := runtime.NumGoroutine()

	synctest.Test(t, func(t *testing.T) {
		logs := &lockedBuffer{}
		logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		rpcConn, _, peerReader, peerWriter := newConnPair(t, discardHandler(), logger)

		ctx, cancel := context.WithCancel(context.Background())
		outcomeCh := make(chan callOutcome, 1)
		go func() {
			result, err := rpcConn.Call(ctx, "test/slow", jsontext.Value("{\"wait\":true}"))
			outcomeCh <- callOutcome{result: result, err: err}
		}()

		req := readPeerMessage(t, peerReader)
		if !req.IsRequest() || req.Method != "test/slow" || string(req.ID.Raw()) != "1" {
			t.Fatalf("first request = %+v, want test/slow id 1", req)
		}

		cancel()
		outcome := <-outcomeCh
		if !errors.Is(outcome.err, context.Canceled) {
			t.Fatalf("Call() error = %v, want context.Canceled", outcome.err)
		}

		cancelNotification := readPeerMessage(t, peerReader)
		if !cancelNotification.IsNotification() || cancelNotification.Method != "$/cancelRequest" {
			t.Fatalf("cancel frame = %+v, want $/cancelRequest notification", cancelNotification)
		}
		if string(cancelNotification.Params) != "{\"id\":1}" {
			t.Fatalf("cancel params = %s, want {\"id\":1}", cancelNotification.Params)
		}

		// A late response for the cancelled id is discarded and logged.
		writePeerMessage(t, peerWriter, NewResponse(req.ID, jsontext.Value("{\"late\":true}")))

		go func() {
			result, err := rpcConn.Call(context.Background(), "test/next", nil)
			outcomeCh <- callOutcome{result: result, err: err}
		}()
		nextReq := readPeerMessage(t, peerReader)
		if !nextReq.IsRequest() || nextReq.Method != "test/next" || string(nextReq.ID.Raw()) != "2" {
			t.Fatalf("next frame = %+v, want test/next id 2 (no duplicate cancel notification)", nextReq)
		}
		writePeerMessage(t, peerWriter, NewResponse(nextReq.ID, jsontext.Value("true")))
		nextOutcome := <-outcomeCh
		if nextOutcome.err != nil || string(nextOutcome.result) != "true" {
			t.Fatalf("next Call() = (%s, %v), want (true, nil)", nextOutcome.result, nextOutcome.err)
		}

		if got := strings.Count(logs.String(), "discarding response for unknown or settled id"); got != 1 {
			t.Fatalf("discarded response log count = %d, want 1; logs:\n%s", got, logs.String())
		}

		if err := rpcConn.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	})

	assertNoGoroutineLeaks(t, baseline)
}

func TestConnOutboundDeadlineCancellationUsesSynctestClock(t *testing.T) {
	baseline := runtime.NumGoroutine()

	synctest.Test(t, func(t *testing.T) {
		rpcConn, _, peerReader, peerWriter := newConnPair(t, discardHandler(), slog.New(slog.DiscardHandler))

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		outcomeCh := make(chan callOutcome, 1)
		go func() {
			result, err := rpcConn.Call(ctx, "test/deadline", nil)
			outcomeCh <- callOutcome{result: result, err: err}
		}()

		req := readPeerMessage(t, peerReader)
		if !req.IsRequest() || req.Method != "test/deadline" {
			t.Fatalf("request = %+v, want test/deadline", req)
		}

		synctest.Sleep(30 * time.Second)

		outcome := <-outcomeCh
		if !errors.Is(outcome.err, context.DeadlineExceeded) {
			t.Fatalf("Call() error = %v, want context.DeadlineExceeded", outcome.err)
		}
		cancelNotification := readPeerMessage(t, peerReader)
		if !cancelNotification.IsNotification() || cancelNotification.Method != "$/cancelRequest" {
			t.Fatalf("cancel frame = %+v, want $/cancelRequest notification", cancelNotification)
		}
		if string(cancelNotification.Params) != "{\"id\":1}" {
			t.Fatalf("cancel params = %s, want {\"id\":1}", cancelNotification.Params)
		}

		writePeerMessage(t, peerWriter, NewResponse(req.ID, jsontext.Value("null")))
		if err := rpcConn.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	})

	assertNoGoroutineLeaks(t, baseline)
}

func TestConnCloseFailsPendingCallsAndRejectsLaterWrites(t *testing.T) {
	baseline := runtime.NumGoroutine()
	rpcConn, peerConn, peerReader, _ := newConnPair(t, discardHandler(), nil)

	const pendingCount = 3
	outcomes := make(chan callOutcome, pendingCount)
	for i := range pendingCount {
		go func() {
			result, err := rpcConn.Call(context.Background(), "test/pending", jsontext.Value(fmt.Sprintf("{\"n\":%d}", i)))
			outcomes <- callOutcome{result: result, err: err}
		}()
	}
	for range pendingCount {
		req := readPeerMessage(t, peerReader)
		if !req.IsRequest() || req.Method != "test/pending" {
			t.Fatalf("pending request = %+v, want test/pending", req)
		}
	}

	if err := rpcConn.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	for range pendingCount {
		outcome := <-outcomes
		if outcome.err == nil {
			t.Fatalf("pending Call() error = nil, want connection closed error")
		}
		if !errors.Is(outcome.err, ErrConnClosed) {
			t.Fatalf("pending Call() error = %v, want ErrConnClosed", outcome.err)
		}
		closedErr, ok := errors.AsType[*ConnectionClosedError](outcome.err)
		if !ok {
			t.Fatalf("pending Call() error type = %T, want *ConnectionClosedError", outcome.err)
		}
		if closedErr.Cause != nil {
			t.Fatalf("manual close cause = %v, want nil", closedErr.Cause)
		}
	}

	if _, err := rpcConn.Call(context.Background(), "test/after", nil); !errors.Is(err, ErrConnClosed) {
		t.Fatalf("Call() after Close error = %v, want ErrConnClosed", err)
	}
	if err := rpcConn.Notify(context.Background(), "test/note", nil); !errors.Is(err, ErrConnClosed) {
		t.Fatalf("Notify() after Close error = %v, want ErrConnClosed", err)
	}
	if err := rpcConn.Send(context.Background(), NewNotification("test/note", nil)); !errors.Is(err, ErrConnClosed) {
		t.Fatalf("Send() after Close error = %v, want ErrConnClosed", err)
	}
	_ = peerConn.Close()
	assertNoGoroutineLeaks(t, baseline)
}

func TestConnCloseCancelsHandlerContextAndWaits(t *testing.T) {
	baseline := runtime.NumGoroutine()
	entered := make(chan struct{})
	exited := make(chan error, 1)
	handler := HandlerFunc(func(ctx context.Context, _ *Conn, _ *Message) {
		close(entered)
		<-ctx.Done()
		exited <- ctx.Err()
	})
	rpcConn, peerConn, _, peerWriter := newConnPair(t, handler, nil)

	body, err := EncodeMessage(NewNotification("test/block", nil))
	if err != nil {
		t.Fatalf("EncodeMessage() error = %v", err)
	}
	if err := peerWriter.WriteFrame(body); err != nil {
		t.Fatalf("peer WriteFrame() error = %v", err)
	}
	<-entered

	if err := rpcConn.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	select {
	case handlerErr := <-exited:
		if !errors.Is(handlerErr, context.Canceled) {
			t.Fatalf("handler ctx error = %v, want context.Canceled", handlerErr)
		}
	default:
		t.Fatal("Close() returned before the handler observed cancellation")
	}
	_ = peerConn.Close()
	assertNoGoroutineLeaks(t, baseline)
}

func TestConnDeliversInboundRequestsAndNotifications(t *testing.T) {
	baseline := runtime.NumGoroutine()
	received := make(chan *Message, 4)
	sendErrs := make(chan error, 2)
	handler := HandlerFunc(func(ctx context.Context, conn *Conn, msg *Message) {
		received <- msg
		if msg.IsRequest() && msg.Method == "test/ping" {
			if err := conn.Send(ctx, NewResponse(msg.ID, jsontext.Value("{\"pong\":true}"))); err != nil {
				sendErrs <- err
			}
		}
	})
	rpcConn, peerConn, peerReader, peerWriter := newConnPair(t, handler, nil)

	writePeerMessage(t, peerWriter, NewRequest(IntegerID(7), "test/ping", jsontext.Value("{\"x\":1}")))
	response := readPeerMessage(t, peerReader)
	if !response.IsResponse() || string(response.ID.Raw()) != "7" {
		t.Fatalf("response = %+v, want response id 7", response)
	}
	if response.Error != nil || string(response.Result) != "{\"pong\":true}" {
		t.Fatalf("response result = %s error = %v, want pong true", response.Result, response.Error)
	}

	writePeerMessage(t, peerWriter, NewNotification("test/note", jsontext.Value("[1,2]")))
	first := <-received
	if !first.IsRequest() || first.Method != "test/ping" || string(first.ID.Raw()) != "7" {
		t.Fatalf("first delivered message = %+v, want test/ping request", first)
	}
	second := <-received
	if !second.IsNotification() || second.Method != "test/note" || string(second.Params) != "[1,2]" {
		t.Fatalf("second delivered message = %+v, want test/note notification", second)
	}
	select {
	case err := <-sendErrs:
		t.Fatalf("handler Send() error = %v", err)
	default:
	}

	if err := rpcConn.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	_ = peerConn.Close()
	assertNoGoroutineLeaks(t, baseline)
}

func TestConnPeerCloseFailsPendingCallsWithTypedError(t *testing.T) {
	baseline := runtime.NumGoroutine()
	rpcConn, peerConn, peerReader, _ := newConnPair(t, discardHandler(), nil)

	outcomeCh := make(chan callOutcome, 1)
	go func() {
		result, err := rpcConn.Call(context.Background(), "test/peer-close", nil)
		outcomeCh <- callOutcome{result: result, err: err}
	}()
	req := readPeerMessage(t, peerReader)
	if !req.IsRequest() || req.Method != "test/peer-close" {
		t.Fatalf("request = %+v, want test/peer-close", req)
	}
	if err := peerConn.Close(); err != nil {
		t.Fatalf("peer Close() error = %v", err)
	}

	outcome := <-outcomeCh
	if !errors.Is(outcome.err, ErrConnClosed) {
		t.Fatalf("Call() error = %v, want ErrConnClosed", outcome.err)
	}
	if _, ok := errors.AsType[*ConnectionClosedError](outcome.err); !ok {
		t.Fatalf("Call() error type = %T, want *ConnectionClosedError", outcome.err)
	}
	if err := rpcConn.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	assertNoGoroutineLeaks(t, baseline)
}

type blockingStream struct {
	unblock chan struct{}
}

func (s *blockingStream) Read([]byte) (int, error) {
	<-s.unblock
	return 0, io.EOF
}

func (s *blockingStream) Write(p []byte) (int, error) { return len(p), nil }

func (s *blockingStream) Close() error { return nil }

func TestConnCloseReturnsWhenStreamCloseCannotInterruptRead(t *testing.T) {
	baseline := runtime.NumGoroutine()
	stream := &blockingStream{unblock: make(chan struct{})}
	rpcConn, err := NewConn(ConnOptions{Stream: stream, Handler: discardHandler()})
	if err != nil {
		t.Fatalf("NewConn() error = %v", err)
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- rpcConn.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close() blocked on a stream whose Close did not interrupt Read")
	}
	close(stream.unblock)
	assertNoGoroutineLeaks(t, baseline)
}

func TestConnCloseUnblocksBlockedWriteAndConcurrentCalls(t *testing.T) {
	baseline := runtime.NumGoroutine()
	rpcConn, peerConn, _, _ := newConnPair(t, discardHandler(), nil)

	const callCount = 8
	outcomes := make(chan callOutcome, callCount)
	for range callCount {
		go func() {
			result, err := rpcConn.Call(context.Background(), "test/race", jsontext.Value("{}"))
			outcomes <- callOutcome{result: result, err: err}
		}()
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- rpcConn.Close()
	}()
	if err := <-closeDone; err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	for range callCount {
		outcome := <-outcomes
		if !errors.Is(outcome.err, ErrConnClosed) {
			t.Fatalf("Call() error = %v, want ErrConnClosed", outcome.err)
		}
	}
	_ = peerConn.Close()
	assertNoGoroutineLeaks(t, baseline)
}
