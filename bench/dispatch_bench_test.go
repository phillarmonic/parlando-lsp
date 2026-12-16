package bench_test

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/server"
)

const benchmarkInitialize = `{"processId":null,"rootUri":null,"capabilities":{}}`

func BenchmarkInProcessDispatch(b *testing.B) {
	const method = "bench/echo"
	srv, err := server.New(server.Options{Name: "bench-server"})
	if err != nil {
		b.Fatalf("server.New: %v", err)
	}
	if registerErr := srv.HandleRawRequest(method, func(_ context.Context, _ *server.Session, params jsontext.Value) (jsontext.Value, error) {
		return params, nil
	}); registerErr != nil {
		b.Fatalf("HandleRawRequest: %v", registerErr)
	}
	clientStream, serverStream := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx, serverStream)
	}()
	client, err := jsonrpc.NewConn(jsonrpc.ConnOptions{
		Stream: clientStream,
		Handler: jsonrpc.HandlerFunc(func(context.Context, *jsonrpc.Conn, *jsonrpc.Message) {
		}),
	})
	if err != nil {
		cancel()
		_ = serverStream.Close()
		b.Fatalf("jsonrpc.NewConn: %v", err)
	}
	b.Cleanup(func() {
		cancel()
		_ = client.Close()
		select {
		case serveErr := <-done:
			if serveErr != nil && !errors.Is(serveErr, context.Canceled) {
				b.Errorf("server.Serve: %v", serveErr)
			}
		case <-time.After(2 * time.Second):
			b.Error("server.Serve did not return")
		}
	})
	if _, err := client.Call(ctx, "initialize", jsontext.Value(benchmarkInitialize)); err != nil {
		b.Fatalf("initialize: %v", err)
	}
	if err := client.Notify(ctx, "initialized", jsontext.Value(`{}`)); err != nil {
		b.Fatalf("initialized: %v", err)
	}
	params := jsontext.Value(`{"uri":"file:///workspace/main.tiny","line":12,"character":4}`)
	b.ReportAllocs()
	for b.Loop() {
		result, err := client.Call(ctx, method, params)
		if err != nil {
			b.Fatalf("Call: %v", err)
		}
		if len(result) == 0 {
			b.Fatal("Call returned an empty result")
		}
	}
}
