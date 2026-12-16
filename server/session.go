package server

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"runtime/pprof"
	"strings"
	"sync"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

type lifecycleState uint8

const (
	stateNew lifecycleState = iota
	stateInitializing
	stateInitialized
	stateShuttingDown
	stateExited
)

// Session holds the per-connection lifecycle, negotiated capabilities and open
// documents. Handlers receive the Session to read immutable document snapshots.
type Session struct {
	ctx              context.Context
	conn             *jsonrpc.Conn
	cancel           context.CancelFunc
	store            *document.Store
	client           *Client
	progress         *progressTracker
	inflight         map[string]*inflightRequest
	notifyTail       chan struct{}
	exitCh           chan struct{}
	connReady        chan struct{}
	server           *Server
	clientInfo       *lsp318.ClientInfo
	marshalers       *json.Marshalers
	encoding         lsp318.PositionEncodingKind
	id               string
	clientCaps       lsp318.ClientCapabilities
	rootPath         protocol.Nullable[string]
	initOptions      lsp318.LSPAny
	rootURI          protocol.Nullable[string]
	workspaceFolders protocol.Nullable[[]lsp318.WorkspaceFolder]
	wg               sync.WaitGroup
	mu               sync.Mutex
	notifyMu         sync.Mutex
	state            lifecycleState
	initializedSeen  bool
	exitClean        bool
}

var _ jsonrpc.Handler = (*Session)(nil)

// ID returns the connection's logging identifier.
func (s *Session) ID() string { return s.id }

// Encoding returns the position encoding selected during initialize.
func (s *Session) Encoding() lsp318.PositionEncodingKind {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.encoding
}

// Snapshot returns the current immutable snapshot for uri, or false when the
// document is not open.
func (s *Session) Snapshot(uri string) (*document.Snapshot, bool) {
	store := s.documentStore()
	if store == nil {
		return nil, false
	}
	return store.Snapshot(uri)
}

// Snapshots returns the current immutable snapshots of every open document,
// ordered by normalized URI.
func (s *Session) Snapshots() []*document.Snapshot {
	store := s.documentStore()
	if store == nil {
		return nil
	}
	return store.Snapshots()
}

// ClientCapabilities returns the client capabilities recorded from the
// session's initialize request. The result is empty before initialize
// succeeds.
func (s *Session) ClientCapabilities() lsp318.ClientCapabilities {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clientCaps
}

// Document returns the open document record for uri.
func (s *Session) Document(uri string) (document.OpenDocument, bool) {
	store := s.documentStore()
	if store == nil {
		return document.OpenDocument{}, false
	}
	return store.Document(uri)
}

func (s *Session) documentStore() *document.Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store
}

func (s *Session) bindConn(conn *jsonrpc.Conn) {
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
	close(s.connReady)
}

func (s *Session) connection() *jsonrpc.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}

func (s *Session) wait() {
	s.wg.Wait()
}

func (s *Session) exitState() (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == stateExited, s.exitClean
}

// HandleMessage implements jsonrpc.Handler. It starts request goroutines and
// queues notifications in receipt order, returning promptly to the read loop.
func (s *Session) HandleMessage(ctx context.Context, conn *jsonrpc.Conn, msg *jsonrpc.Message) {
	select {
	case <-s.connReady:
	case <-s.ctx.Done():
		return
	}
	if msg == nil || s.ctx.Err() != nil {
		return
	}
	switch msg.Kind {
	case jsonrpc.KindRequest:
		s.handleRequest(ctx, conn, msg)
	case jsonrpc.KindNotification:
		s.handleNotification(msg)
	}
}

func (s *Session) handleRequest(handlerCtx context.Context, conn *jsonrpc.Conn, msg *jsonrpc.Message) {
	key := cancelKeyForID(msg.ID)
	reqCtx, cancel := context.WithCancel(handlerCtx)
	stopSessionCancel := context.AfterFunc(s.ctx, cancel) //nolint:contextcheck // The request ends when either the connection handler context or the session context ends.
	token := &inflightRequest{cancel: cancel}

	s.mu.Lock()
	s.inflight[key] = token
	s.mu.Unlock()
	barrier := s.notificationBarrier()

	s.wg.Go(func() {
		defer stopSessionCancel()
		defer cancel()
		defer s.removeInflight(key, token)

		var result jsontext.Value
		var err error
		if barrier != nil {
			select {
			case <-barrier:
			case <-reqCtx.Done():
				err = reqCtx.Err()
				s.finishRequest(context.WithoutCancel(reqCtx), conn, msg, nil, err)
				return
			}
		}
		if reqCtx.Err() != nil {
			s.finishRequest(context.WithoutCancel(reqCtx), conn, msg, nil, reqCtx.Err())
			return
		}
		pprof.Do(reqCtx, pprof.Labels("lsp.method", msg.Method), func(ctx context.Context) {
			result, err = s.dispatchRequest(ctx, msg)
		})
		s.finishRequest(context.WithoutCancel(reqCtx), conn, msg, result, err)
	})
}

