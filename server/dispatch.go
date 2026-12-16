package server

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func (s *Session) dispatchRequest(ctx context.Context, msg *jsonrpc.Message) (result jsontext.Value, err error) {
	method := msg.Method
	defer func() {
		if recovered := recover(); recovered != nil {
			s.server.logger.Error("server: request handler panicked",
				"method", method, "id", requestIDText(msg.ID), "session", s.id, "panic", fmt.Sprint(recovered))
			result = nil
			err = jsonrpc.NewError(jsonrpc.InternalError, "internal error", nil)
			return
		}
		if err != nil {
			_, rpcFailure := errors.AsType[*jsonrpc.Error](err)
			_, userFailure := errors.AsType[*RequestError](err)
			if !rpcFailure && !userFailure && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				s.server.logger.Error("server: request failed",
					"method", method, "id", requestIDText(msg.ID), "session", s.id, "error", err)
			}
			err = s.normalizeRequestError(err)
		}
	}()
	chain := s.requestChain(method)
	return chain(ctx, s, method, msg.Params)
}

func (s *Session) requestChain(method string) handlerFunc {
	var chain handlerFunc
	switch method {
	case lsp318.Initialize.Method():
		chain = s.runInitialize
	case lsp318.Shutdown.Method():
		chain = s.runShutdown
	default:
		if entry := s.server.requestEntry(method); entry != nil {
			chain = s.profileGatedEntry(method, entry)
		} else {
			chain = methodNotFound
		}
	}
	for _, middleware := range slices.Backward(s.server.middleware) {
		chain = wrapMiddleware(middleware, chain)
	}
	chain = wrapMiddleware(s.timeoutMiddleware(), chain)
	chain = wrapMiddleware(s.lifecycleMiddleware(), chain)
	chain = wrapMiddleware(s.loggingMiddleware(), chain)
	return chain
}

func (s *Session) notificationChain(entry *methodEntry) handlerFunc {
	chain := adaptEntry(entry.invoke)
	for _, middleware := range slices.Backward(s.server.middleware) {
		chain = wrapMiddleware(middleware, chain)
	}
	chain = wrapMiddleware(s.timeoutMiddleware(), chain)
	return chain
}

func adaptEntry(entry handlerFunc3) handlerFunc {
	return func(ctx context.Context, session *Session, method string, params jsontext.Value) (jsontext.Value, error) {
		return entry(ctx, session, params)
	}
}

func (s *Session) profileGatedEntry(method string, entry *methodEntry) handlerFunc {
	return func(ctx context.Context, session *Session, _ string, params jsontext.Value) (jsontext.Value, error) {
		if !s.methodAllowed(method) {
			return nil, jsonrpc.NewError(jsonrpc.MethodNotFound, "method not found", nil)
		}
		return entry.invoke(ctx, session, params)
	}
}

func (s *Session) methodAllowed(method string) bool {
	s.mu.Lock()
	caps := s.clientCaps
	s.mu.Unlock()
	return lsp318.ProfileMethodAllowed(s.server.profile, &caps, method)
}

func methodNotFound(_ context.Context, _ *Session, _ string, _ jsontext.Value) (jsontext.Value, error) {
	return nil, jsonrpc.NewError(jsonrpc.MethodNotFound, "method not found", nil)
}
