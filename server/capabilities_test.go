package server_test

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/jsonrpc"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp317"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

func decodeInitialize(t *testing.T, raw jsontext.Value) lsp318.InitializeResult {
	t.Helper()
	var result lsp318.InitializeResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode InitializeResult: %v", err)
	}
	return result
}

func initializeResult(t *testing.T, srv *server.Server, params string) jsontext.Value {
	t.Helper()
	h := startHarness(t, srv)
	defer h.close(t)
	return initializeSession(t, h, params)
}

func TestCapabilitiesDeriveFromTypedHandlers(t *testing.T) {
	srv := newTestServer(t, server.Options{Name: "capabilities", Profile: protocol.Profile318})
	if err := srv.HandleRequest(lsp318.TextDocumentHover, func(context.Context, *server.Session, lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		return protocol.NullOf[lsp318.Hover](), nil
	}); err != nil {
		t.Fatalf("hover: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentSignatureHelp, func(context.Context, *server.Session, lsp318.SignatureHelpParams) (protocol.Nullable[lsp318.SignatureHelp], error) {
		return protocol.NullOf[lsp318.SignatureHelp](), nil
	}, lsp318.SignatureHelpOptions{
		TriggerCharacters:   []string{"(", ","},
		RetriggerCharacters: []string{","},
	}); err != nil {
		t.Fatalf("signature help: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentCompletion, func(context.Context, *server.Session, lsp318.CompletionParams) (protocol.Nullable[lsp318.TextDocumentCompletionResult], error) {
		return protocol.NullOf[lsp318.TextDocumentCompletionResult](), nil
	}, lsp318.CompletionOptions{TriggerCharacters: []string{"."}}); err != nil {
		t.Fatalf("completion: %v", err)
	}
	if err := srv.HandleRequest(lsp318.CompletionItemResolve, func(_ context.Context, _ *server.Session, params lsp318.CompletionItem) (lsp318.CompletionItem, error) {
		return params, nil
	}); err != nil {
		t.Fatalf("completion resolve: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentCodeAction, func(context.Context, *server.Session, lsp318.CodeActionParams) (protocol.Nullable[[]lsp318.TextDocumentCodeActionResult], error) {
		return protocol.NullOf[[]lsp318.TextDocumentCodeActionResult](), nil
	}, lsp318.CodeActionOptions{CodeActionKinds: []lsp318.CodeActionKind{lsp318.CodeActionKindQuickFix, lsp318.CodeActionKindRefactor}}); err != nil {
		t.Fatalf("code action: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentSemanticTokensFull, func(context.Context, *server.Session, lsp318.SemanticTokensParams) (protocol.Nullable[lsp318.SemanticTokens], error) {
		return protocol.NullOf[lsp318.SemanticTokens](), nil
	}, lsp318.SemanticTokensOptions{
		Legend: lsp318.SemanticTokensLegend{TokenTypes: []string{"keyword", "string"}, TokenModifiers: []string{"readonly"}},
		Full:   lsp318.NewSemanticTokensOptionsFullFromBool(true),
	}); err != nil {
		t.Fatalf("semantic tokens: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentSemanticTokensRange, func(context.Context, *server.Session, lsp318.SemanticTokensRangeParams) (protocol.Nullable[lsp318.SemanticTokens], error) {
		return protocol.NullOf[lsp318.SemanticTokens](), nil
	}); err != nil {
		t.Fatalf("semantic tokens range: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentSemanticTokensFullDelta, func(context.Context, *server.Session, lsp318.SemanticTokensDeltaParams) (protocol.Nullable[lsp318.TextDocumentSemanticTokensFullDeltaResult], error) {
		return protocol.NullOf[lsp318.TextDocumentSemanticTokensFullDeltaResult](), nil
	}); err != nil {
		t.Fatalf("semantic tokens delta: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentRename, func(context.Context, *server.Session, lsp318.RenameParams) (protocol.Nullable[lsp318.WorkspaceEdit], error) {
		return protocol.NullOf[lsp318.WorkspaceEdit](), nil
	}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentPrepareRename, func(context.Context, *server.Session, lsp318.PrepareRenameParams) (protocol.Nullable[lsp318.PrepareRenameResult], error) {
		return protocol.NullOf[lsp318.PrepareRenameResult](), nil
	}); err != nil {
		t.Fatalf("prepare rename: %v", err)
	}
	if err := srv.HandleNotification(lsp318.WorkspaceDidChangeWorkspaceFolders, func(context.Context, *server.Session, lsp318.DidChangeWorkspaceFoldersParams) error {
		return nil
	}); err != nil {
		t.Fatalf("workspace folders: %v", err)
	}
	if err := srv.HandleNotification(lsp318.WorkspaceDidCreateFiles, func(context.Context, *server.Session, lsp318.CreateFilesParams) error {
		return nil
	}); err != nil {
		t.Fatalf("file operations: %v", err)
	}
	if err := srv.HandleRawRequest("textDocument/definition", func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return jsontext.Value("null"), nil
	}); err != nil {
		t.Fatalf("raw definition: %v", err)
	}

	result := decodeInitialize(t, initializeResult(t, srv, minimalInitialize))
	caps := result.Capabilities
	if caps.HoverProvider.Value != true {
		t.Fatalf("HoverProvider = %#v, want true", caps.HoverProvider.Value)
	}
	if caps.DefinitionProvider.Value != nil {
		t.Fatalf("DefinitionProvider = %#v, want absent for raw handler", caps.DefinitionProvider.Value)
	}
	if caps.SignatureHelpProvider == nil || !slices.Equal(caps.SignatureHelpProvider.TriggerCharacters, []string{"(", ","}) ||
		!slices.Equal(caps.SignatureHelpProvider.RetriggerCharacters, []string{","}) {
		t.Fatalf("SignatureHelpProvider = %+v, want trigger and retrigger options", caps.SignatureHelpProvider)
	}
	if caps.CompletionProvider == nil || !slices.Equal(caps.CompletionProvider.TriggerCharacters, []string{"."}) ||
		caps.CompletionProvider.ResolveProvider == nil || !*caps.CompletionProvider.ResolveProvider {
		t.Fatalf("CompletionProvider = %+v, want trigger characters and resolveProvider from resolve handler", caps.CompletionProvider)
	}
	codeAction, ok := caps.CodeActionProvider.Value.(lsp318.CodeActionOptions)
	if !ok || !slices.Equal(codeAction.CodeActionKinds, []lsp318.CodeActionKind{lsp318.CodeActionKindQuickFix, lsp318.CodeActionKindRefactor}) {
		t.Fatalf("CodeActionProvider = %#v, want CodeActionOptions with codeActionKinds", caps.CodeActionProvider.Value)
	}
	semantic, ok := caps.SemanticTokensProvider.Value.(lsp318.SemanticTokensOptions)
	if !ok {
		t.Fatalf("SemanticTokensProvider = %#v, want SemanticTokensOptions", caps.SemanticTokensProvider.Value)
	}
	if !slices.Equal(semantic.Legend.TokenTypes, []string{"keyword", "string"}) ||
		!slices.Equal(semantic.Legend.TokenModifiers, []string{"readonly"}) {
		t.Fatalf("semantic legend = %+v, want supplied legend", semantic.Legend)
	}
	if semantic.Range.Value != true {
		t.Fatalf("semantic range = %#v, want true", semantic.Range.Value)
	}
	delta, ok := semantic.Full.Value.(lsp318.SemanticTokensFullDelta)
	if !ok || delta.Delta == nil || !*delta.Delta {
		t.Fatalf("semantic full = %#v, want delta full", semantic.Full.Value)
	}
	rename, ok := caps.RenameProvider.Value.(lsp318.RenameOptions)
	if !ok || rename.PrepareProvider == nil || !*rename.PrepareProvider {
		t.Fatalf("RenameProvider = %#v, want RenameOptions prepareProvider", caps.RenameProvider.Value)
	}
	if caps.Workspace == nil || caps.Workspace.WorkspaceFolders == nil ||
		caps.Workspace.WorkspaceFolders.Supported == nil || !*caps.Workspace.WorkspaceFolders.Supported ||
		caps.Workspace.WorkspaceFolders.ChangeNotifications.Value != true {
		t.Fatalf("WorkspaceFolders = %+v, want supported and change notifications", caps.Workspace)
	}
	if caps.Workspace.FileOperations == nil || caps.Workspace.FileOperations.DidCreate == nil ||
		caps.Workspace.FileOperations.DidCreate.Filters == nil {
		t.Fatalf("FileOperations = %+v, want didCreate with empty filters", caps.Workspace)
	}
	if caps.TextDocumentSync.Value == nil {
		t.Fatal("TextDocumentSync missing")
	}
	syncOptions, ok := caps.TextDocumentSync.Value.(lsp318.TextDocumentSyncOptions)
	if !ok {
		t.Fatalf("TextDocumentSync = %#v, want TextDocumentSyncOptions", caps.TextDocumentSync.Value)
	}
	if syncOptions.OpenClose == nil || !*syncOptions.OpenClose || syncOptions.Change == nil ||
		*syncOptions.Change != lsp318.TextDocumentSyncKindIncremental || syncOptions.Save.Value != true ||
		syncOptions.WillSave == nil || !*syncOptions.WillSave ||
		syncOptions.WillSaveWaitUntil == nil || !*syncOptions.WillSaveWaitUntil {
		t.Fatalf("TextDocumentSync options = %+v, want openClose, incremental change, save, willSave and willSaveWaitUntil", syncOptions)
	}
}

