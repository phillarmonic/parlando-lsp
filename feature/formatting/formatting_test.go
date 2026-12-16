package formatting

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

type formatFunc func(context.Context, *document.Snapshot, lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error)

func (f formatFunc) Format(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	return f(ctx, snapshot, params)
}

type formatOnly struct {
	format formatFunc
}

func (p *formatOnly) Format(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	return p.format(ctx, snapshot, params)
}

type rangeFormatFunc func(context.Context, *document.Snapshot, lsp318.DocumentRangeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error)

type rangeFormatProvider struct {
	format      *formatOnly
	formatRange rangeFormatFunc
}

func (p *rangeFormatProvider) Format(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	return p.format.Format(ctx, snapshot, params)
}

func (p *rangeFormatProvider) FormatRange(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentRangeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	return p.formatRange(ctx, snapshot, params)
}

type onTypeFormatFunc func(context.Context, *document.Snapshot, lsp318.DocumentOnTypeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error)

type allFormatProvider struct {
	format       *formatOnly
	formatRange  rangeFormatFunc
	formatOnType onTypeFormatFunc
}

func (p *allFormatProvider) Format(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	return p.format.Format(ctx, snapshot, params)
}

func (p *allFormatProvider) FormatRange(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentRangeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	return p.formatRange(ctx, snapshot, params)
}

func (p *allFormatProvider) FormatOnType(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentOnTypeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
	return p.formatOnType(ctx, snapshot, params)
}

func formattingParams(t *testing.T, uri string) jsontext.Value {
	t.Helper()
	return mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"options":      map[string]any{"tabSize": 2, "insertSpaces": true},
	})
}

func TestFormattingValidatesSnapshotEditsAndOverlaps(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	validEdits := []lsp318.TextEdit{{
		Range: lsp318.Range{
			Start: lsp318.Position{Line: 0, Character: 0},
			End:   lsp318.Position{Line: 0, Character: 4},
		},
		NewText: "tidy",
	}}
	calls := 0
	provider := &formatOnly{format: func(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
		calls++
		if snapshot.Text() != "tiny\n" {
			t.Fatalf("snapshot text = %q", snapshot.Text())
		}
		if params.Options.TabSize != 2 || !params.Options.InsertSpaces {
			t.Fatalf("formatting options = %+v", params.Options)
		}
		return protocol.Some(validEdits), nil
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
	if calls != 0 {
		t.Fatalf("formatting provider ran implicitly %d times", calls)
	}
	raw, failure := harness.client.request(lsp318.TextDocumentFormatting.Method(), formattingParams(t, uri))
	if failure != nil {
		t.Fatalf("formatting failed: %+v", failure)
	}
	var edits []lsp318.TextEdit
	if decodeErr := json.Unmarshal(raw, &edits); decodeErr != nil {
		t.Fatalf("decode edits: %v", decodeErr)
	}
	if len(edits) != 1 || edits[0] != validEdits[0] {
		t.Fatalf("edits = %+v, want %+v", edits, validEdits)
	}
	if calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}

	parsed, parseErr := document.ParseURI(uri)
	if parseErr != nil {
		t.Fatalf("ParseURI: %v", parseErr)
	}
	snapshot, err := document.NewSnapshot(parsed, 1, "tiny\n", lsp318.PositionEncodingKindUTF16)
	if err != nil {
		t.Fatalf("NewSnapshot: %v", err)
	}
	overlapping := []lsp318.TextEdit{
		{Range: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 3}}, NewText: "a"},
		{Range: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 2}, End: lsp318.Position{Line: 0, Character: 4}}, NewText: "b"},
	}
	if _, validateErr := validateEdits(snapshot, overlapping); !errors.Is(validateErr, ErrInvalidFormatting) ||
		!errors.Is(validateErr, ErrInvalidEdit) || !errors.Is(validateErr, document.ErrOverlappingEdits) {
		t.Fatalf("overlap validation error = %v, want ErrInvalidFormatting, ErrInvalidEdit and ErrOverlappingEdits", validateErr)
	}
	outOfRange := []lsp318.TextEdit{{
		Range: lsp318.Range{Start: lsp318.Position{Line: 9, Character: 0}, End: lsp318.Position{Line: 9, Character: 1}},
	}}
	if _, validateErr := validateEdits(snapshot, outOfRange); !errors.Is(validateErr, ErrInvalidEdit) || !errors.Is(validateErr, document.ErrInvalidRange) {
		t.Fatalf("range validation error = %v, want ErrInvalidEdit and ErrInvalidRange", validateErr)
	}

	invalidHarness := startHarness(t, func(srv *server.Server) {
		invalidProvider := &formatOnly{format: func(context.Context, *document.Snapshot, lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
			return protocol.Some(overlapping), nil
		}}
		invalidManager, managerErr := NewManager(invalidProvider, Options{})
		if managerErr != nil {
			t.Fatalf("NewManager invalid: %v", managerErr)
		}
		if registerErr := invalidManager.Register(srv); registerErr != nil {
			t.Fatalf("Register invalid: %v", registerErr)
		}
	})
	invalidHarness.initialize(nil)
	invalidHarness.didOpen(uri, 1, "tiny\n")
	if _, requestFailure := invalidHarness.client.request(lsp318.TextDocumentFormatting.Method(), formattingParams(t, uri)); requestFailure == nil ||
		requestFailure.Code != int(lsp318.ErrorCodesInternalError) {
		t.Fatalf("overlapping edits failure = %+v, want internal error", requestFailure)
	}
}

