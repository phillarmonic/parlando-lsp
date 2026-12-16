package server

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

// CommandHandler handles one workspace/executeCommand command. Arguments are
// decoded from the command's arguments array into typed values of type A.
type CommandHandler[A, R any] func(ctx context.Context, session *Session, arguments []A) (R, error)

type commandEntry struct {
	invoke func(ctx context.Context, session *Session, params lsp318.ExecuteCommandParams) (any, error)
}

// HandleCommand registers a typed workspace/executeCommand command. The first
// command installs the command dispatcher and every registered command is
// advertised through executeCommandProvider. Duplicate commands and
// registrations after Serve starts are rejected.
func (s *Server) HandleCommand[A, R any](command string, handler CommandHandler[A, R]) error {
	if command == "" || strings.TrimSpace(command) != command {
		return fmt.Errorf("%w: %q", ErrInvalidCommand, command)
	}
	if handler == nil {
		return fmt.Errorf("%w: %s", ErrNilHandler, command)
	}
	entry := newCommandEntry(command, handler)
	method := lsp318.WorkspaceExecuteCommand.Method()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.served {
		return fmt.Errorf("%w: %s", ErrServerStarted, method)
	}
	if _, exists := s.commands[command]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateCommand, command)
	}
	if existing, exists := s.requests[method]; exists {
		if !existing.internalCommands {
			return fmt.Errorf("%w: %s", ErrDuplicateMethod, method)
		}
	} else {
		if _, exists := s.notifications[method]; exists {
			return fmt.Errorf("%w: %s", ErrDuplicateMethod, method)
		}
		s.requests[method] = &methodEntry{
			invoke: func(ctx context.Context, session *Session, raw jsontext.Value) (jsontext.Value, error) {
				return session.handleExecuteCommand(ctx, raw)
			},
			capability:       lsp318.WorkspaceExecuteCommand.ServerCapability(),
			internalCommands: true,
		}
	}
	s.commands[command] = entry
	return nil
}

func newCommandEntry[A, R any](command string, handler CommandHandler[A, R]) *commandEntry {
	return &commandEntry{invoke: func(ctx context.Context, session *Session, params lsp318.ExecuteCommandParams) (any, error) {
		var arguments []A
		if len(params.Arguments) > 0 {
			encoded, err := json.Marshal(params.Arguments, json.Deterministic(true))
			if err != nil {
				return nil, invalidParamsError()
			}
			if err := json.Unmarshal(encoded, &arguments); err != nil {
				session.server.logger.Debug("server: invalid command arguments",
					"command", command, "session", session.id, "error", err)
				return nil, invalidParamsError()
			}
		}
		return handler(ctx, session, arguments)
	}}
}

func (s *Server) commandEntry(command string) *commandEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.commands[command]
}

func (s *Session) handleExecuteCommand(ctx context.Context, raw jsontext.Value) (jsontext.Value, error) {
	params, err := decodeParams[lsp318.ExecuteCommandParams](raw)
	if err != nil {
		return nil, invalidParamsError()
	}
	entry := s.server.commandEntry(params.Command)
	if entry == nil {
		return nil, jsonrpc.NewError(jsonrpc.RequestFailed, "unknown command: "+params.Command, nil)
	}
	result, err := invokeCommand(ctx, s, params.Command, entry, params)
	if err != nil {
		if rpcErr, ok := errors.AsType[*jsonrpc.Error](err); ok {
			return nil, rpcErr
		}
		return nil, jsonrpc.NewError(jsonrpc.RequestFailed, err.Error(), nil)
	}
	encoded, err := s.encodeValue(result)
	if err != nil {
		return nil, err
	}
	rawValue, err := protocol.ParseRawValue(encoded)
	if err != nil {
		return nil, err
	}
	var envelope protocol.Nullable[lsp318.LSPAny]
	if rawValue.IsNull() {
		envelope = protocol.NullOf[lsp318.LSPAny]()
	} else {
		envelope = protocol.Some(rawValue)
	}
	return encodeResult(s, envelope)
}

func invokeCommand(ctx context.Context, session *Session, command string, entry *commandEntry, params lsp318.ExecuteCommandParams) (result any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			session.server.logger.Error("server: command handler panicked",
				"command", command, "session", session.id)
			result = nil
			err = errors.New("command handler failed")
		}
	}()
	return entry.invoke(ctx, session, params)
}
