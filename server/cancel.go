package server

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"strconv"
	"time"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

type inflightRequest struct {
	cancel context.CancelFunc
}

func (s *Server) timeoutFor(method string) time.Duration {
	if timeout, ok := s.methodTimeouts[method]; ok {
		return timeout
	}
	return s.timeout
}

func timeoutRequestError() *jsonrpc.Error {
	return jsonrpc.NewError(jsonrpc.RequestCancelled, "request timed out", nil)
}

func (s *Session) handleCancel(params jsontext.Value) {
	trimmed := bytes.TrimSpace(params)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return
	}
	var cancelParams lsp318.CancelParams
	if err := json.Unmarshal(trimmed, &cancelParams); err != nil {
		s.server.logger.Debug("server: malformed cancellation notification",
			"method", lsp318.CancelRequest.Method(), "session", s.id, "error", err)
		return
	}
	key := cancelKeyFromParams(cancelParams)
	if key == "" {
		return
	}
	s.mu.Lock()
	token := s.inflight[key]
	s.mu.Unlock()
	if token != nil {
		token.cancel()
	}
}

func cancelKeyForID(id jsonrpc.ID) string {
	if value, ok := id.StringValue(); ok {
		return "s:" + value
	}
	return "n:" + string(bytes.TrimSpace(id.Raw()))
}

func cancelKeyFromParams(params lsp318.CancelParams) string {
	switch value := params.ID.Value.(type) {
	case string:
		return "s:" + value
	case int32:
		return "n:" + strconv.FormatInt(int64(value), 10)
	default:
		return ""
	}
}

func requestIDText(id jsonrpc.ID) string {
	return string(bytes.TrimSpace(id.Raw()))
}

func (s *Session) normalizeRequestError(err error) *jsonrpc.Error {
	if err == nil {
		return nil
	}
	if rpcErr, ok := errors.AsType[*jsonrpc.Error](err); ok {
		return rpcErr
	}
	if requestErr, ok := errors.AsType[*RequestError](err); ok {
		code := jsonrpc.ErrorCode(requestErr.Code)
		if code == 0 {
			code = jsonrpc.RequestFailed
		}
		message := requestErr.Error()
		if message == "" {
			message = "request failed"
		}
		return jsonrpc.NewError(code, message, nil)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return jsonrpc.NewError(jsonrpc.RequestCancelled, "request timed out", nil)
	}
	if errors.Is(err, context.Canceled) {
		return jsonrpc.NewError(jsonrpc.RequestCancelled, "request cancelled", nil)
	}
	return jsonrpc.NewError(jsonrpc.InternalError, "internal error", nil)
}

func (s *Session) watchProcess(processID int32) {
	alive := s.server.processAlive
	interval := s.server.processPollInterval
	s.wg.Go(func() {
		if !alive(int(processID)) {
			s.cancel()
			return
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
				if !alive(int(processID)) {
					s.cancel()
					return
				}
			}
		}
	})
}
