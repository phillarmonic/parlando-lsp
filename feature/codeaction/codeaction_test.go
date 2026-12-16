package codeaction

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"testing"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

type codeActionsFunc func(context.Context, *document.Snapshot, lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error)

func (f codeActionsFunc) CodeActions(ctx context.Context, snapshot *document.Snapshot, params lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
	return f(ctx, snapshot, params)
}

type actionOnly struct {
	actions codeActionsFunc
}

func (p *actionOnly) CodeActions(ctx context.Context, snapshot *document.Snapshot, params lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
	return p.actions(ctx, snapshot, params)
}

type resolveFunc func(context.Context, lsp318.CodeAction) (lsp318.CodeAction, error)

type resolvingProvider struct {
	actions codeActionsFunc
	resolve resolveFunc
}

func (p *resolvingProvider) CodeActions(ctx context.Context, snapshot *document.Snapshot, params lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
	return p.actions(ctx, snapshot, params)
}

func (p *resolvingProvider) Resolve(ctx context.Context, action lsp318.CodeAction) (lsp318.CodeAction, error) {
	return p.resolve(ctx, action)
}

func codeActionParams(t *testing.T, uri string) jsontext.Value {
	t.Helper()
	return mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"range": map[string]any{
			"start": map[string]any{"line": 0, "character": 0},
			"end":   map[string]any{"line": 0, "character": 4},
		},
		"context": map[string]any{"diagnostics": []any{}},
	})
}

func testRawValue(t *testing.T, text string) lsp318.LSPAny {
	t.Helper()
	value, err := protocol.ParseRawValue([]byte(text))
	if err != nil {
		t.Fatalf("ParseRawValue(%q): %v", text, err)
	}
	return value
}

func actionEdit(uri string) *lsp318.WorkspaceEdit {
	return &lsp318.WorkspaceEdit{Changes: map[string][]lsp318.TextEdit{
		uri: {{
			Range:   lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}},
			NewText: "tidy",
		}},
	}}
}

func TestCodeActionsEmptyListAndCapabilityFieldGating(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	emptyManager, err := NewManager(&actionOnly{actions: func(context.Context, *document.Snapshot, lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
		return nil, nil
	}}, Options{})
	if err != nil {
		t.Fatalf("NewManager empty: %v", err)
	}
	emptyHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := emptyManager.Register(srv); registerErr != nil {
			t.Fatalf("Register empty: %v", registerErr)
		}
	})
	emptyInitialized := emptyHarness.initialize(nil)
	if emptyInitialized.Capabilities.CodeActionProvider.Value != true {
		t.Fatalf("bare codeActionProvider = %#v, want true", emptyInitialized.Capabilities.CodeActionProvider.Value)
	}
	emptyHarness.didOpen(uri, 1, "tiny\n")
	raw, failure := emptyHarness.client.request(lsp318.TextDocumentCodeAction.Method(), codeActionParams(t, uri))
	if failure != nil {
		t.Fatalf("empty code action failed: %+v", failure)
	}
	if string(raw) != "[]" {
		t.Fatalf("empty code action result = %s, want []", raw)
	}

	data := testRawValue(t, `{"fix":"x"}`)
	action := lsp318.CodeAction{
		Title:       "Tidy",
		Kind:        new(lsp318.CodeActionKindQuickFix),
		IsPreferred: new(true),
		Disabled:    &lsp318.CodeActionDisabled{Reason: "read only"},
		Tags:        []lsp318.CodeActionTag{lsp318.CodeActionTagLLMGenerated},
		Data:        data,
		Edit:        actionEdit(uri),
	}
	provider := &actionOnly{actions: func(context.Context, *document.Snapshot, lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
		return []lsp318.TextDocumentCodeActionResult{
			lsp318.NewTextDocumentCodeActionResultFromCodeAction(action),
		}, nil
	}}
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	fullHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register full: %v", registerErr)
		}
	})
	fullHarness.initialize(jsontext.Value(`{"textDocument":{"codeAction":{"disabledSupport":true,"isPreferredSupport":true,"dataSupport":true,"tagSupport":{"valueSet":[1]}}}}`))
	fullHarness.didOpen(uri, 1, "tiny\n")
	raw, failure = fullHarness.client.request(lsp318.TextDocumentCodeAction.Method(), codeActionParams(t, uri))
	if failure != nil {
		t.Fatalf("full code action failed: %+v", failure)
	}
	fullActions := decodeActions(t, raw)
	if len(fullActions) != 1 {
		t.Fatalf("full actions = %+v, want one", fullActions)
	}
	first := fullActions[0]
	for _, field := range []string{"disabled", "tags", "isPreferred", "data", "edit"} {
		if _, present := first[field]; !present {
			t.Fatalf("full action missing %s: %s", field, raw)
		}
	}

	bareHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register bare: %v", registerErr)
		}
	})
	bareHarness.initialize(nil)
	bareHarness.didOpen(uri, 1, "tiny\n")
	raw, failure = bareHarness.client.request(lsp318.TextDocumentCodeAction.Method(), codeActionParams(t, uri))
	if failure != nil {
		t.Fatalf("bare code action failed: %+v", failure)
	}
	bareActions := decodeActions(t, raw)
	if len(bareActions) != 1 {
		t.Fatalf("bare actions = %+v, want one", bareActions)
	}
	first = bareActions[0]
	for _, field := range []string{"disabled", "tags", "isPreferred", "data"} {
		if _, present := first[field]; present {
			t.Fatalf("bare action should omit unsupported %s: %s", field, raw)
		}
	}
	if _, present := first["edit"]; !present {
		t.Fatalf("bare action missing edit: %s", raw)
	}
}

