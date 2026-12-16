package server

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

type transitionKind uint8

const (
	transitionNone transitionKind = iota
	transitionInitialize
	transitionShutdown
)

func (s *Session) enterRequest(method string) (transitionKind, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch method {
	case lsp318.Initialize.Method():
		if s.state == stateNew {
			s.state = stateInitializing
			return transitionInitialize, nil
		}
		return transitionNone, jsonrpc.NewError(jsonrpc.InvalidRequest, "initialize has already been handled", nil)
	case lsp318.Shutdown.Method():
		switch s.state {
		case stateNew, stateInitializing:
			return transitionNone, jsonrpc.NewError(jsonrpc.ServerNotInitialized, "server not initialized", nil)
		case stateInitialized:
			s.state = stateShuttingDown
			return transitionShutdown, nil
		default:
			return transitionNone, jsonrpc.NewError(jsonrpc.InvalidRequest, "server is shutting down", nil)
		}
	default:
		switch s.state {
		case stateInitialized:
			return transitionNone, nil
		case stateNew, stateInitializing:
			return transitionNone, jsonrpc.NewError(jsonrpc.ServerNotInitialized, "server not initialized", nil)
		default:
			return transitionNone, jsonrpc.NewError(jsonrpc.InvalidRequest, "server is shutting down", nil)
		}
	}
}

func (s *Session) commitRequest(kind transitionKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch kind {
	case transitionInitialize:
		if s.state == stateInitializing {
			s.state = stateInitialized
		}
	case transitionShutdown:
		if s.state == stateShuttingDown {
			s.state = stateShuttingDown
		}
	}
}

func (s *Session) rollbackRequest(kind transitionKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch kind {
	case transitionInitialize:
		if s.state == stateInitializing {
			s.state = stateNew
		}
	case transitionShutdown:
		if s.state == stateShuttingDown {
			s.state = stateInitialized
		}
	}
}

func (s *Session) runInitialize(_ context.Context, _ *Session, _ string, raw jsontext.Value) (jsontext.Value, error) {
	params, err := decodeParams[lsp318.InitializeParams](raw)
	if err != nil {
		s.server.logger.Debug("server: invalid initialize params", "session", s.id, "error", err)
		return nil, invalidParamsError()
	}
	encoding, err := validateInitializeParams(params)
	if err != nil {
		s.server.logger.Debug("server: initialize validation failed", "session", s.id, "error", err)
		return nil, jsonrpc.NewError(jsonrpc.InvalidParams, "invalid initialize params", nil)
	}
	store, err := document.NewStore(document.StoreOptions{
		Logger:            s.server.logger,
		Encoding:          encoding,
		SaveNotifications: true,
	})
	if err != nil {
		return nil, err
	}
	capabilities, err := s.server.buildServerCapabilities(encoding)
	if err != nil {
		s.server.logger.Error("server: capability computation failed", "session", s.id, "error", err)
		return nil, err
	}
	capabilities = filterCapabilities(capabilities, s.server.profile, &params.Capabilities)
	if err := validateCapabilities(capabilities, s.server.profile, &params.Capabilities); err != nil {
		s.server.logger.Error("server: capability validation failed", "session", s.id, "error", err)
		return nil, err
	}
	clientCaps := params.Capabilities
	marshalers := lsp318.ProfileMarshalers(s.server.profile, &clientCaps)
	s.mu.Lock()
	s.clientCaps = clientCaps
	s.clientInfo = params.ClientInfo
	s.rootURI = params.RootURI   //nolint:staticcheck // observes the deprecated root URI.
	s.rootPath = params.RootPath //nolint:staticcheck // observes the deprecated root path.
	s.workspaceFolders = params.WorkspaceFolders
	s.initOptions = params.InitializationOptions
	s.encoding = encoding
	s.marshalers = marshalers
	s.store = store
	s.mu.Unlock()
	if s.server.watchProcess {
		if processID, ok := params.ProcessID.Get(); ok && processID > 0 {
			s.watchProcess(processID)
		}
	}

	serverVersion := s.server.version
	result := lsp318.InitializeResult{
		Capabilities: capabilities,
		ServerInfo: &lsp318.ServerInfo{
			Name:    s.server.name,
			Version: &serverVersion,
		},
	}
	return encodeResult(s, result)
}

func validateInitializeParams(params lsp318.InitializeParams) (lsp318.PositionEncodingKind, error) {
	if processID, ok := params.ProcessID.Get(); ok && processID < 0 {
		return "", errors.New("processId must not be negative")
	}
	if rootURI, ok := params.RootURI.Get(); ok { //nolint:staticcheck // validates the deprecated root URI.
		if _, err := document.ParseURI(rootURI); err != nil {
			return "", fmt.Errorf("rootUri: %w", err)
		}
	}
	if folders, ok := params.WorkspaceFolders.Get(); ok {
		for index, folder := range folders {
			if _, err := document.ParseURI(folder.URI); err != nil {
				return "", fmt.Errorf("workspaceFolders[%d].uri: %w", index, err)
			}
		}
	}
	return selectPositionEncoding(params.Capabilities), nil
}

func selectPositionEncoding(capabilities lsp318.ClientCapabilities) lsp318.PositionEncodingKind {
	if capabilities.General != nil {
		for _, encoding := range capabilities.General.PositionEncodings {
			switch encoding {
			case lsp318.PositionEncodingKindUTF16, lsp318.PositionEncodingKindUTF8, lsp318.PositionEncodingKindUTF32:
				return encoding
			}
		}
	}
	return lsp318.PositionEncodingKindUTF16
}

func (s *Session) runShutdown(_ context.Context, _ *Session, _ string, raw jsontext.Value) (jsontext.Value, error) {
	if _, err := decodeParams[protocol.NoParams](raw); err != nil {
		return nil, invalidParamsError()
	}
	return jsontext.Value("null"), nil
}

func (s *Session) handleExit() {
	s.mu.Lock()
	if s.state == stateExited {
		s.mu.Unlock()
		return
	}
	clean := s.state == stateShuttingDown
	s.state = stateExited
	s.exitClean = clean
	close(s.exitCh)
	s.mu.Unlock()
	s.cancel()
}