func TestNoCapabilityWithoutHandlerAndOptionValidation(t *testing.T) {
	empty := newTestServer(t, server.Options{Name: "empty", Profile: protocol.Profile318})
	result := decodeInitialize(t, initializeResult(t, empty, minimalInitialize))
	caps := result.Capabilities
	if !caps.HoverProvider.IsZero() || !caps.DefinitionProvider.IsZero() || caps.CompletionProvider != nil ||
		caps.SignatureHelpProvider != nil || !caps.CodeActionProvider.IsZero() || !caps.SemanticTokensProvider.IsZero() ||
		caps.ExecuteCommandProvider != nil || caps.Workspace != nil {
		t.Fatalf("empty server advertised capabilities: %+v", caps)
	}

	srv := newTestServer(t, server.Options{Name: "validation", Profile: protocol.Profile318})
	handler := func(context.Context, *server.Session, lsp318.SignatureHelpParams) (protocol.Nullable[lsp318.SignatureHelp], error) {
		return protocol.NullOf[lsp318.SignatureHelp](), nil
	}
	if err := srv.HandleRequest(lsp318.TextDocumentSignatureHelp, handler, lsp318.CompletionOptions{}); !errors.Is(err, server.ErrInvalidCapability) {
		t.Fatalf("wrong option type error = %v, want ErrInvalidCapability", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentSignatureHelp, handler, lsp318.SignatureHelpOptions{}, lsp318.SignatureHelpOptions{}); !errors.Is(err, server.ErrInvalidCapability) {
		t.Fatalf("too many options error = %v, want ErrInvalidCapability", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentSemanticTokensFull, func(context.Context, *server.Session, lsp318.SemanticTokensParams) (protocol.Nullable[lsp318.SemanticTokens], error) {
		return protocol.NullOf[lsp318.SemanticTokens](), nil
	}, lsp318.SemanticTokensOptions{}); !errors.Is(err, server.ErrInvalidCapability) {
		t.Fatalf("invalid semantic options error = %v, want ErrInvalidCapability", err)
	}
	if err := srv.HandleRequest(lsp318.TextDocumentHover, func(context.Context, *server.Session, lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		return protocol.NullOf[lsp318.Hover](), nil
	}, false); !errors.Is(err, server.ErrInvalidCapability) {
		t.Fatalf("disabled union option error = %v, want ErrInvalidCapability", err)
	}
	if err := srv.HandleNotification(lsp318.WorkspaceDidChangeConfiguration, func(context.Context, *server.Session, lsp318.DidChangeConfigurationParams) error {
		return nil
	}, lsp318.HoverOptions{}); !errors.Is(err, server.ErrInvalidCapability) {
		t.Fatalf("options without capability error = %v, want ErrInvalidCapability", err)
	}

	if err := srv.HandleRequest(lsp318.TextDocumentSignatureHelp, handler, lsp318.SignatureHelpOptions{TriggerCharacters: []string{"("}}); err != nil {
		t.Fatalf("valid registration after rejected options: %v", err)
	}
	result = decodeInitialize(t, initializeResult(t, srv, minimalInitialize))
	if result.Capabilities.SignatureHelpProvider == nil || result.Capabilities.CompletionProvider != nil {
		t.Fatalf("capabilities after rejected options = %+v, want only signatureHelpProvider", result.Capabilities)
	}
}

func TestCapabilityProfilesAndGating(t *testing.T) {
	contentHandler := func(_ context.Context, _ *server.Session, params lsp318.TextDocumentContentParams) (lsp318.TextDocumentContentResult, error) {
		return lsp318.TextDocumentContentResult{Text: "text:" + params.URI}, nil
	}
	contentOptions := lsp318.TextDocumentContentOptions{Schemes: []string{"file"}}

	t.Run("profile 317 strict decode and method rejection", func(t *testing.T) {
		srv := newTestServer(t, server.Options{Name: "p317", Profile: protocol.Profile317})
		if err := srv.HandleRequest(lsp318.WorkspaceTextDocumentContent, contentHandler, contentOptions); !errors.Is(err, server.ErrCapabilityUnsupported) {
			t.Fatalf("3.18 method in Profile317 = %v, want ErrCapabilityUnsupported", err)
		}
		if err := srv.HandleRawRequest(lsp318.WorkspaceTextDocumentContent.Method(), func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
			return jsontext.Value("{}"), nil
		}); !errors.Is(err, server.ErrCapabilityUnsupported) {
			t.Fatalf("raw 3.18 method in Profile317 = %v, want ErrCapabilityUnsupported", err)
		}
		if err := srv.HandleRequest(lsp318.TextDocumentHover, func(context.Context, *server.Session, lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
			return protocol.NullOf[lsp318.Hover](), nil
		}); err != nil {
			t.Fatalf("hover: %v", err)
		}
		if err := srv.HandleRequest(lsp318.TextDocumentSignatureHelp, func(context.Context, *server.Session, lsp318.SignatureHelpParams) (protocol.Nullable[lsp318.SignatureHelp], error) {
			return protocol.NullOf[lsp318.SignatureHelp](), nil
		}, lsp318.SignatureHelpOptions{TriggerCharacters: []string{"("}}); err != nil {
			t.Fatalf("signature help: %v", err)
		}
		raw := initializeResult(t, srv, minimalInitialize)
		var decoded lsp317.InitializeResult
		if err := json.Unmarshal(raw, &decoded, json.RejectUnknownMembers(true)); err != nil {
			t.Fatalf("Profile317 result does not strictly decode into lsp317: %v\n%s", err, raw)
		}
		if decoded.Capabilities.HoverProvider.Value != true || decoded.Capabilities.SignatureHelpProvider == nil {
			t.Fatalf("Profile317 capabilities = %+v, want hover and signature help", decoded.Capabilities)
		}
	})

	t.Run("profile compatible gates 3.18 capabilities and methods", func(t *testing.T) {
		srv := newTestServer(t, server.Options{Name: "compatible", Profile: protocol.ProfileCompatible})
		if err := srv.HandleRequest(lsp318.WorkspaceTextDocumentContent, contentHandler, contentOptions); err != nil {
			t.Fatalf("register content: %v", err)
		}
		if err := srv.HandleRequest(lsp318.TextDocumentHover, func(context.Context, *server.Session, lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
			return protocol.NullOf[lsp318.Hover](), nil
		}); err != nil {
			t.Fatalf("hover: %v", err)
		}

		without := decodeInitialize(t, initializeResult(t, srv, minimalInitialize))
		if without.Capabilities.Workspace != nil {
			t.Fatalf("compatible without client capability emitted workspace: %+v", without.Capabilities.Workspace)
		}
		withoutRaw := initializeResult(t, srv, minimalInitialize)
		if strings.Contains(string(withoutRaw), "textDocumentContent") {
			t.Fatalf("compatible output leaked gated field: %s", withoutRaw)
		}

		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, `{"processId":null,"rootUri":null,"capabilities":{}}`)
		if rpcErr := callError(t, h.client, "workspace/textDocumentContent", `{"uri":"file:///a.go"}`); rpcErr.Code != jsonrpc.MethodNotFound {
			t.Fatalf("gated method without capability code = %d, want MethodNotFound", rpcErr.Code)
		}

		withParams := `{"processId":null,"rootUri":null,"capabilities":{"workspace":{"textDocumentContent":{}}}}`
		with := decodeInitialize(t, initializeResult(t, srv, withParams))
		if with.Capabilities.Workspace == nil {
			t.Fatal("compatible with client capability omitted workspace")
		}
		content, ok := with.Capabilities.Workspace.TextDocumentContent.Value.(lsp318.TextDocumentContentOptions)
		if !ok || !slices.Equal(content.Schemes, []string{"file"}) {
			t.Fatalf("TextDocumentContent = %#v, want file schemes", with.Capabilities.Workspace.TextDocumentContent.Value)
		}

		withHarness := startHarness(t, srv)
		defer withHarness.close(t)
		initializeSession(t, withHarness, withParams)
		result := callOK(t, withHarness.client, "workspace/textDocumentContent", `{"uri":"file:///a.go"}`)
		if !strings.Contains(string(result), `"text:file:///a.go"`) {
			t.Fatalf("content result = %s, want handler output", result)
		}
	})

	t.Run("profile 318 emits 3.18 capabilities without client capability", func(t *testing.T) {
		srv := newTestServer(t, server.Options{Name: "p318", Profile: protocol.Profile318})
		if err := srv.HandleRequest(lsp318.WorkspaceTextDocumentContent, contentHandler, contentOptions); err != nil {
			t.Fatalf("register content: %v", err)
		}
		result := decodeInitialize(t, initializeResult(t, srv, minimalInitialize))
		if result.Capabilities.Workspace == nil {
			t.Fatal("Profile318 omitted workspace capability")
		}
		content, ok := result.Capabilities.Workspace.TextDocumentContent.Value.(lsp318.TextDocumentContentOptions)
		if !ok || !slices.Equal(content.Schemes, []string{"file"}) {
			t.Fatalf("TextDocumentContent = %#v, want file schemes", result.Capabilities.Workspace.TextDocumentContent.Value)
		}
	})
}

