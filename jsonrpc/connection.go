package jsonrpc

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
)

const maxOutboundRequestID = int64(^uint64(0) >> 1)

// ErrConnClosed identifies every failure caused by a closed connection. Use
// errors.Is to test for it or errors.AsType[*ConnectionClosedError] to inspect
// the underlying cause.
var ErrConnClosed = errors.New("jsonrpc: connection closed")

// ConnectionClosedError reports that an operation failed because the JSON-RPC
// connection was closed. It matches ErrConnClosed with errors.Is and unwraps
// to Cause when the connection ended from a read, write or framing error.
type ConnectionClosedError struct {
	Cause error
}

// Error describes the closed connection and its cause, if any.
func (e *ConnectionClosedError) Error() string {
	if e == nil || e.Cause == nil {
		return ErrConnClosed.Error()
	}
	return fmt.Sprintf("jsonrpc: connection closed: %v", e.Cause)
}

// Unwrap returns the underlying cause, if any.
func (e *ConnectionClosedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether target is ErrConnClosed.
func (e *ConnectionClosedError) Is(target error) bool {
	return target == ErrConnClosed
}

// Handler receives every inbound request and notification from a Conn in wire
// order. HandleMessage runs on the connection's read loop, so it must return
// promptly; callers own any goroutines they start for long-running work. The
// context is cancelled when the connection closes and conn serializes writes.
type Handler interface {
	HandleMessage(ctx context.Context, conn *Conn, msg *Message)
}

// HandlerFunc adapts a function to the Handler interface.
type HandlerFunc func(ctx context.Context, conn *Conn, msg *Message)

// HandleMessage calls f with the inbound message. A nil f is a no-op.
func (f HandlerFunc) HandleMessage(ctx context.Context, conn *Conn, msg *Message) {
	if f != nil {
		f(ctx, conn, msg)
	}
}

// ConnOptions configures a Conn.
type ConnOptions struct {
	Stream        io.ReadWriteCloser
	Handler       Handler
	Logger        *slog.Logger
	MaxFrameBytes int
}

type callResult struct {
	err    error
	result jsontext.Value
}

type pendingCall struct {
	done chan callResult
}

type writeRequest struct {
	done chan error
	body []byte
}

// Conn owns one framed JSON-RPC stream: a read loop that correlates responses
// and delivers inbound requests and notifications, and a write loop that
// serializes every outbound frame.
type Conn struct {
	closeStreamErr error
	handler        atomic.Pointer[Handler]
	ctx            context.Context
	stream         io.ReadWriteCloser
	terminalErr    error
	logger         *slog.Logger
	reader         *FrameReader
	writer         *FrameWriter
	cancel         context.CancelFunc
	writeCond      *sync.Cond
	pending        map[string]*pendingCall
	writeQueue     []writeRequest
	wg             sync.WaitGroup
	nextID         int64
	closeOnce      sync.Once
	mu             sync.Mutex
	writeMu        sync.Mutex
	closed         bool
	writeDone      bool
}

// NewConn creates a connection over stream, starts its read and write loops,
// and returns immediately. The caller must call Close to release the stream
// and wait for both loops to exit.
func NewConn(options ConnOptions) (*Conn, error) {
	if options.Stream == nil {
		return nil, errors.New("jsonrpc: nil connection stream")
	}
	if options.Handler == nil {
		return nil, errors.New("jsonrpc: nil connection handler")
	}
	if options.MaxFrameBytes < 0 {
		return nil, errors.New("jsonrpc: MaxFrameBytes must not be negative")
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	reader := NewFrameReader(options.Stream)
	if options.MaxFrameBytes > 0 {
		reader.MaxFrameBytes = options.MaxFrameBytes
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Conn{
		stream:  options.Stream,
		logger:  logger,
		reader:  reader,
		writer:  NewFrameWriter(options.Stream),
		ctx:     ctx,
		cancel:  cancel,
		pending: make(map[string]*pendingCall),
	}
	initialHandler := options.Handler
	c.handler.Store(&initialHandler)
	c.writeCond = sync.NewCond(&c.writeMu)
	c.wg.Add(2)
	go func() {
		defer c.wg.Done()
		c.readLoop()
	}()
	go func() {
		defer c.wg.Done()
		c.writeLoop()
	}()
	return c, nil
}

// SetHandler replaces the handler that receives inbound messages. It is safe
// to call while the connection is running; messages read after it returns use
// the new handler.
func (c *Conn) SetHandler(handler Handler) error {
	if c == nil {
		return errors.New("jsonrpc: nil connection")
	}
	if handler == nil {
		return errors.New("jsonrpc: nil connection handler")
	}
	current := handler
	c.handler.Store(&current)
	return nil
}

// Done returns a channel that is closed when the connection initiates close,
// including clean EOF, a framing error, Close, or a write failure.
func (c *Conn) Done() <-chan struct{} {
	if c == nil || c.ctx == nil {
		return nil
	}
	return c.ctx.Done()
}

// Close stops the read and write loops, fails every pending outbound call
// with a *ConnectionClosedError, cancels the handler context and closes the
// underlying stream. It waits for both loops to exit and is safe to call more
// than once.
func (c *Conn) Close() error {
	c.initiateClose(nil)
	c.wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeStreamErr
}

// Send encodes msg and writes it as one Content-Length frame. Concurrent
// senders are serialized by the connection writer. Sending after Close returns
// a *ConnectionClosedError.
func (c *Conn) Send(ctx context.Context, msg *Message) error {
	if ctx == nil {
		return errors.New("jsonrpc: nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	body, err := EncodeMessage(msg)
	if err != nil {
		return err
	}
	return c.writeBody(ctx, body, true)
}

// Notify sends an outbound notification. Sending after Close returns a
// *ConnectionClosedError.
func (c *Conn) Notify(ctx context.Context, method string, params jsontext.Value) error {
	return c.Send(ctx, NewNotification(method, params))
}

// Call sends an outbound request with a fresh monotonic id and waits for the
// matching response. It returns the response result, a typed *Error when the
// response carried an error, the context error after emitting
// $/cancelRequest when ctx is cancelled, or a *ConnectionClosedError when the
// connection closes first.
func (c *Conn) Call(ctx context.Context, method string, params jsontext.Value) (jsontext.Value, error) {
	if ctx == nil {
		return nil, errors.New("jsonrpc: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if method == "" {
		return nil, errors.New("jsonrpc: request method must not be empty")
	}
	id, pending, err := c.registerCall()
	if err != nil {
		return nil, err
	}
	key := pendingKey(id)
	body, err := EncodeMessage(NewRequest(id, method, params))
	if err != nil {
		c.removePending(key, pending)
		return nil, err
	}
	if err := c.writeBody(ctx, body, true); err != nil {
		stillPending := c.removePending(key, pending)
		if errors.Is(err, ErrConnClosed) {
			return nil, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			if stillPending {
				c.emitCancel(id)
			}
			return nil, ctxErr
		}
		return nil, err
	}
	select {
	case result := <-pending.done:
		return result.result, result.err
	case <-ctx.Done():
		if c.removePending(key, pending) {
			c.emitCancel(id)
			return nil, ctx.Err()
		}
		select {
		case result := <-pending.done:
			if result.err == nil {
				return result.result, nil
			}
		default:
		}
		return nil, ctx.Err()
	case <-c.ctx.Done():
		select {
		case result := <-pending.done:
			return result.result, result.err
		default:
			return nil, c.terminalError()
		}
	}
}

type frameResult struct {
	err  error
	body []byte
}

func (c *Conn) readLoop() {
	defer c.initiateClose(nil)
	results := make(chan frameResult, 1)
	go c.readFrames(results)
	for {
		select {
		case <-c.ctx.Done():
			return
		case result := <-results:
			if result.err != nil {
				if !errors.Is(result.err, io.EOF) {
					c.logger.Warn("jsonrpc: connection read stopped", "error", result.err)
					c.initiateClose(result.err)
				}
				return
			}
			msg, err := DecodeMessage(result.body)
			if err != nil {
				c.handleDecodeError(err)
				continue
			}
			switch msg.Kind {
			case KindResponse:
				c.handleResponse(msg)
			case KindRequest, KindNotification:
				if handler := c.handler.Load(); handler != nil && *handler != nil {
					(*handler).HandleMessage(c.ctx, c, msg)
				}
			}
			if c.isClosed() {
				return
			}
		}
	}
}

// readFrames performs blocking stream reads off the dispatcher goroutine so
// closing a connection whose stream cannot interrupt an in-progress Read still
// lets the dispatcher and Close return promptly.
func (c *Conn) readFrames(results chan<- frameResult) {
	for {
		body, err := c.reader.ReadFrame()
		select {
		case results <- frameResult{body: body, err: err}:
		case <-c.ctx.Done():
			return
		}
		if err != nil || c.isClosed() {
			return
		}
	}
}

func (c *Conn) writeLoop() {
	for {
		req, ok := c.nextWrite()
		if !ok {
			return
		}
		err := c.writer.WriteFrame(req.body)
		if err != nil {
			c.initiateClose(err)
			if req.done != nil {
				req.done <- c.terminalError()
			}
			return
		}
		if req.done != nil {
			req.done <- nil
		}
	}
}

func (c *Conn) nextWrite() (writeRequest, bool) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	for len(c.writeQueue) == 0 && !c.writeDone {
		c.writeCond.Wait()
	}
	if len(c.writeQueue) == 0 {
		return writeRequest{}, false
	}
	req := c.writeQueue[0]
	c.writeQueue[0] = writeRequest{}
	c.writeQueue = c.writeQueue[1:]
	return req, true
}

func (c *Conn) writeBody(ctx context.Context, body []byte, wait bool) error {
	if ctx == nil {
		return errors.New("jsonrpc: nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var done chan error
	if wait {
		done = make(chan error, 1)
	}
	c.writeMu.Lock()
	if c.writeDone {
		c.writeMu.Unlock()
		return c.terminalError()
	}
	c.writeQueue = append(c.writeQueue, writeRequest{body: body, done: done})
	c.writeCond.Signal()
	c.writeMu.Unlock()
	if !wait {
		return nil
	}
	select {
	case err := <-done:
		if err != nil {
			if c.isClosed() {
				return c.terminalError()
			}
			return fmt.Errorf("jsonrpc: write message: %w", err)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.ctx.Done():
		return c.terminalError()
	}
}

func (c *Conn) enqueueAsync(body []byte) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.writeDone {
		return
	}
	c.writeQueue = append(c.writeQueue, writeRequest{body: body})
	c.writeCond.Signal()
}

func (c *Conn) registerCall() (ID, *pendingCall, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ID{}, nil, c.terminalErr
	}
	if c.nextID == maxOutboundRequestID {
		return ID{}, nil, errors.New("jsonrpc: outbound request id space exhausted")
	}
	c.nextID++
	id := IntegerID(c.nextID)
	pending := &pendingCall{done: make(chan callResult, 1)}
	c.pending[pendingKey(id)] = pending
	return id, pending, nil
}

func (c *Conn) removePending(key string, pending *pendingCall) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	current, ok := c.pending[key]
	if !ok || current != pending {
		return false
	}
	delete(c.pending, key)
	return true
}

func (c *Conn) handleResponse(msg *Message) {
	key := pendingKey(msg.ID)
	c.mu.Lock()
	pending, ok := c.pending[key]
	if ok {
		delete(c.pending, key)
	}
	c.mu.Unlock()
	if !ok {
		c.logger.Warn("jsonrpc: discarding response for unknown or settled id", "id", string(msg.ID.Raw()))
		return
	}
	result := callResult{result: msg.Result}
	if msg.Error != nil {
		result.err = msg.Error
	}
	pending.done <- result
}

func (c *Conn) handleDecodeError(err error) {
	rpcErr, ok := errors.AsType[*Error](err)
	if !ok {
		rpcErr = newProtocolError(ParseError, "invalid JSON message")
	}
	c.logger.Warn("jsonrpc: invalid inbound message", "error", err)
	body, encodeErr := EncodeMessage(NewErrorResponse(NullID(), rpcErr))
	if encodeErr != nil {
		c.logger.Warn("jsonrpc: encode error response", "error", encodeErr)
		return
	}
	c.enqueueAsync(body)
}

func (c *Conn) emitCancel(id ID) {
	raw := bytes.TrimSpace(id.Raw())
	params := make(jsontext.Value, 0, len(raw)+8)
	params = append(params, `{"id":`...)
	params = append(params, raw...)
	params = append(params, '}')
	body, err := EncodeMessage(NewNotification("$/cancelRequest", params))
	if err != nil {
		c.logger.Warn("jsonrpc: encode $/cancelRequest", "error", err)
		return
	}
	c.enqueueAsync(body)
}

func (c *Conn) initiateClose(cause error) {
	c.closeOnce.Do(func() {
		connErr := &ConnectionClosedError{Cause: cause}
		c.mu.Lock()
		c.closed = true
		c.terminalErr = connErr
		pending := c.pending
		c.pending = make(map[string]*pendingCall)
		c.mu.Unlock()

		for _, call := range pending {
			call.done <- callResult{err: connErr}
		}

		c.cancel()

		c.writeMu.Lock()
		c.writeDone = true
		queued := c.writeQueue
		c.writeQueue = nil
		c.writeCond.Broadcast()
		c.writeMu.Unlock()
		for _, req := range queued {
			if req.done != nil {
				req.done <- connErr
			}
		}

		closeErr := c.stream.Close()
		c.mu.Lock()
		c.closeStreamErr = closeErr
		c.mu.Unlock()
	})
}

func (c *Conn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Conn) terminalError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.terminalErr != nil {
		return c.terminalErr
	}
	return &ConnectionClosedError{}
}

func pendingKey(id ID) string {
	return string(bytes.TrimSpace(id.raw))
}
