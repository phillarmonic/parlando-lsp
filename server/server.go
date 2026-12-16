package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

// Server owns the immutable method registry, protocol configuration and
// middleware shared by every connection it serves. Registrations happen before
// Serve is called; each connection then lives in its own Session.
type Server struct {
	methodTimeouts      map[string]time.Duration
	requests            map[string]*methodEntry
	notifications       map[string]*methodEntry
	commands            map[string]*commandEntry
	processAlive        func(processID int) bool
	logger              *slog.Logger
	profile             protocol.Profile
	name                string
	version             string
	versions            []protocol.Version
	middleware          []Middleware
	timeout             time.Duration
	processPollInterval time.Duration
	nextSessionID       atomic.Uint64
	mu                  sync.RWMutex
	served              bool
	watchProcess        bool
}

// New validates options and constructs a Server with the runtime-owned
// document synchronization handlers installed.
func New(options Options) (*Server, error) {
	normalized, err := normalizeOptions(options)
	if err != nil {
		return nil, err
	}
	alive := normalized.ProcessAlive
	if alive == nil {
		alive = osProcessAlive
	}
	s := &Server{
		logger:              normalized.Logger,
		requests:            make(map[string]*methodEntry),
		notifications:       make(map[string]*methodEntry),
		commands:            make(map[string]*commandEntry),
		middleware:          append([]Middleware(nil), normalized.Middleware...),
		versions:            append([]protocol.Version(nil), normalized.ProtocolVersions...),
		profile:             normalized.Profile,
		name:                normalized.Name,
		version:             normalized.Version,
		methodTimeouts:      normalized.MethodTimeouts,
		processAlive:        alive,
		timeout:             normalized.Timeout,
		processPollInterval: normalized.ProcessPollInterval,
		watchProcess:        normalized.WatchProcess,
	}
	s.registerBuiltins()
	return s, nil
}

// Serve runs one connection until exit, context cancellation or stream close.
// conn accepts a transport byte stream (any io.ReadWriteCloser, including
// transport.Conn) or an existing *jsonrpc.Conn. Serve returns nil only after an
// exit notification that followed shutdown, ErrExitWithoutShutdown when the
// stream closes first or exit arrives without shutdown, and the context error
// when ctx is cancelled.
func (s *Server) Serve(ctx context.Context, conn any) error {
	if s == nil {
		return errors.New("server: nil server")
	}
	if ctx == nil {
		return errors.New("server: nil context")
	}
	switch connection := conn.(type) {
	case *jsonrpc.Conn:
		if connection == nil {
			return ErrInvalidConnection
		}
		return s.serveJSONRPC(ctx, connection)
	case io.ReadWriteCloser:
		if connection == nil {
			return ErrInvalidConnection
		}
		return s.serveStream(ctx, connection)
	default:
		return ErrInvalidConnection
	}
}

func (s *Server) serveStream(ctx context.Context, stream io.ReadWriteCloser) error {
	session := s.newSession(ctx)
	conn, err := jsonrpc.NewConn(jsonrpc.ConnOptions{
		Stream:  stream,
		Handler: session,
		Logger:  s.logger,
	})
	if err != nil {
		session.cancel()
		return fmt.Errorf("server: create connection: %w", err)
	}
	session.bindConn(conn)
	return s.runSession(ctx, session, conn)
}

func (s *Server) serveJSONRPC(ctx context.Context, conn *jsonrpc.Conn) error {
	session := s.newSession(ctx)
	session.bindConn(conn)
	if err := conn.SetHandler(session); err != nil {
		session.cancel()
		return fmt.Errorf("server: attach connection handler: %w", err)
	}
	return s.runSession(ctx, session, conn)
}

func (s *Server) runSession(ctx context.Context, session *Session, conn *jsonrpc.Conn) error {
	s.seal()
	outcome := waitForSession(ctx, session, conn)
	session.cancel()
	if err := conn.Close(); err != nil && !errors.Is(err, io.EOF) {
		s.logger.Debug("server: connection close returned an error", "session", session.id, "error", err)
	}
	session.wait()
	return outcome
}

func (s *Server) seal() {
	s.mu.Lock()
	s.served = true
	s.mu.Unlock()
}

func waitForSession(ctx context.Context, session *Session, conn *jsonrpc.Conn) error {
	if exited, clean := session.exitState(); exited {
		return exitResult(clean)
	}
	select {
	case <-ctx.Done():
		if exited, clean := session.exitState(); exited {
			return exitResult(clean)
		}
		return ctx.Err()
	case <-session.exitCh:
		_, clean := session.exitState()
		return exitResult(clean)
	case <-conn.Done():
		if exited, clean := session.exitState(); exited {
			return exitResult(clean)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return ErrExitWithoutShutdown
	}
}

func exitResult(clean bool) error {
	if clean {
		return nil
	}
	return ErrExitWithoutShutdown
}

func (s *Server) newSession(ctx context.Context) *Session {
	sessionCtx, cancel := context.WithCancel(ctx)
	id := fmt.Sprintf("session-%d", s.nextSessionID.Add(1))
	session := &Session{
		server:    s,
		ctx:       sessionCtx,
		cancel:    cancel,
		id:        id,
		connReady: make(chan struct{}),
		exitCh:    make(chan struct{}),
		inflight:  make(map[string]*inflightRequest),
		progress:  newProgressTracker(),
		encoding:  lsp318.PositionEncodingKindUTF16,
	}
	session.client = &Client{session: session}
	return session
}