func TestProfileEncodingAppliesToHandlerResults(t *testing.T) {
	descriptor := protocol.NewRequest[protocol.NoParams, lsp318.ApplyWorkspaceEditParams](protocol.MethodMeta{
		Method:    "test/workspace-edit",
		Direction: protocol.ClientToServer,
	})
	handler := func(context.Context, *server.Session, protocol.NoParams) (lsp318.ApplyWorkspaceEditParams, error) {
		return lsp318.ApplyWorkspaceEditParams{
			Edit:     lsp318.WorkspaceEdit{},
			Metadata: &lsp318.WorkspaceEditMetadata{IsRefactoring: new(true)},
		}, nil
	}

	t.Run("profile 317 omits 3.18 metadata and strictly decodes", func(t *testing.T) {
		srv := newTestServer(t, server.Options{Name: "p317-result", Profile: protocol.Profile317})
		if err := srv.HandleRequest(descriptor, handler); err != nil {
			t.Fatalf("register: %v", err)
		}
		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, minimalInitialize)
		raw := callOK(t, h.client, "test/workspace-edit", "")
		if strings.Contains(string(raw), "metadata") {
			t.Fatalf("Profile317 result leaked metadata: %s", raw)
		}
		var decoded lsp317.ApplyWorkspaceEditParams
		if err := json.Unmarshal(raw, &decoded, json.RejectUnknownMembers(true)); err != nil {
			t.Fatalf("Profile317 result does not strictly decode into lsp317: %v\n%s", err, raw)
		}
	})

	t.Run("profile compatible gates metadata by client capability", func(t *testing.T) {
		srv := newTestServer(t, server.Options{Name: "compatible-result", Profile: protocol.ProfileCompatible})
		if err := srv.HandleRequest(descriptor, handler); err != nil {
			t.Fatalf("register: %v", err)
		}
		without := startHarness(t, srv)
		defer without.close(t)
		initializeSession(t, without, minimalInitialize)
		if raw := callOK(t, without.client, "test/workspace-edit", ""); strings.Contains(string(raw), "metadata") {
			t.Fatalf("compatible without capability leaked metadata: %s", raw)
		}
		with := startHarness(t, srv)
		defer with.close(t)
		initializeSession(t, with, `{"processId":null,"rootUri":null,"capabilities":{"workspace":{"workspaceEdit":{"metadataSupport":true}}}}`)
		if raw := callOK(t, with.client, "test/workspace-edit", ""); !strings.Contains(string(raw), `"metadata"`) {
			t.Fatalf("compatible with capability omitted metadata: %s", raw)
		}
	})

	t.Run("profile 318 emits metadata", func(t *testing.T) {
		srv := newTestServer(t, server.Options{Name: "p318-result", Profile: protocol.Profile318})
		if err := srv.HandleRequest(descriptor, handler); err != nil {
			t.Fatalf("register: %v", err)
		}
		h := startHarness(t, srv)
		defer h.close(t)
		initializeSession(t, h, minimalInitialize)
		if raw := callOK(t, h.client, "test/workspace-edit", ""); !strings.Contains(string(raw), `"metadata"`) {
			t.Fatalf("Profile318 omitted metadata: %s", raw)
		}
	})
}