func decodeActions(t *testing.T, raw jsontext.Value) []map[string]jsontext.Value {
	t.Helper()
	var actions []map[string]jsontext.Value
	if err := json.Unmarshal(raw, &actions); err != nil {
		t.Fatalf("decode actions %s: %v", raw, err)
	}
	return actions
}

func TestCodeActionWorkspaceEditValidation(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	provider := &actionOnly{actions: func(context.Context, *document.Snapshot, lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
		return []lsp318.TextDocumentCodeActionResult{
			lsp318.NewTextDocumentCodeActionResultFromCodeAction(lsp318.CodeAction{
				Title: "Broken",
				Edit: &lsp318.WorkspaceEdit{
					Changes: map[string][]lsp318.TextEdit{
						"not a uri": {{
							Range:   lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}},
							NewText: "x",
						}},
					},
				},
			}),
		}, nil
	}}
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	harness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	harness.initialize(nil)
	harness.didOpen(uri, 1, "tiny\n")
	if _, failure := harness.client.request(lsp318.TextDocumentCodeAction.Method(), codeActionParams(t, uri)); failure == nil ||
		failure.Code != int(lsp318.ErrorCodesInternalError) {
		t.Fatalf("invalid workspace edit failure = %+v, want internal error", failure)
	}

	overlapProvider := &actionOnly{actions: func(context.Context, *document.Snapshot, lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
		return []lsp318.TextDocumentCodeActionResult{
			lsp318.NewTextDocumentCodeActionResultFromCodeAction(lsp318.CodeAction{
				Title: "Overlaps",
				Edit: &lsp318.WorkspaceEdit{
					Changes: map[string][]lsp318.TextEdit{
						uri: {
							{Range: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 3}}, NewText: "a"},
							{Range: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 2}, End: lsp318.Position{Line: 0, Character: 4}}, NewText: "b"},
						},
					},
				},
			}),
		}, nil
	}}
	overlapManager, err := NewManager(overlapProvider, Options{})
	if err != nil {
		t.Fatalf("NewManager overlap: %v", err)
	}
	overlapHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := overlapManager.Register(srv); registerErr != nil {
			t.Fatalf("Register overlap: %v", registerErr)
		}
	})
	overlapHarness.initialize(nil)
	overlapHarness.didOpen(uri, 1, "tiny\n")
	if _, failure := overlapHarness.client.request(lsp318.TextDocumentCodeAction.Method(), codeActionParams(t, uri)); failure == nil ||
		failure.Code != int(lsp318.ErrorCodesInternalError) {
		t.Fatalf("overlapping workspace edit failure = %+v, want internal error", failure)
	}
}

