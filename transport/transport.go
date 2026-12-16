// Package transport opens, accepts, closes and half-closes byte streams over
// stdio and TCP. It contains no protocol or framing types.
package transport

import (
	"errors"
	"io"
)

var (
	// ErrClosed is returned when using a connection or listener after it has
	// been closed.
	ErrClosed = errors.New("transport: closed")
	// ErrHalfCloseUnsupported is returned when an underlying stream cannot
	// close one direction independently.
	ErrHalfCloseUnsupported = errors.New("transport: half-close is not supported")
)

// Conn is a bidirectional byte stream with close and half-close operations.
type Conn interface {
	io.Reader
	io.Writer
	Close() error
	CloseWrite() error
	CloseRead() error
}