func TestPositionEncodingNegotiationDefaultsAndOrdering(t *testing.T) {
	tests := []struct {
		name     string
		params   string
		encoding lsp318.PositionEncodingKind
	}{
		{name: "no encodings defaults utf16", params: minimalInitialize, encoding: lsp318.PositionEncodingKindUTF16},
		{name: "first supported wins", params: `{"processId":null,"rootUri":null,"capabilities":{"general":{"positionEncodings":["unknown","utf-8","utf-16"]}}}`, encoding: lsp318.PositionEncodingKindUTF8},
		{name: "utf32 after unknown", params: `{"processId":null,"rootUri":null,"capabilities":{"general":{"positionEncodings":["unknown","utf-32","utf-8"]}}}`, encoding: lsp318.PositionEncodingKindUTF32},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			srv := newTestServer(t, server.Options{Name: "encoding"})
			var got lsp318.PositionEncodingKind
			if err := srv.HandleRawRequest("test/encoding", func(_ context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
				got = session.Encoding()
				encoded, err := json.Marshal(string(session.Encoding()))
				return jsontext.Value(encoded), err
			}); err != nil {
				t.Fatalf("register encoding: %v", err)
			}
			h := startHarness(t, srv)
			defer h.close(t)
			result := decodeInitialize(t, initializeSession(t, h, test.params))
			if result.Capabilities.PositionEncoding == nil || *result.Capabilities.PositionEncoding != test.encoding {
				t.Fatalf("PositionEncoding = %v, want %s", result.Capabilities.PositionEncoding, test.encoding)
			}
			_ = callOK(t, h.client, "test/encoding", "")
			if got != test.encoding {
				t.Fatalf("session encoding = %s, want %s", got, test.encoding)
			}
		})
	}
}

