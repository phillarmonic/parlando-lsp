package server_test

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"log/slog"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/server"
)

type streamPair struct {
	server *channelStream
	client *channelStream
}

type channelStream struct {
	in      <-chan []byte
	out     chan<- []byte
	done    <-chan struct{}
	closeFn func()
	pending []byte
}

func newStreamPair() *streamPair {
	clientToServer := make(chan []byte)
	serverToClient := make(chan []byte)
	done := make(chan struct{})
	var closeOnce sync.Once
	closeBoth := func() { closeOnce.Do(func() { close(done) }) }
	return &streamPair{
		server: &channelStream{in: clientToServer, out: serverToClient, done: done, closeFn: closeBoth},
		client: &channelStream{in: serverToClient, out: clientToServer, done: done, closeFn: closeBoth},
	}
}

func (s *channelStream) Read(p []byte) (int, error) {
	if len(s.pending) == 0 {
		select {
		case data := <-s.in:
			s.pending = data
		case <-s.done:
			return 0, io.EOF
		}
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	if len(s.pending) == 0 {
		s.pending = nil
	}
	return n, nil
}

func (s *channelStream) Write(p []byte) (int, error) {
	data := append([]byte(nil), p...)
	select {
	case s.out <- data:
		return len(p), nil
	case <-s.done:
		return 0, io.ErrClosedPipe
	}
}

func (s *channelStream) Close() error {
	s.closeFn()
	return nil
}

type harness struct {
	client     *jsonrpc.Conn
	cancel     context.CancelFunc
	done       chan struct{}
	serveErr   error
	serverConn *jsonrpc.Conn
}

func newTestServer(t *testing.T, options server.Options) *server.Server {
	t.Helper()
	if options.Name == "" {
		options.Name = "test-server"
	}
	srv, err := server.New(options)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	return srv
}

func startHarness(t *testing.T, srv *server.Server) *harness {
	t.Helper()
	return startHarnessWithLogger(t, srv, nil)
}

func startHarnessWithLogger(t *testing.T, srv *server.Server, clientLogger *slog.Logger) *harness {
	t.Helper()
	streams := newStreamPair()
	ctx, cancel := context.WithCancel(context.Background())
	h := &harness{cancel: cancel, done: make(chan struct{})}
	go func() {
		h.serveErr = srv.Serve(ctx, streams.server)
		close(h.done)
	}()
	client, err := jsonrpc.NewConn(jsonrpc.ConnOptions{
		Stream:  streams.client,
		Handler: jsonrpc.HandlerFunc(func(context.Context, *jsonrpc.Conn, *jsonrpc.Message) {}),
		Logger:  clientLogger,
	})
	if err != nil {
		cancel()
		t.Fatalf("jsonrpc.NewConn: %v", err)
	}
	h.client = client
	return h
}

func startExistingConnHarness(t *testing.T, srv *server.Server) *harness {
	t.Helper()
	streams := newStreamPair()
	ctx, cancel := context.WithCancel(context.Background())
	h := &harness{cancel: cancel, done: make(chan struct{})}
	serverConn, err := jsonrpc.NewConn(jsonrpc.ConnOptions{
		Stream:  streams.server,
		Handler: jsonrpc.HandlerFunc(nil),
	})
	if err != nil {
		cancel()
		t.Fatalf("jsonrpc.NewConn(server): %v", err)
	}
	h.serverConn = serverConn
	go func() {
		h.serveErr = srv.Serve(ctx, serverConn)
		close(h.done)
	}()
	client, err := jsonrpc.NewConn(jsonrpc.ConnOptions{
		Stream:  streams.client,
		Handler: jsonrpc.HandlerFunc(func(context.Context, *jsonrpc.Conn, *jsonrpc.Message) {}),
	})
	if err != nil {
		cancel()
		t.Fatalf("jsonrpc.NewConn(client): %v", err)
	}
	h.client = client
	return h
}

func (h *harness) close(t *testing.T) {
	t.Helper()
	h.cancel()
	_ = h.client.Close()
	select {
	case <-h.done:
	case <-time.After(2 * time.Second):
		t.Errorf("Serve did not return")
	}
}

func (h *harness) waitServe(t *testing.T) error {
	t.Helper()
	select {
	case <-h.done:
		return h.serveErr
	case <-time.After(2 * time.Second):
		t.Fatalf("Serve did not return")
		return nil
	}
}

const minimalInitialize = `{"processId":null,"rootUri":null,"capabilities":{}}`

func callRaw(conn *jsonrpc.Conn, method string, params string) (jsontext.Value, *jsonrpc.Error) {
	var raw jsontext.Value
	if params != "" {
		raw = jsontext.Value(params)
	}
	result, err := conn.Call(context.Background(), method, raw)
	if err == nil {
		return result, nil
	}
	rpcErr, ok := errors.AsType[*jsonrpc.Error](err)
	if !ok {
		return nil, &jsonrpc.Error{Code: -1, Message: err.Error()}
	}
	return nil, rpcErr
}

func initializeSession(t *testing.T, h *harness, params string) jsontext.Value {
	t.Helper()
	result, rpcErr := callRaw(h.client, "initialize", params)
	if rpcErr != nil {
		t.Fatalf("initialize error: %+v", rpcErr)
	}
	if err := h.client.Notify(context.Background(), "initialized", jsontext.Value(`{}`)); err != nil {
		t.Fatalf("initialized notification: %v", err)
	}
	return result
}

func notifyExit(t *testing.T, conn *jsonrpc.Conn) {
	t.Helper()
	if err := conn.Notify(context.Background(), "exit", nil); err != nil && !errors.Is(err, jsonrpc.ErrConnClosed) {
		t.Fatalf("exit: %v", err)
	}
}

func callError(t *testing.T, conn *jsonrpc.Conn, method string, params string) *jsonrpc.Error {
	t.Helper()
	_, rpcErr := callRaw(conn, method, params)
	if rpcErr == nil {
		t.Fatalf("%s succeeded, want error", method)
	}
	return rpcErr
}

func callOK(t *testing.T, conn *jsonrpc.Conn, method string, params string) jsontext.Value {
	t.Helper()
	result, rpcErr := callRaw(conn, method, params)
	if rpcErr != nil {
		t.Fatalf("%s error: %+v", method, rpcErr)
	}
	return result
}

func leakCount() int64 {
	runtime.GC()
	profile := pprof.Lookup("goroutineleak")
	if profile == nil {
		return 0
	}
	profile = pprof.Lookup("goroutineleak")
	var builder strings.Builder
	if err := profile.WriteTo(&builder, 1); err != nil {
		return -1
	}
	const prefix = "goroutineleak profile: total "
	index := strings.Index(builder.String(), prefix)
	if index < 0 {
		return -1
	}
	rest := builder.String()[index+len(prefix):]
	end := strings.IndexAny(rest, " \n\r\t")
	if end >= 0 {
		rest = rest[:end]
	}
	count, err := strconv.ParseInt(rest, 10, 64)
	if err != nil {
		return -1
	}
	return count
}

func waitForLeakCount(t *testing.T, baseline int64) {
	t.Helper()
	if baseline < 0 {
		t.Fatalf("goroutineleak profile unavailable")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		current := leakCount()
		if current >= 0 && current <= baseline {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("leaked goroutines: baseline %d, after %d", baseline, current)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