func TestCodeActionCommandRoutesToExecuteCommand(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	executed := make([]string, 0, 1)
	provider := &actionOnly{actions: func(context.Context, *document.Snapshot, lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
		return []lsp318.TextDocumentCodeActionResult{
			lsp318.NewTextDocumentCodeActionResultFromCommand(lsp318.Command{
				Title:     "Fix tiny",
				Command:   "tiny/fix",
				Arguments: []lsp318.LSPAny{testRawValue(t, `"main"`)},
			}),
		}, nil
	}}
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	harness := startHarness(t, func(srv *server.Server) {
		if commandErr := srv.HandleCommand("tiny/fix", func(_ context.Context, _ *server.Session, arguments []string) (string, error) {
			executed = append(executed, arguments...)
			return "fixed", nil
		}); commandErr != nil {
			t.Fatalf("HandleCommand: %v", commandErr)
		}
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	initialized := harness.initialize(nil)
	if initialized.Capabilities.ExecuteCommandProvider == nil || len(initialized.Capabilities.ExecuteCommandProvider.Commands) != 1 ||
		initialized.Capabilities.ExecuteCommandProvider.Commands[0] != "tiny/fix" {
		t.Fatalf("executeCommandProvider = %#v", initialized.Capabilities.ExecuteCommandProvider)
	}
	harness.didOpen(uri, 1, "tiny\n")
	raw, failure := harness.client.request(lsp318.TextDocumentCodeAction.Method(), codeActionParams(t, uri))
	if failure != nil {
		t.Fatalf("command code action failed: %+v", failure)
	}
	actions := decodeActions(t, raw)
	if len(actions) != 1 || string(actions[0]["command"]) != `"tiny/fix"` || string(actions[0]["title"]) != `"Fix tiny"` {
		t.Fatalf("command action = %s", raw)
	}
	result, failure := harness.client.request(lsp318.WorkspaceExecuteCommand.Method(), mustJSON(t, map[string]any{
		"command":   "tiny/fix",
		"arguments": []any{"main"},
	}))
	if failure != nil || string(result) != `"fixed"` {
		t.Fatalf("executeCommand = %s, %+v, want fixed", result, failure)
	}
	if len(executed) != 1 || executed[0] != "main" {
		t.Fatalf("executed arguments = %v, want [main]", executed)
	}
}

func TestCodeActionOptionsResolveAndRegistrationErrors(t *testing.T) {
	if _, err := NewManager(nil, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(nil) error = %v, want ErrInvalidProvider", err)
	}
	emptyActions := func(context.Context, *document.Snapshot, lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
		return nil, nil
	}
	if _, err := NewManager(&actionOnly{actions: emptyActions}, Options{ResolveProvider: true}); !errors.Is(err, ErrInvalidResolver) {
		t.Fatalf("NewManager resolve without resolver error = %v, want ErrInvalidResolver", err)
	}

	const uri = "file:///workspace/main.tiny"
	resolving := &resolvingProvider{
		actions: func(context.Context, *document.Snapshot, lsp318.CodeActionParams) ([]lsp318.TextDocumentCodeActionResult, error) {
			return []lsp318.TextDocumentCodeActionResult{
				lsp318.NewTextDocumentCodeActionResultFromCodeAction(lsp318.CodeAction{
					Title: "Fix",
					Data:  testRawValue(t, `{"id":"fix"}`),
				}),
			}, nil
		},
		resolve: func(_ context.Context, action lsp318.CodeAction) (lsp318.CodeAction, error) {
			action.Edit = actionEdit(uri)
			action.IsPreferred = new(true)
			return action, nil
		},
	}
	workDone := true
	declaredKinds := []lsp318.CodeActionKind{lsp318.CodeActionKindQuickFix, lsp318.CodeActionKindRefactor}
	documentation := []lsp318.CodeActionKindDocumentation{{
		Kind:    lsp318.CodeActionKindQuickFix,
		Command: lsp318.Command{Title: "Quick fixes", Command: "tiny/docs"},
	}}
	manager, err := NewManager(resolving, Options{
		WorkDoneProgress: &workDone,
		CodeActionKinds:  declaredKinds,
		Documentation:    documentation,
		ResolveProvider:  true,
	})
	if err != nil {
		t.Fatalf("NewManager resolving: %v", err)
	}
	if registerErr := manager.Register(nil); !errors.Is(registerErr, ErrInvalidServer) {
		t.Fatalf("Register(nil) error = %v, want ErrInvalidServer", registerErr)
	}
	options := manager.CodeActionOptions()
	if options.ResolveProvider == nil || !*options.ResolveProvider || len(options.CodeActionKinds) != 2 ||
		len(options.Documentation) != 1 || options.WorkDoneProgress == nil || !*options.WorkDoneProgress {
		t.Fatalf("CodeActionOptions() = %+v", options)
	}
	options.CodeActionKinds[0] = lsp318.CodeActionKindSource
	if manager.CodeActionOptions().CodeActionKinds[0] != lsp318.CodeActionKindQuickFix {
		t.Fatal("mutating CodeActionOptions copy mutated manager")
	}
	harness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register resolving: %v", registerErr)
		}
	})
	initialized := harness.initialize(jsontext.Value(`{"textDocument":{"codeAction":{"dataSupport":true,"isPreferredSupport":true,"documentationSupport":true}}}`))
	capability, ok := initialized.Capabilities.CodeActionProvider.Value.(lsp318.CodeActionOptions)
	if !ok || capability.ResolveProvider == nil || !*capability.ResolveProvider || len(capability.CodeActionKinds) != 2 {
		t.Fatalf("codeActionProvider = %#v", initialized.Capabilities.CodeActionProvider.Value)
	}
	if len(capability.Documentation) != 1 || capability.Documentation[0].Command.Command != "tiny/docs" {
		t.Fatalf("codeActionProvider documentation = %+v", capability.Documentation)
	}
	harness.didOpen(uri, 1, "tiny\n")
	raw, failure := harness.client.request(lsp318.TextDocumentCodeAction.Method(), codeActionParams(t, uri))
	if failure != nil {
		t.Fatalf("codeAction failed: %+v", failure)
	}
	actions := decodeActions(t, raw)
	if len(actions) != 1 {
		t.Fatalf("actions = %s", raw)
	}
	if _, present := actions[0]["data"]; !present {
		t.Fatalf("action data missing: %s", raw)
	}
	resolvedRaw, failure := harness.client.request(lsp318.CodeActionResolve.Method(), jsontext.Value(`{"title":"Fix","data":{"id":"fix"}}`))
	if failure != nil {
		t.Fatalf("codeAction/resolve failed: %+v", failure)
	}
	var resolved map[string]jsontext.Value
	if decodeErr := json.Unmarshal(resolvedRaw, &resolved); decodeErr != nil {
		t.Fatalf("decode resolved action: %v", decodeErr)
	}
	if _, present := resolved["edit"]; !present {
		t.Fatalf("resolved action missing edit: %s", resolvedRaw)
	}
	if _, present := resolved["isPreferred"]; !present {
		t.Fatalf("resolved action missing supported isPreferred: %s", resolvedRaw)
	}

	plain := &resolvingProvider{
		actions: emptyActions,
		resolve: resolving.resolve,
	}
	plainManager, err := NewManager(plain, Options{})
	if err != nil {
		t.Fatalf("NewManager plain: %v", err)
	}
	plainHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := plainManager.Register(srv); registerErr != nil {
			t.Fatalf("Register plain: %v", registerErr)
		}
	})
	plainInitialized := plainHarness.initialize(nil)
	if plainInitialized.Capabilities.CodeActionProvider.Value != true {
		t.Fatalf("plain codeActionProvider = %#v, want true without resolveProvider", plainInitialized.Capabilities.CodeActionProvider.Value)
	}
	plainHarness.didOpen(uri, 1, "tiny\n")
	if _, resolveFailure := plainHarness.client.request(lsp318.CodeActionResolve.Method(), jsontext.Value(`{"title":"Fix"}`)); resolveFailure == nil ||
		resolveFailure.Code != int(lsp318.ErrorCodesMethodNotFound) {
		t.Fatalf("unregistered resolve failure = %+v, want method not found", resolveFailure)
	}
	dupServer := newTestServer(t)
	if firstErr := manager.Register(dupServer); firstErr != nil {
		t.Fatalf("Register first: %v", firstErr)
	}
	duplicateErr := manager.Register(dupServer)
	registrationErr, isRegistrationErr := errors.AsType[*RegistrationError](duplicateErr)
	if !isRegistrationErr || registrationErr.Feature != Feature || registrationErr.Method != lsp318.TextDocumentCodeAction.Method() ||
		!errors.Is(duplicateErr, server.ErrDuplicateMethod) {
		t.Fatalf("duplicate Register error = %#v, want RegistrationError for codeAction wrapping duplicate", duplicateErr)
	}
}