func TestExecuteCommandRegistrationDispatchAndErrors(t *testing.T) {
	srv := newTestServer(t, server.Options{Name: "commands", Profile: protocol.Profile318})
	if err := srv.HandleCommand("test/add", func(_ context.Context, _ *server.Session, args []int) (int, error) {
		total := 0
		for _, value := range args {
			total += value
		}
		return total, nil
	}); err != nil {
		t.Fatalf("add command: %v", err)
	}
	if err := srv.HandleCommand("test/fail", func(context.Context, *server.Session, []string) (any, error) {
		return nil, errors.New("boom")
	}); err != nil {
		t.Fatalf("fail command: %v", err)
	}
	if err := srv.HandleCommand("test/rpc-error", func(context.Context, *server.Session, []protocol.NoParams) (any, error) {
		return nil, jsonrpc.NewError(jsonrpc.InvalidParams, "wrapped error", nil)
	}); err != nil {
		t.Fatalf("rpc error command: %v", err)
	}
	if err := srv.HandleCommand("test/panic", func(context.Context, *server.Session, []protocol.NoParams) (any, error) {
		panic("command secret")
	}); err != nil {
		t.Fatalf("panic command: %v", err)
	}
	if err := srv.HandleCommand("test/add", func(context.Context, *server.Session, []int) (int, error) {
		return 0, nil
	}); !errors.Is(err, server.ErrDuplicateCommand) {
		t.Fatalf("duplicate command = %v, want ErrDuplicateCommand", err)
	}
	if err := srv.HandleCommand(" test/bad", func(context.Context, *server.Session, []int) (int, error) {
		return 0, nil
	}); !errors.Is(err, server.ErrInvalidCommand) {
		t.Fatalf("invalid command = %v, want ErrInvalidCommand", err)
	}
	var nilCommandHandler server.CommandHandler[int, int]
	if err := srv.HandleCommand("test/nil", nilCommandHandler); !errors.Is(err, server.ErrNilHandler) {
		t.Fatalf("nil command handler = %v, want ErrNilHandler", err)
	}
	if err := srv.HandleRawRequest(lsp318.WorkspaceExecuteCommand.Method(), func(context.Context, *server.Session, jsontext.Value) (jsontext.Value, error) {
		return jsontext.Value("null"), nil
	}); !errors.Is(err, server.ErrDuplicateMethod) {
		t.Fatalf("raw executeCommand duplicate = %v, want ErrDuplicateMethod", err)
	}

	h := startHarness(t, srv)
	defer h.close(t)
	result := decodeInitialize(t, initializeSession(t, h, minimalInitialize))
	if result.Capabilities.ExecuteCommandProvider == nil {
		t.Fatal("ExecuteCommandProvider missing")
	}
	wantCommands := []string{"test/add", "test/fail", "test/panic", "test/rpc-error"}
	if !slices.Equal(result.Capabilities.ExecuteCommandProvider.Commands, wantCommands) {
		t.Fatalf("executeCommandProvider commands = %v, want %v", result.Capabilities.ExecuteCommandProvider.Commands, wantCommands)
	}

	if raw := callOK(t, h.client, "workspace/executeCommand", `{"command":"test/add","arguments":[2,3]}`); string(raw) != `5` {
		t.Fatalf("add result = %s, want 5", raw)
	}
	if rpcErr := callError(t, h.client, "workspace/executeCommand", `{"command":"test/missing","arguments":[]}`); rpcErr.Code != jsonrpc.RequestFailed {
		t.Fatalf("unknown command code = %d, want RequestFailed", rpcErr.Code)
	} else if !strings.Contains(rpcErr.Message, "test/missing") {
		t.Fatalf("unknown command message = %q, want command name", rpcErr.Message)
	}
	if rpcErr := callError(t, h.client, "workspace/executeCommand", `{"command":"test/fail","arguments":[]}`); rpcErr.Code != jsonrpc.RequestFailed || rpcErr.Message != "boom" {
		t.Fatalf("fail command error = %+v, want RequestFailed boom", rpcErr)
	}
	if rpcErr := callError(t, h.client, "workspace/executeCommand", `{"command":"test/rpc-error"}`); rpcErr.Code != jsonrpc.InvalidParams || rpcErr.Message != "wrapped error" {
		t.Fatalf("wrapped rpc error = %+v, want InvalidParams wrapped error", rpcErr)
	}
	if rpcErr := callError(t, h.client, "workspace/executeCommand", `{"command":"test/panic"}`); rpcErr.Code != jsonrpc.RequestFailed || strings.Contains(rpcErr.Message, "secret") {
		t.Fatalf("panic command error = %+v, want generic RequestFailed", rpcErr)
	}
	if rpcErr := callError(t, h.client, "workspace/executeCommand", `{"command":"test/add","arguments":["bad"]}`); rpcErr.Code != jsonrpc.InvalidParams {
		t.Fatalf("malformed command arguments code = %d, want InvalidParams", rpcErr.Code)
	}
	if err := srv.HandleCommand("test/late", func(context.Context, *server.Session, []int) (int, error) {
		return 0, nil
	}); !errors.Is(err, server.ErrServerStarted) {
		t.Fatalf("late command registration = %v, want ErrServerStarted", err)
	}
}
