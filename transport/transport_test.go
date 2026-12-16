package transport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"testing"
	"time"
)

func stdioPair(t *testing.T) (*StdioConn, *StdioConn) {
	t.Helper()
	clientToServerR, clientToServerW := io.Pipe()
	serverToClientR, serverToClientW := io.Pipe()
	server := NewStdioConn(clientToServerR, serverToClientW)
	client := NewStdioConn(serverToClientR, clientToServerW)
	t.Cleanup(func() {
		_ = server.Close()
		_ = client.Close()
	})
	return server, client
}

func waitError(t *testing.T, ch <-chan error, timeout time.Duration) error {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-ch:
		return err
	case <-timer.C:
		t.Fatal("timed out waiting for operation result")
		return nil
	}
}

func waitForGoroutines(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		runtime.GC()
		current := runtime.NumGoroutine()
		if current <= baseline {
			return
		}
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			t.Fatalf("goroutines = %d, want <= %d\n%s", current, baseline, buf[:n])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStdioConnTransfersBytesAndClosesIdempotently(t *testing.T) {
	server, client := stdioPair(t)

	payload := make([]byte, 512)
	for i := range payload {
		payload[i] = byte(i)
	}

	writeErr := make(chan error, 1)
	go func() {
		_, err := client.Write(payload)
		writeErr <- err
	}()

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(server, got); err != nil {
		t.Fatalf("ReadFull() error = %v", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("received bytes differ from written bytes")
	}

	if err := server.Close(); err != nil {
		t.Fatalf("server Close() error = %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("second server Close() error = %v", err)
	}
	if _, err := server.Read(make([]byte, 1)); !errors.Is(err, ErrClosed) {
		t.Fatalf("Read() after Close error = %v, want ErrClosed", err)
	}
	if _, err := server.Write([]byte("x")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Write() after Close error = %v, want ErrClosed", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client Close() error = %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("second client Close() error = %v", err)
	}
}

func TestStdioConnHalfClose(t *testing.T) {
	server, client := stdioPair(t)

	serverSend := []byte("hello from server")
	writeErr := make(chan error, 1)
	go func() {
		_, err := server.Write(serverSend)
		writeErr <- err
	}()
	got := make([]byte, len(serverSend))
	if _, err := io.ReadFull(client, got); err != nil {
		t.Fatalf("ReadFull(client) error = %v", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("Write(server) error = %v", err)
	}
	if !bytes.Equal(got, serverSend) {
		t.Fatalf("server data = %q, want %q", got, serverSend)
	}

	if err := server.CloseWrite(); err != nil {
		t.Fatalf("server CloseWrite() error = %v", err)
	}
	if err := server.CloseWrite(); err != nil {
		t.Fatalf("second server CloseWrite() error = %v", err)
	}
	if _, err := client.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("client Read() after server CloseWrite error = %v, want io.EOF", err)
	}
	if _, err := server.Write([]byte("x")); !errors.Is(err, ErrClosed) {
		t.Fatalf("server Write() after CloseWrite error = %v, want ErrClosed", err)
	}

	reply := []byte("reply still works")
	writeErr = make(chan error, 1)
	go func() {
		_, err := client.Write(reply)
		writeErr <- err
	}()
	got = make([]byte, len(reply))
	if _, err := io.ReadFull(server, got); err != nil {
		t.Fatalf("ReadFull(server) after client write error = %v", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("Write(client) error = %v", err)
	}
	if !bytes.Equal(got, reply) {
		t.Fatalf("client data = %q, want %q", got, reply)
	}

	if err := server.CloseRead(); err != nil {
		t.Fatalf("server CloseRead() error = %v", err)
	}
	if err := server.CloseRead(); err != nil {
		t.Fatalf("second server CloseRead() error = %v", err)
	}
	if _, err := server.Read(make([]byte, 1)); !errors.Is(err, ErrClosed) {
		t.Fatalf("server Read() after CloseRead error = %v, want ErrClosed", err)
	}
	if _, err := client.Write([]byte("more")); err == nil {
		t.Fatal("client Write() after server CloseRead error = nil, want error")
	}

	if err := server.Close(); err != nil {
		t.Fatalf("server Close() error = %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client Close() error = %v", err)
	}
}

func TestStdioConnConcurrentCloseAndUninitialized(t *testing.T) {
	_, client := stdioPair(t)

	const closers = 16
	start := make(chan struct{})
	errs := make(chan error, closers)
	var wg sync.WaitGroup
	for range closers {
		wg.Go(func() {
			<-start
			errs <- client.Close()
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent Close() error = %v", err)
		}
	}

	var nilConn *StdioConn
	if _, err := nilConn.Read(make([]byte, 1)); err == nil {
		t.Fatal("nil StdioConn Read() error = nil, want error")
	}
	if _, err := nilConn.Write([]byte("x")); err == nil {
		t.Fatal("nil StdioConn Write() error = nil, want error")
	}
	if err := nilConn.Close(); err == nil {
		t.Fatal("nil StdioConn Close() error = nil, want error")
	}
	unconfigured := NewStdioConn(nil, nil)
	if _, err := unconfigured.Read(make([]byte, 1)); err == nil {
		t.Fatal("unconfigured Read() error = nil, want error")
	}
	if _, err := unconfigured.Write([]byte("x")); err == nil {
		t.Fatal("unconfigured Write() error = nil, want error")
	}
}

func TestTCPListenerEchoAndHalfClose(t *testing.T) {
	ln, err := ListenTCP("127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenTCP() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
	})

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- ln.Serve(ctx, func(_ context.Context, conn *TCPConn) {
			_, _ = io.Copy(conn, conn)
		})
	}()

	client, err := DialTCP(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("DialTCP() error = %v", err)
	}
	payload := make([]byte, 1024)
	for i := range payload {
		payload[i] = byte(i)
	}
	if _, writeErr := client.Write(payload); writeErr != nil {
		t.Fatalf("client Write() error = %v", writeErr)
	}
	if writeErr := client.CloseWrite(); writeErr != nil {
		t.Fatalf("client CloseWrite() error = %v", writeErr)
	}
	got, readErr := io.ReadAll(client)
	if readErr != nil {
		t.Fatalf("io.ReadAll(client) error = %v", readErr)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echoed bytes differ from written bytes")
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client Close() error = %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("second client Close() error = %v", err)
	}

	cancel()
	serveErr := waitError(t, serveDone, 2*time.Second)
	if !errors.Is(serveErr, context.Canceled) {
		t.Fatalf("Serve() error = %v, want context.Canceled", serveErr)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("listener Close() error = %v", err)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("second listener Close() error = %v", err)
	}
}

func TestTCPListenerCloseStopsAcceptingAndWaitsForSessions(t *testing.T) {
	ln, err := ListenTCP("127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenTCP() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
	})

	started := make(chan struct{})
	release := make(chan struct{})
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- ln.Serve(ctx, func(sessionCtx context.Context, _ *TCPConn) {
			close(started)
			select {
			case <-release:
			case <-sessionCtx.Done():
			}
		})
	}()

	client, err := DialTCP(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("DialTCP() error = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	waitForStarted(t, started)

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- ln.Close()
	}()
	if conn, acceptErr := ln.Accept(context.Background()); conn != nil || !errors.Is(acceptErr, ErrClosed) {
		t.Fatalf("Accept() after Close = (%v, %v), want (nil, ErrClosed)", conn, acceptErr)
	}
	select {
	case closeErr := <-closeDone:
		t.Fatalf("Close() returned before active session finished: %v", closeErr)
	case <-time.After(30 * time.Millisecond):
	}

	close(release)
	if err := waitError(t, closeDone, 2*time.Second); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := waitError(t, serveDone, 2*time.Second); err != nil {
		t.Fatalf("Serve() after Close error = %v, want nil", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client Close() error = %v", err)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("second listener Close() error = %v", err)
	}
}

func waitForStarted(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session to start")
	}
}

func TestTCPListenerServeContextCancellation(t *testing.T) {
	baseline := runtime.NumGoroutine()

	ln, err := ListenTCP("127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenTCP() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
	})

	started := make(chan struct{})
	handlerErr := make(chan error, 1)
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- ln.Serve(ctx, func(sessionCtx context.Context, conn *TCPConn) {
			close(started)
			<-sessionCtx.Done()
			var buf [1]byte
			_, readErr := conn.Read(buf[:])
			handlerErr <- readErr
		})
	}()

	client, err := DialTCP(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("DialTCP() error = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	waitForStarted(t, started)

	canceledCtx, canceled := context.WithCancel(context.Background())
	canceled()
	dialed, dialErr := DialTCP(canceledCtx, ln.Addr().String())
	if dialed != nil {
		_ = dialed.Close()
		t.Fatal("DialTCP(canceled ctx) returned a connection, want nil")
	}
	if !errors.Is(dialErr, context.Canceled) {
		t.Fatalf("DialTCP(canceled ctx) error = %v, want context.Canceled", dialErr)
	}

	cancel()
	serveErr := waitError(t, serveDone, 2*time.Second)
	if !errors.Is(serveErr, context.Canceled) {
		t.Fatalf("Serve() error = %v, want context.Canceled", serveErr)
	}
	if readErr := waitError(t, handlerErr, 2*time.Second); readErr == nil {
		t.Fatal("active session Read() error = nil after cancellation, want error")
	}
	if conn, acceptErr := ln.Accept(context.Background()); conn != nil || !errors.Is(acceptErr, ErrClosed) {
		t.Fatalf("Accept() after cancellation = (%v, %v), want (nil, ErrClosed)", conn, acceptErr)
	}
	var buf [1]byte
	if _, readErr := client.Read(buf[:]); readErr == nil {
		t.Fatal("client Read() error = nil after cancellation, want error")
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client Close() error = %v", err)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("listener Close() error = %v", err)
	}
	waitForGoroutines(t, baseline)
}

func TestTCPListenerAcceptContextCancellation(t *testing.T) {
	baseline := runtime.NumGoroutine()

	ln, err := ListenTCP("127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenTCP() error = %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	type acceptResult struct {
		conn *TCPConn
		err  error
	}
	results := make(chan acceptResult, 1)
	go func() {
		conn, acceptErr := ln.Accept(ctx)
		results <- acceptResult{conn: conn, err: acceptErr}
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()

	var result acceptResult
	select {
	case result = <-results:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled Accept")
	}
	if result.conn != nil || !errors.Is(result.err, context.Canceled) {
		t.Fatalf("Accept(canceled ctx) = (%v, %v), want (nil, context.Canceled)", result.conn, result.err)
	}

	client, err := DialTCP(context.Background(), ln.Addr().String())
	if err != nil {
		t.Fatalf("DialTCP() after canceled Accept error = %v", err)
	}
	server, err := ln.Accept(context.Background())
	if err != nil {
		t.Fatalf("Accept() after canceled Accept error = %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client Close() error = %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("server Close() error = %v", err)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("listener Close() error = %v", err)
	}
	waitForGoroutines(t, baseline)
}

func TestTCPConnConcurrentCloseAndWrite(t *testing.T) {
	ln, err := ListenTCP("127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenTCP() error = %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	client, err := DialTCP(context.Background(), ln.Addr().String())
	if err != nil {
		t.Fatalf("DialTCP() error = %v", err)
	}
	server, err := ln.Accept(context.Background())
	if err != nil {
		t.Fatalf("Accept() error = %v", err)
	}

	var writers sync.WaitGroup
	for range 4 {
		writers.Go(func() {
			buf := []byte("concurrent-write")
			for {
				if _, writeErr := client.Write(buf); writeErr != nil {
					return
				}
			}
		})
	}

	const closers = 8
	start := make(chan struct{})
	errs := make(chan error, closers*2)
	var closeWG sync.WaitGroup
	for i := range closers {
		closeWG.Go(func() {
			<-start
			target := client
			if i%2 == 0 {
				target = server
			}
			if closeErr := target.Close(); closeErr != nil {
				errs <- closeErr
			}
			if closeErr := target.Close(); closeErr != nil {
				errs <- closeErr
			}
		})
	}
	close(start)
	closeWG.Wait()
	close(errs)
	for closeErr := range errs {
		t.Errorf("concurrent Close() error = %v", closeErr)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client Close() after concurrent close error = %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("server Close() after concurrent close error = %v", err)
	}

	writersDone := make(chan struct{})
	go func() {
		writers.Wait()
		close(writersDone)
	}()
	select {
	case <-writersDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for writers to stop after close")
	}
}

func TestTCPListenerConcurrentClose(t *testing.T) {
	ln, err := ListenTCP("127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenTCP() error = %v", err)
	}
	if ln.Addr() == nil {
		t.Fatal("Addr() = nil, want loopback address")
	}

	const closers = 16
	start := make(chan struct{})
	errs := make(chan error, closers)
	var wg sync.WaitGroup
	for range closers {
		wg.Go(func() {
			<-start
			errs <- ln.Close()
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	for closeErr := range errs {
		if closeErr != nil {
			t.Errorf("concurrent Close() error = %v", closeErr)
		}
	}
	if conn, acceptErr := ln.Accept(context.Background()); conn != nil || !errors.Is(acceptErr, ErrClosed) {
		t.Fatalf("Accept() after concurrent Close = (%v, %v), want (nil, ErrClosed)", conn, acceptErr)
	}
}
