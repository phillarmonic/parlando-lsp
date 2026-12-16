package diagnostics

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

type providerFunc func(ctx context.Context, snapshot *document.Snapshot) ([]lsp318.Diagnostic, error)

func (f providerFunc) Diagnostics(ctx context.Context, snapshot *document.Snapshot) ([]lsp318.Diagnostic, error) {
	return f(ctx, snapshot)
}

func TestPullDocumentReportsUnchangedOnlyForMatchingResultID(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	severityError := lsp318.DiagnosticSeverityError
	provider := providerFunc(func(_ context.Context, snapshot *document.Snapshot) ([]lsp318.Diagnostic, error) {
		if strings.HasPrefix(snapshot.Text(), "bad") {
			return []lsp318.Diagnostic{
				{
					Range:    lsp318.Range{Start: lsp318.Position{Line: 0, Character: 2}, End: lsp318.Position{Line: 0, Character: 3}},
					Severity: &severityError,
					Message:  lsp318.NewDiagnosticMessageFromString("second"),
				},
				{
					Range:    lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 1}},
					Severity: &severityError,
					Message:  lsp318.NewDiagnosticMessageFromString("first"),
				},
			}, nil
		}
		return []lsp318.Diagnostic{}, nil
	})
	identifier := "tiny"
	workDone := true
	manager, err := NewManager(provider, Options{
		InterFileDependencies: true,
		WorkspaceDiagnostics:  true,
		Identifier:            &identifier,
		WorkDoneProgress:      &workDone,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h := startHarness(t, func(srv *server.Server) {
		if err := manager.Register(srv); err != nil {
			t.Fatalf("Register: %v", err)
		}
	})
	initialized := h.initialize(jsontext.Value(`{"textDocument":{"diagnostic":{}}}`))
	options, ok := initialized.Capabilities.DiagnosticProvider.Value.(lsp318.DiagnosticOptions)
	if !ok {
		t.Fatalf("diagnosticProvider capability = %#v, want DiagnosticOptions", initialized.Capabilities.DiagnosticProvider)
	}
	if !options.InterFileDependencies || !options.WorkspaceDiagnostics {
		t.Fatalf("diagnostic options = %+v, want inter-file and workspace true", options)
	}
	if options.Identifier == nil || *options.Identifier != "tiny" {
		t.Fatalf("diagnostic identifier = %v, want tiny", options.Identifier)
	}
	if options.WorkDoneProgress == nil || !*options.WorkDoneProgress {
		t.Fatalf("workDoneProgress = %v, want true", options.WorkDoneProgress)
	}
	h.didOpen(uri, 1, "bad\n")

	fullReport := func(previous string) (lsp318.RelatedFullDocumentDiagnosticReport, jsontext.Value) {
		t.Helper()
		params := map[string]any{"textDocument": map[string]any{"uri": uri}}
		if previous != "" {
			params["previousResultId"] = previous
		}
		result, failure := h.client.request(lsp318.TextDocumentDiagnostic.Method(), mustJSON(t, params))
		if failure != nil {
			t.Fatalf("textDocument/diagnostic failed: %+v", failure)
		}
		var report lsp318.DocumentDiagnosticReport
		if err := json.Unmarshal(result, &report); err != nil {
			t.Fatalf("decode diagnostic report: %v", err)
		}
		value, fullOK := report.Value.(lsp318.RelatedFullDocumentDiagnosticReport)
		if !fullOK {
			t.Fatalf("report value = %#v, want RelatedFullDocumentDiagnosticReport", report.Value)
		}
		return value, result
	}
	unchangedReport := func(previous string) lsp318.RelatedUnchangedDocumentDiagnosticReport {
		t.Helper()
		params := map[string]any{
			"textDocument":     map[string]any{"uri": uri},
			"previousResultId": previous,
		}
		result, failure := h.client.request(lsp318.TextDocumentDiagnostic.Method(), mustJSON(t, params))
		if failure != nil {
			t.Fatalf("textDocument/diagnostic unchanged failed: %+v", failure)
		}
		var report lsp318.DocumentDiagnosticReport
		if err := json.Unmarshal(result, &report); err != nil {
			t.Fatalf("decode unchanged report: %v", err)
		}
		value, unchangedOK := report.Value.(lsp318.RelatedUnchangedDocumentDiagnosticReport)
		if !unchangedOK {
			t.Fatalf("report value = %#v, want RelatedUnchangedDocumentDiagnosticReport", report.Value)
		}
		return value
	}

	first, _ := fullReport("")
	if first.Kind != string(lsp318.DocumentDiagnosticReportKindFull) {
		t.Fatalf("first kind = %q, want full", first.Kind)
	}
	if first.ResultID == nil || *first.ResultID == "" {
		t.Fatal("first report has no resultId")
	}
	if len(first.Items) != 2 {
		t.Fatalf("first report items = %d, want 2", len(first.Items))
	}
	if got := diagnosticMessageText(first.Items[0].Message); got != "first" {
		t.Fatalf("items[0] message = %q, want first", got)
	}
	if got := diagnosticMessageText(first.Items[1].Message); got != "second" {
		t.Fatalf("items[1] message = %q, want second", got)
	}
	resultID := *first.ResultID

	if wrong, _ := fullReport("not-" + resultID); wrong.ResultID == nil || *wrong.ResultID != resultID {
		t.Fatalf("wrong previousResultId returned resultId %v, want full recompute %q", wrong.ResultID, resultID)
	}
	unchanged := unchangedReport(resultID)
	if unchanged.Kind != string(lsp318.DocumentDiagnosticReportKindUnchanged) || unchanged.ResultID != resultID {
		t.Fatalf("unchanged report = %+v, want kind unchanged and resultId %q", unchanged, resultID)
	}

	h.didChangeFull(uri, 2, "bad\nextra\n")
	changed, _ := fullReport(resultID)
	if changed.ResultID == nil || *changed.ResultID == resultID {
		t.Fatalf("changed document resultId = %v, want new resultId", changed.ResultID)
	}
	changedID := *changed.ResultID
	if after := unchangedReport(changedID); after.ResultID != changedID {
		t.Fatalf("unchanged after change resultId = %q, want %q", after.ResultID, changedID)
	}

	workspaceResult, failure := h.client.request(lsp318.WorkspaceDiagnostic.Method(), mustJSON(t, map[string]any{"previousResultIds": []any{}}))
	if failure != nil {
		t.Fatalf("workspace/diagnostic failed: %+v", failure)
	}
	var workspaceReport lsp318.WorkspaceDiagnosticReport
	if err := json.Unmarshal(workspaceResult, &workspaceReport); err != nil {
		t.Fatalf("decode workspace report: %v", err)
	}
	if len(workspaceReport.Items) != 1 {
		t.Fatalf("workspace report items = %d, want 1", len(workspaceReport.Items))
	}
	workspaceFull, ok := workspaceReport.Items[0].Value.(lsp318.WorkspaceFullDocumentDiagnosticReport)
	if !ok {
		t.Fatalf("workspace item = %#v, want full report", workspaceReport.Items[0].Value)
	}
	if workspaceVersion, versionOK := workspaceFull.Version.Get(); workspaceFull.URI != uri || !versionOK || workspaceVersion != 2 || len(workspaceFull.Items) != 2 {
		t.Fatalf("workspace full report = %+v, want uri/version 2/two items", workspaceFull)
	}
	if workspaceFull.ResultID == nil || *workspaceFull.ResultID != changedID {
		t.Fatalf("workspace resultId = %v, want %q", workspaceFull.ResultID, changedID)
	}

	previous := []lsp318.PreviousResultId{{URI: uri, Value: changedID}}
	workspaceUnchangedResult, failure := h.client.request(lsp318.WorkspaceDiagnostic.Method(), mustJSON(t, map[string]any{"previousResultIds": previous}))
	if failure != nil {
		t.Fatalf("workspace/diagnostic unchanged failed: %+v", failure)
	}
	var workspaceUnchanged lsp318.WorkspaceDiagnosticReport
	if err := json.Unmarshal(workspaceUnchangedResult, &workspaceUnchanged); err != nil {
		t.Fatalf("decode workspace unchanged report: %v", err)
	}
	if len(workspaceUnchanged.Items) != 1 {
		t.Fatalf("workspace unchanged items = %d, want 1", len(workspaceUnchanged.Items))
	}
	unchangedItem, ok := workspaceUnchanged.Items[0].Value.(lsp318.WorkspaceUnchangedDocumentDiagnosticReport)
	if !ok {
		t.Fatalf("workspace unchanged item = %#v", workspaceUnchanged.Items[0].Value)
	}
	if unchangedVersion, versionOK := unchangedItem.Version.Get(); unchangedItem.ResultID != changedID || !versionOK || unchangedVersion != 2 {
		t.Fatalf("workspace unchanged item = %+v, want resultId %q at version 2", unchangedItem, changedID)
	}
}

func TestRefreshIsGatedByClientCapability(t *testing.T) {
	provider := providerFunc(func(_ context.Context, _ *document.Snapshot) ([]lsp318.Diagnostic, error) {
		return nil, nil
	})
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	t.Run("unsupported", func(t *testing.T) {
		outcomes := make(chan error, 1)
		h := startHarness(t, func(srv *server.Server) {
			if err := manager.Register(srv); err != nil {
				t.Fatalf("Register: %v", err)
			}
			if err := srv.HandleRawRequest("test/refresh", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
				outcomes <- manager.Refresh(ctx, session)
				return jsontext.Value("null"), nil
			}); err != nil {
				t.Fatalf("register test/refresh: %v", err)
			}
		})
		h.initialize(nil)
		if _, failure := h.client.request("test/refresh", jsontext.Value(`{}`)); failure != nil {
			t.Fatalf("refresh request failed: %+v", failure)
		}
		if refreshErr := <-outcomes; !errors.Is(refreshErr, ErrRefreshUnsupported) {
			t.Fatalf("Refresh without capability error = %v, want ErrRefreshUnsupported", refreshErr)
		}
		if len(h.client.serverCalls) != 0 {
			t.Fatalf("server made %d client calls without refresh capability, want 0", len(h.client.serverCalls))
		}
	})

	t.Run("supported", func(t *testing.T) {
		outcomes := make(chan error, 1)
		h := startHarness(t, func(srv *server.Server) {
			if err := manager.Register(srv); err != nil {
				t.Fatalf("Register: %v", err)
			}
			if err := srv.HandleRawRequest("test/refresh", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
				outcomes <- manager.Refresh(ctx, session)
				return jsontext.Value("null"), nil
			}); err != nil {
				t.Fatalf("register test/refresh: %v", err)
			}
		})
		h.initialize(jsontext.Value(`{"workspace":{"diagnostics":{"refreshSupport":true}}}`))
		h.client.onServerCall = func(method string, _ jsontext.Value) (jsontext.Value, error) {
			if method != lsp318.WorkspaceDiagnosticRefresh.Method() {
				t.Fatalf("unexpected server call %q", method)
			}
			return jsontext.Value("null"), nil
		}
		if _, failure := h.client.request("test/refresh", jsontext.Value(`{}`)); failure != nil {
			t.Fatalf("refresh request failed: %+v", failure)
		}
		if refreshErr := <-outcomes; refreshErr != nil {
			t.Fatalf("Refresh with capability error = %v", refreshErr)
		}
		if len(h.client.serverCalls) != 1 || h.client.serverCalls[0].Method != lsp318.WorkspaceDiagnosticRefresh.Method() {
			t.Fatalf("server calls = %+v, want one workspace/diagnostic/refresh", h.client.serverCalls)
		}
	})
}

