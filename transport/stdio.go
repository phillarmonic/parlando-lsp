package transport

import (
	"errors"
	"io"
	"sync"
	"sync/atomic"
)

var _ Conn = (*StdioConn)(nil)

// StdioConn adapts injected reader and writer streams into a Conn. Closing
// the connection closes any underlying closers; half-close closes only one
// direction, using CloseWrite or CloseRead when the stream supports it.
type StdioConn struct {
	r              io.Reader
	w              io.Writer
	closeErr       error
	writeCloseErr  error
	readCloseErr   error
	closeOnce      sync.Once
	writeCloseOnce sync.Once
	readCloseOnce  sync.Once
	closed         atomic.Bool
	readClosed     atomic.Bool
	writeClosed    atomic.Bool
}

// NewStdioConn wraps r and w as a StdioConn. The library never substitutes
// process standard streams; callers such as an example main inject them.
func NewStdioConn(r io.Reader, w io.Writer) *StdioConn {
	return &StdioConn{r: r, w: w}
}

// Read reads bytes from the injected reader until it returns an error or EOF.
func (c *StdioConn) Read(p []byte) (int, error) {
	if c == nil || c.r == nil {
		return 0, errors.New("transport: stdio reader is not configured")
	}
	if c.closed.Load() || c.readClosed.Load() {
		return 0, ErrClosed
	}
	return c.r.Read(p)
}

// Write writes bytes unchanged to the injected writer.
func (c *StdioConn) Write(p []byte) (int, error) {
	if c == nil || c.w == nil {
		return 0, errors.New("transport: stdio writer is not configured")
	}
	if c.closed.Load() || c.writeClosed.Load() {
		return 0, ErrClosed
	}
	return c.w.Write(p)
}

// CloseWrite closes the write direction and is idempotent.
func (c *StdioConn) CloseWrite() error {
	if c == nil {
		return errors.New("transport: stdio connection is not initialized")
	}
	c.writeClosed.Store(true)
	c.writeCloseOnce.Do(func() {
		c.writeCloseErr = closeWriteStream(c.w)
	})
	return c.writeCloseErr
}

// CloseRead closes the read direction and is idempotent.
func (c *StdioConn) CloseRead() error {
	if c == nil {
		return errors.New("transport: stdio connection is not initialized")
	}
	c.readClosed.Store(true)
	c.readCloseOnce.Do(func() {
		c.readCloseErr = closeReadStream(c.r)
	})
	return c.readCloseErr
}

// Close closes both directions and is idempotent. Repeated calls return the
// result of the first close.
func (c *StdioConn) Close() error {
	if c == nil {
		return errors.New("transport: stdio connection is not initialized")
	}
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		errWrite := c.CloseWrite()
		errRead := c.CloseRead()
		c.closeErr = errors.Join(errWrite, errRead)
	})
	return c.closeErr
}

func closeWriteStream(w io.Writer) error {
	if w == nil {
		return nil
	}
	if closer, ok := w.(interface{ CloseWrite() error }); ok {
		return closer.CloseWrite()
	}
	if closer, ok := w.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

func closeReadStream(r io.Reader) error {
	if r == nil {
		return nil
	}
	if closer, ok := r.(interface{ CloseRead() error }); ok {
		return closer.CloseRead()
	}
	if closer, ok := r.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}
