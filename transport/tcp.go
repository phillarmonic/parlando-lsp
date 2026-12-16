package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

var _ Conn = (*TCPConn)(nil)

// TCPConn is a TCP byte stream with idempotent close and half-close.
type TCPConn struct {
	conn           net.Conn
	closeErr       error
	writeCloseErr  error
	readCloseErr   error
	closeOnce      sync.Once
	writeCloseOnce sync.Once
	readCloseOnce  sync.Once
	readClosed     atomic.Bool
	writeClosed    atomic.Bool
}

// NewTCPConn wraps a net.Conn as a TCPConn.
func NewTCPConn(conn net.Conn) *TCPConn {
	return &TCPConn{conn: conn}
}

// Read reads bytes from the underlying TCP connection.
func (c *TCPConn) Read(p []byte) (int, error) {
	if c == nil || c.conn == nil {
		return 0, errors.New("transport: TCP connection is not initialized")
	}
	if c.readClosed.Load() {
		return 0, ErrClosed
	}
	return c.conn.Read(p)
}

// Write writes bytes unchanged to the underlying TCP connection.
func (c *TCPConn) Write(p []byte) (int, error) {
	if c == nil || c.conn == nil {
		return 0, errors.New("transport: TCP connection is not initialized")
	}
	if c.writeClosed.Load() {
		return 0, ErrClosed
	}
	return c.conn.Write(p)
}

// Close closes the underlying TCP connection and is idempotent. Repeated
// calls return the result of the first close.
func (c *TCPConn) Close() error {
	if c == nil || c.conn == nil {
		return errors.New("transport: TCP connection is not initialized")
	}
	c.closeOnce.Do(func() {
		c.readClosed.Store(true)
		c.writeClosed.Store(true)
		c.closeErr = c.conn.Close()
	})
	return c.closeErr
}

// CloseWrite half-closes the write direction and is idempotent.
func (c *TCPConn) CloseWrite() error {
	if c == nil || c.conn == nil {
		return errors.New("transport: TCP connection is not initialized")
	}
	c.writeClosed.Store(true)
	c.writeCloseOnce.Do(func() {
		half, ok := c.conn.(interface{ CloseWrite() error })
		if !ok {
			c.writeCloseErr = ErrHalfCloseUnsupported
			return
		}
		c.writeCloseErr = half.CloseWrite()
	})
	return c.writeCloseErr
}

// CloseRead half-closes the read direction and is idempotent.
func (c *TCPConn) CloseRead() error {
	if c == nil || c.conn == nil {
		return errors.New("transport: TCP connection is not initialized")
	}
	c.readClosed.Store(true)
	c.readCloseOnce.Do(func() {
		half, ok := c.conn.(interface{ CloseRead() error })
		if !ok {
			c.readCloseErr = ErrHalfCloseUnsupported
			return
		}
		c.readCloseErr = half.CloseRead()
	})
	return c.readCloseErr
}

// TCPListener accepts TCP connections and tracks active Serve sessions.
type TCPListener struct {
	ln         net.Listener
	closeErr   error
	acceptErr  error
	active     map[*TCPConn]context.CancelFunc
	wg         sync.WaitGroup
	closeOnce  sync.Once
	acceptOnce sync.Once
	mu         sync.Mutex
	serveMu    sync.Mutex
	closed     bool
	serving    bool
}

// ListenTCP listens on a TCP host:port address.
func ListenTCP(addr string) (*TCPListener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("transport: listen %s: %w", addr, err)
	}
	return NewTCPListener(ln), nil
}

// NewTCPListener wraps ln in a listener that tracks accepted Serve sessions.
func NewTCPListener(ln net.Listener) *TCPListener {
	return &TCPListener{
		ln:     ln,
		active: make(map[*TCPConn]context.CancelFunc),
	}
}

// Addr returns the listener's bound network address.
func (l *TCPListener) Addr() net.Addr {
	if l == nil || l.ln == nil {
		return nil
	}
	return l.ln.Addr()
}