func TestRegistrationCapabilityOptionsAndDuplicateError(t *testing.T) {
	provider := providerFunc(func(_ context.Context, _ *document.Snapshot) ([]lsp318.Diagnostic, error) {
		return nil, nil
	})
	if _, err := NewManager(nil, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(nil) error = %v, want ErrInvalidProvider", err)
	}
	identifier := "tiny"
	manager, err := NewManager(provider, Options{Identifier: &identifier})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	options := manager.DiagnosticOptions()
	if options.WorkspaceDiagnostics || options.InterFileDependencies {
		t.Fatalf("options = %+v, want workspace and inter-file false", options)
	}
	if options.Identifier == nil || *options.Identifier != "tiny" {
		t.Fatalf("identifier = %v, want tiny", options.Identifier)
	}
	srv, err := server.New(server.Options{Name: "diagnostics-test"})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	if err := manager.Register(srv); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	duplicate := manager.Register(srv)
	var registrationErr *RegistrationError
	if !errors.As(duplicate, &registrationErr) {
		t.Fatalf("duplicate Register error = %T %v, want *RegistrationError", duplicate, duplicate)
	}
	if registrationErr.Feature != Feature || registrationErr.Method != lsp318.TextDocumentDiagnostic.Method() {
		t.Fatalf("registration error = %+v, want feature diagnostics and method %s", registrationErr, lsp318.TextDocumentDiagnostic.Method())
	}
	if !errors.Is(duplicate, server.ErrDuplicateMethod) {
		t.Fatalf("duplicate Register error = %v, want server.ErrDuplicateMethod", duplicate)
	}

	workspaceDisabled := startHarness(t, func(srv *server.Server) {
		if err := manager.Register(srv); err != nil {
			t.Fatalf("Register: %v", err)
		}
	})
	initialized := workspaceDisabled.initialize(nil)
	disabledOptions, ok := initialized.Capabilities.DiagnosticProvider.Value.(lsp318.DiagnosticOptions)
	if !ok {
		t.Fatalf("diagnosticProvider capability = %#v", initialized.Capabilities.DiagnosticProvider)
	}
	if disabledOptions.WorkspaceDiagnostics {
		t.Fatalf("workspaceDiagnostics = true, want false without workspace option")
	}
	if _, failure := workspaceDisabled.client.request(lsp318.WorkspaceDiagnostic.Method(), mustJSON(t, map[string]any{"previousResultIds": []any{}})); failure == nil || failure.Code != -32601 {
		t.Fatalf("workspace/diagnostic failure = %+v, want method not found (-32601)", failure)
	}
}