func (s *Session) finishRequest(ctx context.Context, conn *jsonrpc.Conn, msg *jsonrpc.Message, result jsontext.Value, err error) {
	if err != nil {
		rpcErr := s.normalizeRequestError(err)
		response := jsonrpc.NewErrorResponse(msg.ID, rpcErr)
		if sendErr := conn.Send(ctx, response); sendErr != nil && s.ctx.Err() == nil {
			s.server.logger.Warn("server: send error response failed",
				"method", msg.Method, "id", requestIDText(msg.ID), "session", s.id, "error", sendErr)
		}
		return
	}
	if result == nil {
		result = jsontext.Value("null")
	}
	response := jsonrpc.NewResponse(msg.ID, result)
	if sendErr := conn.Send(ctx, response); sendErr != nil && s.ctx.Err() == nil {
		s.server.logger.Warn("server: send response failed",
			"method", msg.Method, "id", requestIDText(msg.ID), "session", s.id, "error", sendErr)
	}
}

func (s *Session) removeInflight(key string, token *inflightRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inflight[key] == token {
		delete(s.inflight, key)
	}
}

func (s *Session) notificationBarrier() chan struct{} {
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	return s.notifyTail
}

func (s *Session) handleNotification(msg *jsonrpc.Message) {
	switch msg.Method {
	case lsp318.Initialized.Method():
		s.handleInitialized(msg.Params)
		return
	case lsp318.Exit.Method():
		s.handleExit()
		return
	case lsp318.CancelRequest.Method():
		s.handleCancel(msg.Params)
		return
	}

	entry, ok := s.server.notificationEntry(msg.Method)
	if !ok || !s.methodAllowed(msg.Method) {
		if !strings.HasPrefix(msg.Method, "$/") {
			s.server.logger.Debug("server: ignoring unknown notification",
				"method", msg.Method, "session", s.id)
		}
		return
	}
	s.enqueueNotification(msg.Method, msg.Params, entry)
}

func (s *Session) enqueueNotification(method string, params jsontext.Value, entry *methodEntry) {
	s.notifyMu.Lock()
	previous := s.notifyTail
	done := make(chan struct{})
	s.notifyTail = done
	s.notifyMu.Unlock()

	s.wg.Go(func() {
		defer close(done)
		if previous != nil {
			select {
			case <-previous:
			case <-s.ctx.Done():
				return
			}
		}
		if s.ctx.Err() != nil {
			return
		}
		pprof.Do(s.ctx, pprof.Labels("lsp.method", method), func(ctx context.Context) {
			if err := s.dispatchNotification(ctx, method, params, entry); err != nil {
				s.server.logger.Error("server: notification handler failed",
					"method", method, "session", s.id, "error", err)
			}
		})
	})
}

func (s *Session) dispatchNotification(ctx context.Context, method string, params jsontext.Value, entry *methodEntry) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			s.server.logger.Error("server: notification handler panicked",
				"method", method, "session", s.id, "panic", fmt.Sprint(recovered))
			err = jsonrpc.NewError(jsonrpc.InternalError, "internal error", nil)
		}
	}()
	if !s.notificationAllowed(method) {
		s.server.logger.Debug("server: ignoring notification in lifecycle state",
			"method", method, "session", s.id)
		return nil
	}
	chain := s.notificationChain(entry)
	_, err = chain(ctx, s, method, params)
	return err
}

func (s *Session) notificationAllowed(method string) bool {
	s.mu.Lock()
	state := s.state
	s.mu.Unlock()
	if state == stateInitialized {
		return true
	}
	if state == stateNew || state == stateInitializing {
		switch method {
		case "window/logMessage", "window/showMessage", "telemetry/event", "$/logTrace":
			return true
		}
	}
	return false
}

func (s *Session) handleInitialized(params jsontext.Value) {
	if _, err := decodeParams[lsp318.InitializedParams](params); err != nil {
		s.server.logger.Warn("server: malformed initialized notification",
			"method", lsp318.Initialized.Method(), "session", s.id, "error", err)
		return
	}
	s.mu.Lock()
	if s.state == stateInitialized && !s.initializedSeen {
		s.initializedSeen = true
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.server.logger.Warn("server: ignored initialized notification",
		"method", lsp318.Initialized.Method(), "session", s.id)
}

func decodeParams[P any](params jsontext.Value) (P, error) {
	var value P
	trimmed := bytes.TrimSpace(params)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		if optionalParams[P]() {
			return value, nil
		}
		return value, errors.New("missing params")
	}
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return value, err
	}
	return value, nil
}

func optionalParams[P any]() bool {
	paramType := reflect.TypeFor[P]()
	if paramType == reflect.TypeFor[protocol.NoParams]() {
		return true
	}
	return paramType.Kind() == reflect.Struct && paramType.NumField() == 0
}