// Accept waits for and returns the next TCP connection. Canceling ctx stops
// the accept without leaking a goroutine. After Close, Accept returns
// ErrClosed.
func (l *TCPListener) Accept(ctx context.Context) (*TCPConn, error) {
	if l == nil || l.ln == nil {
		return nil, errors.New("transport: TCP listener is not initialized")
	}
	if ctx == nil {
		return nil, errors.New("transport: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if l.isClosed() {
		return nil, ErrClosed
	}

	done := make(chan struct{})
	setDeadline, hasDeadline := l.ln.(interface{ SetDeadline(time.Time) error })
	var stop func() bool
	if hasDeadline {
		stop = context.AfterFunc(ctx, func() {
			defer close(done)
			_ = setDeadline.SetDeadline(time.Now())
		})
	} else {
		stop = context.AfterFunc(ctx, func() {
			defer close(done)
			_ = l.stopAccepting()
		})
	}
	conn, err := l.ln.Accept()
	if !stop() {
		<-done
	}
	if hasDeadline {
		_ = setDeadline.SetDeadline(time.Time{})
	}
	if err == nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			_ = conn.Close()
			return nil, ctxErr
		}
		if l.isClosed() {
			_ = conn.Close()
			return nil, ErrClosed
		}
		return NewTCPConn(conn), nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if l.isClosed() || errors.Is(err, net.ErrClosed) {
		return nil, ErrClosed
	}
	return nil, err
}

// Serve accepts TCP connections until ctx is canceled or the listener is
// closed. Each accepted connection is handled in its own goroutine with a
// context derived from ctx. Closing the listener stops accepting and waits
// for active sessions to finish; canceling ctx closes the listener, cancels
// active sessions, closes their connections and waits for them to return.
// Serve returns ctx.Err on cancellation, a fatal accept error, and nil after
// Close.
func (l *TCPListener) Serve(ctx context.Context, handle func(context.Context, *TCPConn)) error {
	if l == nil || l.ln == nil {
		return errors.New("transport: TCP listener is not initialized")
	}
	if handle == nil {
		return errors.New("transport: nil connection handler")
	}
	if ctx == nil {
		return errors.New("transport: nil context")
	}
	l.serveMu.Lock()
	if l.serving {
		l.serveMu.Unlock()
		return errors.New("transport: listener is already serving")
	}
	l.serving = true
	l.serveMu.Unlock()
	defer func() {
		l.serveMu.Lock()
		l.serving = false
		l.serveMu.Unlock()
	}()

	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			l.shutdown()
			return ctxErr
		}
		conn, err := l.Accept(ctx)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				l.shutdown()
				return ctxErr
			}
			if errors.Is(err, ErrClosed) {
				l.wg.Wait()
				return nil
			}
			l.shutdown()
			return err
		}

		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			_ = conn.Close()
			l.wg.Wait()
			return nil
		}
		sessionCtx, cancel := context.WithCancel(ctx)
		l.active[conn] = cancel
		l.wg.Add(1)
		l.mu.Unlock()

		go func() {
			defer l.wg.Done()
			defer func() {
				l.mu.Lock()
				delete(l.active, conn)
				l.mu.Unlock()
				cancel()
				_ = conn.Close()
			}()
			handle(sessionCtx, conn)
		}()
	}
}

// Close stops accepting connections and waits for active sessions to finish.
// It is idempotent. Cancel the context passed to Serve to cancel active
// sessions during shutdown.
func (l *TCPListener) Close() error {
	if l == nil || l.ln == nil {
		return errors.New("transport: TCP listener is not initialized")
	}
	l.closeOnce.Do(func() {
		l.closeErr = l.stopAccepting()
		l.wg.Wait()
	})
	return l.closeErr
}

// DialTCP opens a TCP connection to addr. Canceling ctx aborts the dial.
func DialTCP(ctx context.Context, addr string) (*TCPConn, error) {
	if ctx == nil {
		return nil, errors.New("transport: nil context")
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("transport: dial %s: %w", addr, ctxErr)
		}
		return nil, fmt.Errorf("transport: dial %s: %w", addr, err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("transport: dial %s: %w", addr, ctxErr)
	}
	return NewTCPConn(conn), nil
}

func (l *TCPListener) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

func (l *TCPListener) stopAccepting() error {
	if l == nil || l.ln == nil {
		return errors.New("transport: TCP listener is not initialized")
	}
	l.acceptOnce.Do(func() {
		l.mu.Lock()
		l.closed = true
		l.mu.Unlock()
		err := l.ln.Close()
		if err != nil && !errors.Is(err, net.ErrClosed) {
			l.acceptErr = err
		}
	})
	return l.acceptErr
}

func (l *TCPListener) shutdown() {
	_ = l.stopAccepting()
	l.cancelActive()
	l.wg.Wait()
}

func (l *TCPListener) cancelActive() {
	type session struct {
		conn   *TCPConn
		cancel context.CancelFunc
	}
	l.mu.Lock()
	sessions := make([]session, 0, len(l.active))
	for conn, cancel := range l.active {
		sessions = append(sessions, session{conn: conn, cancel: cancel})
	}
	l.mu.Unlock()
	for _, s := range sessions {
		s.cancel()
		_ = s.conn.Close()
	}
}
