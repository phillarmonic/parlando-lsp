package server

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"runtime/pprof"
	"time"
)

// Next invokes the next middleware or the final method handler. Middleware
// may replace ctx or params before calling next.
type Next func(ctx context.Context, params jsontext.Value) (jsontext.Value, error)

// Middleware wraps request and notification handlers. Middleware runs in
// registration order, so the first registered middleware is outermost.
type Middleware func(ctx context.Context, session *Session, method string, params jsontext.Value, next Next) (jsontext.Value, error)

type handlerFunc func(ctx context.Context, session *Session, method string, params jsontext.Value) (jsontext.Value, error)

func wrapMiddleware(middleware Middleware, next handlerFunc) handlerFunc {
	return func(ctx context.Context, session *Session, method string, params jsontext.Value) (jsontext.Value, error) {
		return middleware(ctx, session, method, params, func(nextCtx context.Context, nextParams jsontext.Value) (jsontext.Value, error) {
			return next(nextCtx, session, method, nextParams)
		})
	}
}

func (s *Session) loggingMiddleware() Middleware {
	return func(ctx context.Context, session *Session, method string, params jsontext.Value, next Next) (result jsontext.Value, err error) {
		started := time.Now()
		s.server.logger.Debug("server: request started", "method", method, "session", s.id)
		defer func() {
			s.server.logger.Debug("server: request finished",
				"method", method, "session", s.id, "duration", time.Since(started), "failed", err != nil)
		}()
		return next(ctx, params)
	}
}

type handlerOutcome struct {
	err    error
	result jsontext.Value
}

func (s *Session) timeoutMiddleware() Middleware {
	return func(ctx context.Context, session *Session, method string, params jsontext.Value, next Next) (jsontext.Value, error) {
		timeout := s.server.timeoutFor(method)
		if timeout <= 0 {
			return next(ctx, params)
		}
		timeoutCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		done := make(chan handlerOutcome, 1)
		session.wg.Go(func() {
			pprof.Do(timeoutCtx, pprof.Labels("lsp.method", method), func(labelled context.Context) {
				result, err := next(labelled, params)
				done <- handlerOutcome{result: result, err: err}
			})
		})
		select {
		case outcome := <-done:
			if errors.Is(timeoutCtx.Err(), context.DeadlineExceeded) {
				return nil, timeoutRequestError()
			}
			return outcome.result, outcome.err
		case <-timeoutCtx.Done():
			if errors.Is(timeoutCtx.Err(), context.DeadlineExceeded) {
				return nil, timeoutRequestError()
			}
			outcome := <-done
			if errors.Is(timeoutCtx.Err(), context.DeadlineExceeded) {
				return nil, timeoutRequestError()
			}
			return outcome.result, outcome.err
		}
	}
}

func (s *Session) lifecycleMiddleware() Middleware {
	return func(ctx context.Context, session *Session, method string, params jsontext.Value, next Next) (result jsontext.Value, err error) {
		transition, transitionErr := s.enterRequest(method)
		if transitionErr != nil {
			return nil, transitionErr
		}
		committed := false
		defer func() {
			if transition != transitionNone && !committed {
				s.rollbackRequest(transition)
			}
		}()
		result, err = next(ctx, params)
		if err != nil {
			return result, err
		}
		if transition != transitionNone {
			s.commitRequest(transition)
			committed = true
		}
		return result, nil
	}
}
