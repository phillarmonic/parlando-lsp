package diagnostics

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

func TestPublisherStaleVersionClearingAndPassThrough(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	parsed, err := document.ParseURI(uri)
	if err != nil {
		t.Fatalf("ParseURI: %v", err)
	}
	oldSnapshot, err := document.NewSnapshot(parsed, 1, "bad\n", lsp318.PositionEncodingKindUTF16)
	if err != nil {
		t.Fatalf("NewSnapshot: %v", err)
	}
	severityWarning := lsp318.DiagnosticSeverityWarning
	severityError := lsp318.DiagnosticSeverityError
	source := "tiny"
	data, err := protocol.ParseRawValue([]byte(`{"quickfix":true}`))
	if err != nil {
		t.Fatalf("ParseRawValue: %v", err)
	}
	diagnostics := []lsp318.Diagnostic{
		{
			Range:    lsp318.Range{Start: lsp318.Position{Line: 0, Character: 4}, End: lsp318.Position{Line: 0, Character: 5}},
			Severity: &severityWarning,
			Message:  lsp318.NewDiagnosticMessageFromString("later"),
		},
		{
			Range:    lsp318.Range{Start: lsp318.Position{Line: 0, Character: 1}, End: lsp318.Position{Line: 0, Character: 2}},
			Severity: &severityError,
			Code:     lsp318.NewDiagnosticCodeFromString("E1"),
			CodeDescription: &lsp318.CodeDescription{
				Href: "https://example.test/E1",
			},
			Source:  &source,
			Message: lsp318.NewDiagnosticMessageFromString("first"),
			Tags:    []lsp318.DiagnosticTag{lsp318.DiagnosticTagDeprecated},
			RelatedInformation: []lsp318.DiagnosticRelatedInformation{
				{
					Location: lsp318.Location{
						URI:   uri,
						Range: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 1}, End: lsp318.Position{Line: 0, Character: 2}},
					},
					Message: "see declaration",
				},
			},
			Data: data,
		},
		{
			Range:    lsp318.Range{Start: lsp318.Position{Line: 0, Character: 1}, End: lsp318.Position{Line: 0, Character: 2}},
			Severity: &severityError,
			Message:  lsp318.NewDiagnosticMessageFromString("alpha"),
		},
	}
	outcomes := make(chan error, 4)
	h := startHarness(t, func(srv *server.Server) {
		if err := srv.HandleRawRequest("test/publish-old", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			publisher, publishErr := NewPublisher(session)
			if publishErr == nil {
				publishErr = publisher.Publish(ctx, oldSnapshot, diagnostics)
			}
			outcomes <- publishErr
			return jsontext.Value("null"), nil
		}); err != nil {
			t.Fatalf("register test/publish-old: %v", err)
		}
		if err := srv.HandleRawRequest("test/publish-current", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			publisher, publishErr := NewPublisher(session)
			if publishErr == nil {
				snapshot, ok := session.Snapshot(uri)
				if !ok {
					publishErr = errors.New("current snapshot missing")
				} else {
					publishErr = publisher.Publish(ctx, snapshot, diagnostics)
				}
			}
			outcomes <- publishErr
			return jsontext.Value("null"), nil
		}); err != nil {
			t.Fatalf("register test/publish-current: %v", err)
		}
		if err := srv.HandleRawRequest("test/clear-current", func(ctx context.Context, session *server.Session, _ jsontext.Value) (jsontext.Value, error) {
			publisher, publishErr := NewPublisher(session)
			if publishErr == nil {
				snapshot, ok := session.Snapshot(uri)
				if !ok {
					publishErr = errors.New("current snapshot missing")
				} else {
					publishErr = publisher.Clear(ctx, snapshot)
				}
			}
			outcomes <- publishErr
			return jsontext.Value("null"), nil
		}); err != nil {
			t.Fatalf("register test/clear-current: %v", err)
		}
	})
	h.initialize(nil)
	h.didOpen(uri, 1, "bad\n")
	h.didChangeFull(uri, 2, "good!\n")

	if _, failure := h.client.request("test/publish-old", jsontext.Value(`{}`)); failure != nil {
		t.Fatalf("publish-old request failed: %+v", failure)
	}
	if publishErr := <-outcomes; !errors.Is(publishErr, ErrStaleVersion) {
		t.Fatalf("publish old snapshot error = %v, want ErrStaleVersion", publishErr)
	}
	if len(h.client.notifications) != 0 {
		t.Fatalf("stale publish sent %d notifications, want 0", len(h.client.notifications))
	}

	if _, failure := h.client.request("test/publish-current", jsontext.Value(`{}`)); failure != nil {
		t.Fatalf("publish-current request failed: %+v", failure)
	}
	if publishErr := <-outcomes; publishErr != nil {
		t.Fatalf("publish current snapshot: %v", publishErr)
	}
	if len(h.client.notifications) != 1 {
		t.Fatalf("publish sent %d notifications, want 1", len(h.client.notifications))
	}
	published := h.client.notifications[0]
	if published.Method != lsp318.TextDocumentPublishDiagnostics.Method() {
		t.Fatalf("notification method = %q", published.Method)
	}
	var params lsp318.PublishDiagnosticsParams
	if err := json.Unmarshal(published.Params, &params); err != nil {
		t.Fatalf("decode publish params: %v", err)
	}
	if params.URI != uri {
		t.Fatalf("published URI = %q, want %q", params.URI, uri)
	}
	if params.Version == nil || *params.Version != 2 {
		t.Fatalf("published version = %v, want 2", params.Version)
	}
	if len(params.Diagnostics) != 3 {
		t.Fatalf("published %d diagnostics, want 3", len(params.Diagnostics))
	}
	if got := diagnosticMessageText(params.Diagnostics[0].Message); got != "alpha" {
		t.Fatalf("diagnostic[0] = %q, want alpha", got)
	}
	if got := diagnosticMessageText(params.Diagnostics[1].Message); got != "first" {
		t.Fatalf("diagnostic[1] = %q, want first", got)
	}
	if got := diagnosticMessageText(params.Diagnostics[2].Message); got != "later" {
		t.Fatalf("diagnostic[2] = %q, want later", got)
	}
	rich := params.Diagnostics[1]
	if len(rich.Tags) != 1 || rich.Tags[0] != lsp318.DiagnosticTagDeprecated {
		t.Fatalf("tags = %v, want deprecated tag preserved", rich.Tags)
	}
	if len(rich.RelatedInformation) != 1 || rich.RelatedInformation[0].Message != "see declaration" {
		t.Fatalf("relatedInformation = %+v, want preserved", rich.RelatedInformation)
	}
	if rich.CodeDescription == nil || rich.CodeDescription.Href != "https://example.test/E1" {
		t.Fatalf("codeDescription = %+v, want preserved", rich.CodeDescription)
	}
	if rich.Code.Value != "E1" {
		t.Fatalf("code = %+v, want E1", rich.Code)
	}
	if rich.Source == nil || *rich.Source != "tiny" {
		t.Fatalf("source = %v, want tiny", rich.Source)
	}
	if string(rich.Data.Bytes()) != `{"quickfix":true}` {
		t.Fatalf("data = %s, want preserved", rich.Data.Bytes())
	}

	if _, failure := h.client.request("test/clear-current", jsontext.Value(`{}`)); failure != nil {
		t.Fatalf("clear-current request failed: %+v", failure)
	}
	if publishErr := <-outcomes; publishErr != nil {
		t.Fatalf("clear current snapshot: %v", publishErr)
	}
	if len(h.client.notifications) != 2 {
		t.Fatalf("clear sent %d notifications total, want 2", len(h.client.notifications))
	}
	cleared := h.client.notifications[1]
	if !strings.Contains(string(cleared.Params), `"diagnostics":[]`) {
		t.Fatalf("clear notification params = %s, want empty array", cleared.Params)
	}
	var clearParams lsp318.PublishDiagnosticsParams
	if err := json.Unmarshal(cleared.Params, &clearParams); err != nil {
		t.Fatalf("decode clear params: %v", err)
	}
	if clearParams.Diagnostics == nil || len(clearParams.Diagnostics) != 0 {
		t.Fatalf("clear diagnostics = %#v, want non-nil empty slice", clearParams.Diagnostics)
	}
	if clearParams.Version == nil || *clearParams.Version != 2 {
		t.Fatalf("clear version = %v, want 2", clearParams.Version)
	}
}

func TestNewPublisherRejectsNilSession(t *testing.T) {
	if _, err := NewPublisher(nil); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("NewPublisher(nil) error = %v, want ErrInvalidSession", err)
	}
}