func TestPullProviderInvalidRangeBecomesServerError(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	provider := providerFunc(func(_ context.Context, _ *document.Snapshot) ([]lsp318.Diagnostic, error) {
		return []lsp318.Diagnostic{
			{
				Range:   lsp318.Range{Start: lsp318.Position{Line: 99, Character: 0}, End: lsp318.Position{Line: 99, Character: 1}},
				Message: lsp318.NewDiagnosticMessageFromString("out of range"),
			},
		}, nil
	})
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h := startHarness(t, func(srv *server.Server) {
		if err := manager.Register(srv); err != nil {
			t.Fatalf("Register: %v", err)
		}
	})
	h.initialize(nil)
	h.didOpen(uri, 1, "text\n")
	_, failure := h.client.request(lsp318.TextDocumentDiagnostic.Method(), mustJSON(t, map[string]any{"textDocument": map[string]any{"uri": uri}}))
	if failure == nil {
		t.Fatal("textDocument/diagnostic succeeded with out-of-range provider diagnostic, want server error")
	}
	if failure.Code != -32603 {
		t.Fatalf("failure code = %d, want InternalError -32603", failure.Code)
	}
}

func TestPrepareDiagnosticsValidationAndPreserveOrder(t *testing.T) {
	uri, err := document.ParseURI("file:///workspace/main.tiny")
	if err != nil {
		t.Fatalf("ParseURI: %v", err)
	}
	snapshot, err := document.NewSnapshot(uri, 1, "abc\ndef\n", lsp318.PositionEncodingKindUTF16)
	if err != nil {
		t.Fatalf("NewSnapshot: %v", err)
	}
	severityHint := lsp318.DiagnosticSeverityHint
	severityError := lsp318.DiagnosticSeverityError
	input := []lsp318.Diagnostic{
		{
			Range:    lsp318.Range{Start: lsp318.Position{Line: 1, Character: 0}, End: lsp318.Position{Line: 1, Character: 1}},
			Severity: &severityHint,
			Message:  lsp318.NewDiagnosticMessageFromString("second line"),
		},
		{
			Range:    lsp318.Range{Start: lsp318.Position{Line: 0, Character: 1}, End: lsp318.Position{Line: 0, Character: 2}},
			Severity: &severityError,
			Message:  lsp318.NewDiagnosticMessageFromString("first line"),
		},
	}
	ordered, err := prepareDiagnostics(snapshot, nil, input, false)
	if err != nil {
		t.Fatalf("prepareDiagnostics: %v", err)
	}
	if diagnosticMessageText(ordered[0].Message) != "first line" {
		t.Fatalf("ordered[0] = %q, want first line", diagnosticMessageText(ordered[0].Message))
	}
	if diagnosticMessageText(input[0].Message) != "second line" {
		t.Fatal("prepareDiagnostics mutated its input slice")
	}
	preserved, err := prepareDiagnostics(snapshot, nil, input, true)
	if err != nil {
		t.Fatalf("prepareDiagnostics preserve: %v", err)
	}
	if diagnosticMessageText(preserved[0].Message) != "second line" {
		t.Fatalf("preserved[0] = %q, want provider order", diagnosticMessageText(preserved[0].Message))
	}

	invalid := []lsp318.Diagnostic{
		{
			Range:   lsp318.Range{Start: lsp318.Position{Line: 5, Character: 0}, End: lsp318.Position{Line: 5, Character: 1}},
			Message: lsp318.NewDiagnosticMessageFromString("outside"),
		},
	}
	_, err = prepareDiagnostics(snapshot, nil, invalid, false)
	if !errors.Is(err, ErrInvalidDiagnostic) {
		t.Fatalf("invalid range error = %v, want ErrInvalidDiagnostic", err)
	}
	if _, diagnosticErr := errors.AsType[*DiagnosticError](err); !diagnosticErr {
		t.Fatal("invalid range error does not unwrap to *DiagnosticError")
	}

	invalidRelated := []lsp318.Diagnostic{
		{
			Range:   lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 1}},
			Message: lsp318.NewDiagnosticMessageFromString("related"),
			RelatedInformation: []lsp318.DiagnosticRelatedInformation{
				{Location: lsp318.Location{URI: "not a uri"}, Message: "bad link"},
			},
		},
	}
	if _, err := prepareDiagnostics(snapshot, nil, invalidRelated, false); !errors.Is(err, ErrInvalidDiagnostic) {
		t.Fatalf("invalid related URI error = %v, want ErrInvalidDiagnostic", err)
	}
}