func TestFormattingNullAndEmptyResults(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	for _, test := range []struct {
		name   string
		want   string
		result protocol.Nullable[[]lsp318.TextEdit]
	}{
		{name: "null", result: protocol.NullOf[[]lsp318.TextEdit](), want: "null"},
		{name: "empty", result: protocol.Some([]lsp318.TextEdit{}), want: "[]"},
		{name: "nil slice", result: protocol.Some[[]lsp318.TextEdit](nil), want: "[]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := &formatOnly{format: func(context.Context, *document.Snapshot, lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
				return test.result, nil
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
			raw, failure := harness.client.request(lsp318.TextDocumentFormatting.Method(), formattingParams(t, uri))
			if failure != nil {
				t.Fatalf("formatting failed: %+v", failure)
			}
			if string(raw) != test.want {
				t.Fatalf("result = %s, want %s", raw, test.want)
			}
		})
	}
}

func TestFormattingCapabilitiesOptionalMethodsAndErrors(t *testing.T) {
	if _, err := NewManager(nil, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(nil) error = %v, want ErrInvalidProvider", err)
	}
	if _, err := NewManager(struct{}{}, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(non-provider) error = %v, want ErrInvalidProvider", err)
	}
	base := &formatOnly{format: func(context.Context, *document.Snapshot, lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
		return protocol.Some([]lsp318.TextEdit{}), nil
	}}
	if _, err := NewManager(base, Options{OnTypeFormatting: &lsp318.DocumentOnTypeFormattingOptions{FirstTriggerCharacter: "}"}}); !errors.Is(err, ErrInvalidOnTypeProvider) {
		t.Fatalf("NewManager on-type without provider error = %v, want ErrInvalidOnTypeProvider", err)
	}
	if _, err := NewManager(base, Options{OnTypeFormatting: &lsp318.DocumentOnTypeFormattingOptions{}}); !errors.Is(err, ErrInvalidOnTypeOptions) {
		t.Fatalf("NewManager empty trigger error = %v, want ErrInvalidOnTypeOptions", err)
	}

	const uri = "file:///workspace/main.tiny"
	workDone := true
	rangeWorkDone := false
	rangesSupport := true
	all := &allFormatProvider{
		format: &formatOnly{format: func(context.Context, *document.Snapshot, lsp318.DocumentFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
			return protocol.Some([]lsp318.TextEdit{}), nil
		}},
		formatRange: func(_ context.Context, _ *document.Snapshot, params lsp318.DocumentRangeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
			if params.Range.End.Line != 0 || params.Range.End.Character != 4 {
				t.Fatalf("range formatting params = %+v", params.Range)
			}
			return protocol.Some([]lsp318.TextEdit{{
				Range:   params.Range,
				NewText: "ok",
			}}), nil
		},
		formatOnType: func(_ context.Context, _ *document.Snapshot, params lsp318.DocumentOnTypeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
			if params.Ch != "}" {
				t.Fatalf("on-type ch = %q, want }", params.Ch)
			}
			return protocol.Some([]lsp318.TextEdit{}), nil
		},
	}
	manager, err := NewManager(all, Options{
		WorkDoneProgress:      &workDone,
		RangeWorkDoneProgress: &rangeWorkDone,
		RangesSupport:         &rangesSupport,
		OnTypeFormatting: &lsp318.DocumentOnTypeFormattingOptions{
			FirstTriggerCharacter: "}",
			MoreTriggerCharacter:  []string{";"},
		},
	})
	if err != nil {
		t.Fatalf("NewManager all: %v", err)
	}
	if duplicate := manager.Register(nil); !errors.Is(duplicate, ErrInvalidServer) {
		t.Fatalf("Register(nil) error = %v, want ErrInvalidServer", duplicate)
	}
	harness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register all: %v", registerErr)
		}
	})
	initialized := harness.initialize(nil)
	formattingOptions, ok := initialized.Capabilities.DocumentFormattingProvider.Value.(lsp318.DocumentFormattingOptions)
	if !ok || formattingOptions.WorkDoneProgress == nil || !*formattingOptions.WorkDoneProgress {
		t.Fatalf("documentFormattingProvider = %#v", initialized.Capabilities.DocumentFormattingProvider.Value)
	}
	rangeOptions, ok := initialized.Capabilities.DocumentRangeFormattingProvider.Value.(lsp318.DocumentRangeFormattingOptions)
	if !ok || rangeOptions.WorkDoneProgress == nil || *rangeOptions.WorkDoneProgress ||
		rangeOptions.RangesSupport == nil || !*rangeOptions.RangesSupport {
		t.Fatalf("documentRangeFormattingProvider = %#v", initialized.Capabilities.DocumentRangeFormattingProvider.Value)
	}
	onType := initialized.Capabilities.DocumentOnTypeFormattingProvider
	if onType == nil || onType.FirstTriggerCharacter != "}" || len(onType.MoreTriggerCharacter) != 1 || onType.MoreTriggerCharacter[0] != ";" {
		t.Fatalf("documentOnTypeFormattingProvider = %#v", onType)
	}
	harness.didOpen(uri, 1, "tiny\n")
	if raw, failure := harness.client.request(lsp318.TextDocumentRangeFormatting.Method(), mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"range":        map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 0, "character": 4}},
		"options":      map[string]any{"tabSize": 2, "insertSpaces": true},
	})); failure != nil || len(raw) == 0 {
		t.Fatalf("range formatting = %s, %+v", raw, failure)
	}
	if _, failure := harness.client.request(lsp318.TextDocumentOnTypeFormatting.Method(), mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": 0, "character": 4},
		"ch":           "}",
		"options":      map[string]any{"tabSize": 2, "insertSpaces": true},
	})); failure != nil {
		t.Fatalf("on-type formatting failed: %+v", failure)
	}

	rangeOnly := &rangeFormatProvider{
		format: &formatOnly{format: base.format},
		formatRange: func(context.Context, *document.Snapshot, lsp318.DocumentRangeFormattingParams) (protocol.Nullable[[]lsp318.TextEdit], error) {
			return protocol.Some([]lsp318.TextEdit{}), nil
		},
	}
	rangeManager, err := NewManager(rangeOnly, Options{})
	if err != nil {
		t.Fatalf("NewManager range: %v", err)
	}
	rangeHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := rangeManager.Register(srv); registerErr != nil {
			t.Fatalf("Register range: %v", registerErr)
		}
	})
	rangeInitialized := rangeHarness.initialize(nil)
	if rangeInitialized.Capabilities.DocumentFormattingProvider.Value != true {
		t.Fatalf("bare formatting capability = %#v, want true", rangeInitialized.Capabilities.DocumentFormattingProvider.Value)
	}
	if rangeInitialized.Capabilities.DocumentRangeFormattingProvider.Value != true {
		t.Fatalf("bare range formatting capability = %#v, want true", rangeInitialized.Capabilities.DocumentRangeFormattingProvider.Value)
	}
	if rangeInitialized.Capabilities.DocumentOnTypeFormattingProvider != nil {
		t.Fatalf("unconfigured on-type capability = %#v, want nil", rangeInitialized.Capabilities.DocumentOnTypeFormattingProvider)
	}
	rangeHarness.didOpen(uri, 1, "tiny\n")
	if _, failure := rangeHarness.client.request(lsp318.TextDocumentOnTypeFormatting.Method(), mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": 0, "character": 4},
		"ch":           "}",
		"options":      map[string]any{"tabSize": 2, "insertSpaces": true},
	})); failure == nil || failure.Code != int(lsp318.ErrorCodesMethodNotFound) {
		t.Fatalf("unregistered on-type failure = %+v, want method not found", failure)
	}
	dupServer := newTestServer(t)
	if firstErr := rangeManager.Register(dupServer); firstErr != nil {
		t.Fatalf("Register first: %v", firstErr)
	}
	duplicateErr := rangeManager.Register(dupServer)
	registrationErr, isRegistrationErr := errors.AsType[*RegistrationError](duplicateErr)
	if !isRegistrationErr || registrationErr.Feature != Feature || registrationErr.Method != lsp318.TextDocumentFormatting.Method() ||
		!errors.Is(duplicateErr, server.ErrDuplicateMethod) {
		t.Fatalf("duplicate Register error = %#v, want RegistrationError for formatting wrapping duplicate", duplicateErr)
	}
}
