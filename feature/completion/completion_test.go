package completion

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

type rpcFailure struct {
	Message string `json:"message"`
	Code    int    `json:"code"`
}

type testClient struct {
	conn   net.Conn
	t      *testing.T
	reader *bufio.Reader
	nextID int
	mu     sync.Mutex
}

func (c *testClient) writeFrame(body []byte) {
	c.t.Helper()
	frame := fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
	if _, err := io.WriteString(c.conn, frame); err != nil {
		c.t.Fatalf("write frame: %v", err)
	}
}

func (c *testClient) notify(method string, params jsontext.Value) {
	c.t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
	if err != nil {
		c.t.Fatalf("marshal notification: %v", err)
	}
	c.writeFrame(body)
}

func (c *testClient) request(method string, params jsontext.Value) (jsontext.Value, *rpcFailure) {
	c.t.Helper()
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		c.t.Fatalf("marshal request: %v", err)
	}
	c.writeFrame(body)
	for {
		message, readErr := c.readMessage()
		if readErr != nil {
			c.t.Fatalf("read message for %s: %v", method, readErr)
		}
		if _, hasMethod := message["method"]; hasMethod {
			if idRaw, hasID := message["id"]; hasID {
				c.writeServerResult(idRaw, jsontext.Value("null"))
			}
			continue
		}
		idRaw, hasID := message["id"]
		if !hasID || decodeJSONInt(c.t, idRaw) != id {
			c.t.Fatalf("unexpected response %s", idRaw)
		}
		if errRaw, hasError := message["error"]; hasError {
			failure := &rpcFailure{}
			if err := json.Unmarshal(errRaw, failure); err != nil {
				c.t.Fatalf("decode rpc error: %v", err)
			}
			return nil, failure
		}
		return message["result"], nil
	}
}

func (c *testClient) writeServerResult(id jsontext.Value, result jsontext.Value) {
	c.t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
	if err != nil {
		c.t.Fatalf("marshal server response: %v", err)
	}
	c.writeFrame(body)
}

func (c *testClient) readMessage() (map[string]jsontext.Value, error) {
	contentLength := -1
	for {
		line, err := c.reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			break
		}
		if name, value, ok := strings.Cut(trimmed, ":"); ok && strings.EqualFold(strings.TrimSpace(name), "content-length") {
			length, parseErr := strconv.Atoi(strings.TrimSpace(value))
			if parseErr != nil {
				return nil, parseErr
			}
			contentLength = length
		}
	}
	if contentLength < 0 {
		return nil, errors.New("missing Content-Length header")
	}
	buffer := make([]byte, contentLength)
	if _, err := io.ReadFull(c.reader, buffer); err != nil {
		return nil, err
	}
	var message map[string]jsontext.Value
	if err := json.Unmarshal(buffer, &message); err != nil {
		return nil, err
	}
	return message, nil
}

func decodeJSONInt(t *testing.T, raw jsontext.Value) int {
	t.Helper()
	var value int
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("decode int %s: %v", raw, err)
	}
	return value
}

func mustJSON(t *testing.T, value any) jsontext.Value {
	t.Helper()
	encoded, err := json.Marshal(value, json.Deterministic(true))
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	return jsontext.Value(bytes.TrimSpace(encoded))
}

type testHarness struct {
	srv    *server.Server
	client *testClient
}

func startHarness(t *testing.T, configure func(*server.Server)) *testHarness {
	t.Helper()
	srv := newTestServer(t)
	if configure != nil {
		configure(srv)
	}
	serverConn, clientConn := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = srv.Serve(ctx, serverConn)
		close(done)
	}()
	client := &testClient{
		t:      t,
		conn:   clientConn,
		reader: bufio.NewReader(clientConn),
	}
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("server did not stop after test cleanup")
		}
	})
	return &testHarness{srv: srv, client: client}
}

func newTestServer(t *testing.T) *server.Server {
	t.Helper()
	srv, err := server.New(server.Options{Name: "completion-test"})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	return srv
}

func (h *testHarness) initialize(capabilities jsontext.Value) lsp318.InitializeResult {
	h.client.t.Helper()
	if len(capabilities) == 0 {
		capabilities = jsontext.Value("{}")
	}
	params := jsontext.Value(fmt.Sprintf(`{"processId":null,"rootUri":null,"capabilities":%s}`, capabilities))
	result, failure := h.client.request("initialize", params)
	if failure != nil {
		h.client.t.Fatalf("initialize failed: %+v", failure)
	}
	var initialized lsp318.InitializeResult
	if err := json.Unmarshal(result, &initialized); err != nil {
		h.client.t.Fatalf("decode initialize result: %v", err)
	}
	h.client.notify("initialized", jsontext.Value(`{}`))
	return initialized
}

func (h *testHarness) didOpen(uri string, version int32, text string) {
	h.client.t.Helper()
	params := mustJSON(h.client.t, map[string]any{
		"textDocument": map[string]any{
			"uri":        uri,
			"languageId": "txt",
			"version":    version,
			"text":       text,
		},
	})
	h.client.notify("textDocument/didOpen", params)
}

func (h *testHarness) complete(uri string, line, character uint32) (jsontext.Value, *rpcFailure) {
	h.client.t.Helper()
	params := mustJSON(h.client.t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": line, "character": character},
	})
	return h.client.request(lsp318.TextDocumentCompletion.Method(), params)
}

type providerFunc func(context.Context, *document.Snapshot, lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error)

func (f providerFunc) Complete(ctx context.Context, snapshot *document.Snapshot, params lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
	return f(ctx, snapshot, params)
}

type resolverFunc func(context.Context, lsp318.CompletionItem) (lsp318.CompletionItem, error)

type resolvingProvider struct {
	complete providerFunc
	resolve  resolverFunc
}

func (p resolvingProvider) Complete(ctx context.Context, snapshot *document.Snapshot, params lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
	return p.complete(ctx, snapshot, params)
}

func (p resolvingProvider) Resolve(ctx context.Context, item lsp318.CompletionItem) (lsp318.CompletionItem, error) {
	return p.resolve(ctx, item)
}

func TestCompletionCapabilitiesAndResolveRegistration(t *testing.T) {
	if _, err := NewManager(nil, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(nil) error = %v, want ErrInvalidProvider", err)
	}
	plain := providerFunc(func(context.Context, *document.Snapshot, lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
		return lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem(nil), nil
	})
	if _, err := NewManager(plain, Options{ResolveProvider: true}); !errors.Is(err, ErrInvalidResolver) {
		t.Fatalf("NewManager(plain resolve) error = %v, want ErrInvalidResolver", err)
	}

	var resolvedInput lsp318.CompletionItem
	provider := resolvingProvider{
		complete: func(ctx context.Context, snapshot *document.Snapshot, params lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
			if err := ctx.Err(); err != nil {
				return lsp318.TextDocumentCompletionResult{}, err
			}
			if snapshot.Text() != "foo.bar\n" || params.Position.Character != 4 {
				t.Fatalf("provider snapshot/position = %q %+v, want foo.bar line char 4", snapshot.Text(), params.Position)
			}
			return lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{
				{Label: "bar"},
			}), nil
		},
		resolve: func(ctx context.Context, item lsp318.CompletionItem) (lsp318.CompletionItem, error) {
			if err := ctx.Err(); err != nil {
				return lsp318.CompletionItem{}, err
			}
			resolvedInput = item
			item.Detail = new("resolved detail")
			item.InsertTextFormat = new(lsp318.InsertTextFormatPlainText)
			return item, nil
		},
	}
	workDone := true
	manager, err := NewManager(provider, Options{
		TriggerCharacters:   []string{"."},
		AllCommitCharacters: []string{" ", "."},
		ResolveProvider:     true,
		WorkDoneProgress:    &workDone,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	options := manager.CompletionOptions()
	if !slicesEqual(options.TriggerCharacters, []string{"."}) ||
		!slicesEqual(options.AllCommitCharacters, []string{" ", "."}) ||
		options.ResolveProvider == nil || !*options.ResolveProvider ||
		options.WorkDoneProgress == nil || !*options.WorkDoneProgress {
		t.Fatalf("CompletionOptions = %+v, want configured trigger, commit, resolve and workDoneProgress", options)
	}

	setupServer := newTestServer(t)
	if registerErr := manager.Register(setupServer); registerErr != nil {
		t.Fatalf("Register: %v", registerErr)
	}
	duplicate := manager.Register(setupServer)
	registrationErr, isRegistrationErr := errors.AsType[*RegistrationError](duplicate)
	if !isRegistrationErr {
		t.Fatalf("duplicate Register error = %T %v, want *RegistrationError", duplicate, duplicate)
	}
	if registrationErr.Feature != Feature || registrationErr.Method != lsp318.TextDocumentCompletion.Method() {
		t.Fatalf("registration error = %+v, want feature completion and method %s", registrationErr, lsp318.TextDocumentCompletion.Method())
	}
	if !errors.Is(duplicate, server.ErrDuplicateMethod) {
		t.Fatalf("duplicate Register error = %v, want server.ErrDuplicateMethod", duplicate)
	}

	const uri = "file:///workspace/main.tiny"
	h := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	initialized := h.initialize(jsontext.Value(`{
		"textDocument": {
			"completion": {
				"completionItem": {"resolveSupport": {"properties": ["detail"]}},
				"completionList": {"itemDefaults": ["editRange"]}
			}
		}
	}`))
	completionCapability := initialized.Capabilities.CompletionProvider
	if completionCapability == nil {
		t.Fatal("completionProvider missing after registration")
	}
	if !slicesEqual(completionCapability.TriggerCharacters, []string{"."}) ||
		!slicesEqual(completionCapability.AllCommitCharacters, []string{" ", "."}) ||
		completionCapability.ResolveProvider == nil || !*completionCapability.ResolveProvider ||
		completionCapability.WorkDoneProgress == nil || !*completionCapability.WorkDoneProgress {
		t.Fatalf("completionProvider = %+v, want configured options", completionCapability)
	}
	h.didOpen(uri, 1, "foo.bar\n")

	rawResult, failure := h.complete(uri, 0, 4)
	if failure != nil {
		t.Fatalf("completion failed: %+v", failure)
	}
	var completionResult lsp318.TextDocumentCompletionResult
	if decodeErr := json.Unmarshal(rawResult, &completionResult); decodeErr != nil {
		t.Fatalf("decode completion result: %v", decodeErr)
	}
	items, ok := completionResult.Value.([]lsp318.CompletionItem)
	if !ok || len(items) != 1 || items[0].Label != "bar" {
		t.Fatalf("completion result = %#v, want list of bar", completionResult.Value)
	}

	resolvedRaw, failure := h.client.request(lsp318.CompletionItemResolve.Method(), jsontext.Value(`{"label":"bar","data":{"symbol":7}}`))
	if failure != nil {
		t.Fatalf("resolve failed: %+v", failure)
	}
	if resolvedInput.Label != "bar" || string(resolvedInput.Data.Bytes()) != `{"symbol":7}` {
		t.Fatalf("resolve input = %+v, want item data preserved", resolvedInput)
	}
	var resolved lsp318.CompletionItem
	if decodeErr := json.Unmarshal(resolvedRaw, &resolved); decodeErr != nil {
		t.Fatalf("decode resolved item: %v", decodeErr)
	}
	if resolved.Detail == nil || *resolved.Detail != "resolved detail" {
		t.Fatalf("resolved detail = %v, want resolved detail", resolved.Detail)
	}

	unconfiguredProvider := resolvingProvider{
		complete: providerFunc(func(context.Context, *document.Snapshot, lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
			return lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{Label: "bare"}}), nil
		}),
		resolve: func(_ context.Context, item lsp318.CompletionItem) (lsp318.CompletionItem, error) {
			return item, nil
		},
	}
	bareManager, err := NewManager(unconfiguredProvider, Options{})
	if err != nil {
		t.Fatalf("NewManager bare: %v", err)
	}
	bareOptions := bareManager.CompletionOptions()
	if len(bareOptions.TriggerCharacters) != 0 || len(bareOptions.AllCommitCharacters) != 0 ||
		bareOptions.ResolveProvider != nil || bareOptions.WorkDoneProgress != nil {
		t.Fatalf("bare CompletionOptions = %+v, want unset optional fields", bareOptions)
	}
	bareHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := bareManager.Register(srv); registerErr != nil {
			t.Fatalf("bare Register: %v", registerErr)
		}
	})
	bareInitialized := bareHarness.initialize(jsontext.Value(`{
		"textDocument": {
			"completion": {
				"completionItem": {"resolveSupport": {"properties": ["documentation"]}}
			}
		}
	}`))
	bareCapability := bareInitialized.Capabilities.CompletionProvider
	if bareCapability == nil {
		t.Fatal("bare completionProvider missing")
	}
	if len(bareCapability.TriggerCharacters) != 0 || len(bareCapability.AllCommitCharacters) != 0 ||
		bareCapability.ResolveProvider != nil || bareCapability.WorkDoneProgress != nil {
		t.Fatalf("bare completionProvider = %+v, want unset optional fields", bareCapability)
	}
	bareHarness.didOpen(uri, 1, "foo.bar\n")
	if _, failure := bareHarness.client.request(lsp318.CompletionItemResolve.Method(), jsontext.Value(`{"label":"bar"}`)); failure == nil || failure.Code != -32601 {
		t.Fatalf("resolve without registration failure = %+v, want method not found (-32601)", failure)
	}
}

func TestCompletionItemDefaultsOnlyWhenConfiguredAndSupported(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	rawData, err := protocol.ParseRawValue([]byte(`{"source":"tiny"}`))
	if err != nil {
		t.Fatalf("ParseRawValue: %v", err)
	}
	format := lsp318.InsertTextFormatPlainText
	mode := lsp318.InsertTextModeAsIs
	defaults := &lsp318.CompletionItemDefaults{
		CommitCharacters: []string{"."},
		EditRange: lsp318.NewCompletionItemDefaultsEditRangeFromRange(lsp318.Range{
			Start: lsp318.Position{Line: 0, Character: 0},
			End:   lsp318.Position{Line: 0, Character: 3},
		}),
		InsertTextFormat: &format,
		InsertTextMode:   &mode,
		Data:             rawData,
	}
	provider := providerFunc(func(context.Context, *document.Snapshot, lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
		return lsp318.NewTextDocumentCompletionResultFromCompletionList(lsp318.CompletionList{
			IsIncomplete: true,
			Items:        []lsp318.CompletionItem{{Label: "alpha"}},
		}), nil
	})
	manager, err := NewManager(provider, Options{ItemDefaults: defaults})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	storedDefaults := manager.ItemDefaults()
	if storedDefaults == nil || storedDefaults.EditRange.IsZero() || storedDefaults.InsertTextFormat == nil {
		t.Fatalf("ItemDefaults = %+v, want configured defaults", storedDefaults)
	}
	// Mutating the caller's defaults must not change the manager's copy.
	defaults.CommitCharacters[0] = "!"
	if cloned := manager.ItemDefaults(); cloned == nil || cloned.CommitCharacters[0] != "." {
		t.Fatalf("manager ItemDefaults = %+v, want cloned commit characters", cloned)
	}

	supported := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	supported.initialize(jsontext.Value(`{
		"textDocument": {"completion": {"completionList": {"itemDefaults": ["editRange", "insertTextFormat"]}}}
	}`))
	supported.didOpen(uri, 1, "abc\n")
	rawResult, failure := supported.complete(uri, 0, 2)
	if failure != nil {
		t.Fatalf("completion failed: %+v", failure)
	}
	var completionResult lsp318.TextDocumentCompletionResult
	if decodeErr := json.Unmarshal(rawResult, &completionResult); decodeErr != nil {
		t.Fatalf("decode completion result: %v", decodeErr)
	}
	list, ok := completionResult.Value.(lsp318.CompletionList)
	if !ok {
		t.Fatalf("completion result = %T, want CompletionList", completionResult.Value)
	}
	if !list.IsIncomplete || len(list.Items) != 1 || list.Items[0].Label != "alpha" {
		t.Fatalf("completion list = %+v, want incomplete list with alpha", list)
	}
	if list.ItemDefaults == nil {
		t.Fatal("itemDefaults missing when configured and supported")
	}
	if list.ItemDefaults.CommitCharacters != nil || list.ItemDefaults.InsertTextMode != nil || !list.ItemDefaults.Data.IsZero() {
		t.Fatalf("itemDefaults = %+v, want only client-supported editRange and insertTextFormat", list.ItemDefaults)
	}
	editRange, ok := list.ItemDefaults.EditRange.Value.(lsp318.Range)
	if !ok || editRange != defaults.EditRange.Value.(lsp318.Range) {
		t.Fatalf("itemDefaults.editRange = %#v, want configured range", list.ItemDefaults.EditRange.Value)
	}
	if list.ItemDefaults.InsertTextFormat == nil || *list.ItemDefaults.InsertTextFormat != lsp318.InsertTextFormatPlainText {
		t.Fatalf("itemDefaults.insertTextFormat = %v, want plaintext", list.ItemDefaults.InsertTextFormat)
	}
	if list.Items[0].InsertTextFormat != nil {
		t.Fatalf("item insertTextFormat = %v, want nil instead of fabricated value", list.Items[0].InsertTextFormat)
	}

	unsupported := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	unsupported.initialize(jsontext.Value(`{}`))
	unsupported.didOpen(uri, 1, "abc\n")
	rawResult, failure = unsupported.complete(uri, 0, 2)
	if failure != nil {
		t.Fatalf("completion without itemDefaults capability failed: %+v", failure)
	}
	completionResult = lsp318.TextDocumentCompletionResult{}
	if decodeErr := json.Unmarshal(rawResult, &completionResult); decodeErr != nil {
		t.Fatalf("decode completion result: %v", decodeErr)
	}
	list, ok = completionResult.Value.(lsp318.CompletionList)
	if !ok {
		t.Fatalf("completion result = %T, want CompletionList", completionResult.Value)
	}
	if list.ItemDefaults != nil {
		t.Fatalf("itemDefaults = %+v, want nil when client does not advertise support", list.ItemDefaults)
	}

	// Provider-supplied defaults are kept only when the client supports them,
	// even when the manager declares no defaults.
	providerDefaults := providerFunc(func(context.Context, *document.Snapshot, lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
		return lsp318.NewTextDocumentCompletionResultFromCompletionList(lsp318.CompletionList{
			ItemDefaults: &lsp318.CompletionItemDefaults{
				CommitCharacters: []string{"."},
			},
			Items: []lsp318.CompletionItem{{Label: "beta"}},
		}), nil
	})
	providerManager, err := NewManager(providerDefaults, Options{})
	if err != nil {
		t.Fatalf("NewManager provider defaults: %v", err)
	}
	providerHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := providerManager.Register(srv); registerErr != nil {
			t.Fatalf("Register provider defaults: %v", registerErr)
		}
	})
	providerHarness.initialize(jsontext.Value(`{
		"textDocument": {"completion": {"completionList": {"itemDefaults": ["commitCharacters"]}}}
	}`))
	providerHarness.didOpen(uri, 1, "abc\n")
	rawResult, failure = providerHarness.complete(uri, 0, 1)
	if failure != nil {
		t.Fatalf("completion with provider defaults failed: %+v", failure)
	}
	completionResult = lsp318.TextDocumentCompletionResult{}
	if err := json.Unmarshal(rawResult, &completionResult); err != nil {
		t.Fatalf("decode completion result: %v", err)
	}
	list, ok = completionResult.Value.(lsp318.CompletionList)
	if !ok || list.ItemDefaults == nil || !slicesEqual(list.ItemDefaults.CommitCharacters, []string{"."}) {
		t.Fatalf("provider defaults result = %#v, want commitCharacters default", completionResult.Value)
	}
}

func TestCompletionResultsListArrayAndValidation(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	parsedURI, err := document.ParseURI(uri)
	if err != nil {
		t.Fatalf("ParseURI: %v", err)
	}
	snapshot, err := document.NewSnapshot(parsedURI, 1, "abc\ndef\n", lsp318.PositionEncodingKindUTF16)
	if err != nil {
		t.Fatalf("NewSnapshot: %v", err)
	}
	position := lsp318.Position{Line: 0, Character: 2}
	provider := providerFunc(func(context.Context, *document.Snapshot, lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
		return lsp318.TextDocumentCompletionResult{}, nil
	})
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	validEdit := lsp318.Range{
		Start: lsp318.Position{Line: 0, Character: 0},
		End:   lsp318.Position{Line: 0, Character: 3},
	}
	arrayResult := lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
		Label:    "abc",
		TextEdit: lsp318.NewCompletionItemTextEditFromTextEdit(lsp318.TextEdit{Range: validEdit, NewText: "abc"}),
	}})
	shaped, err := manager.prepareResult(snapshot, lsp318.ClientCapabilities{}, position, arrayResult)
	if err != nil {
		t.Fatalf("prepare valid array result: %v", err)
	}
	items, ok := shaped.Value.([]lsp318.CompletionItem)
	if !ok || len(items) != 1 || items[0].InsertTextFormat != nil {
		t.Fatalf("shaped array result = %#v, want one item without fabricated insertTextFormat", shaped.Value)
	}
	encoded, err := json.Marshal(shaped)
	if err != nil {
		t.Fatalf("marshal shaped array result: %v", err)
	}
	if bytes.Contains(encoded, []byte("insertTextFormat")) {
		t.Fatalf("encoded result %s contains fabricated insertTextFormat", encoded)
	}

	listResult := lsp318.NewTextDocumentCompletionResultFromCompletionList(lsp318.CompletionList{
		IsIncomplete: true,
		Items:        []lsp318.CompletionItem{{Label: "abc"}},
	})
	shapedList, err := manager.prepareResult(snapshot, lsp318.ClientCapabilities{}, position, listResult)
	if err != nil {
		t.Fatalf("prepare valid list result: %v", err)
	}
	list, ok := shapedList.Value.(lsp318.CompletionList)
	if !ok || !list.IsIncomplete || len(list.Items) != 1 || list.ItemDefaults != nil {
		t.Fatalf("shaped list result = %#v, want incomplete CompletionList", shapedList.Value)
	}

	invalidFormat := lsp318.InsertTextFormat(0)
	invalidKind := lsp318.CompletionItemKind(999)
	invalidTag := lsp318.CompletionItemTag(999)
	invalidMode := lsp318.InsertTextMode(0)
	tests := []struct {
		result lsp318.TextDocumentCompletionResult
		want   error
		name   string
	}{
		{
			name: "wrong line edit",
			result: lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
				Label: "abc",
				TextEdit: lsp318.NewCompletionItemTextEditFromTextEdit(lsp318.TextEdit{
					Range:   lsp318.Range{Start: lsp318.Position{Line: 1, Character: 0}, End: lsp318.Position{Line: 1, Character: 1}},
					NewText: "abc",
				}),
			}}),
			want: ErrInvalidEdit,
		},
		{
			name: "out of document edit",
			result: lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
				Label: "abc",
				TextEdit: lsp318.NewCompletionItemTextEditFromTextEdit(lsp318.TextEdit{
					Range:   lsp318.Range{Start: lsp318.Position{Line: 9, Character: 0}, End: lsp318.Position{Line: 9, Character: 1}},
					NewText: "abc",
				}),
			}}),
			want: ErrInvalidEdit,
		},
		{
			name: "edit does not contain position",
			result: lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
				Label: "abc",
				TextEdit: lsp318.NewCompletionItemTextEditFromTextEdit(lsp318.TextEdit{
					Range:   lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 1}},
					NewText: "abc",
				}),
			}}),
			want: ErrInvalidEdit,
		},
		{
			name: "invalid insert replace prefix",
			result: lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
				Label: "abc",
				TextEdit: lsp318.NewCompletionItemTextEditFromInsertReplaceEdit(lsp318.InsertReplaceEdit{
					NewText: "abc",
					Insert:  lsp318.Range{Start: lsp318.Position{Line: 0, Character: 1}, End: lsp318.Position{Line: 0, Character: 2}},
					Replace: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 3}},
				}),
			}}),
			want: ErrInvalidEdit,
		},
		{
			name: "additional edit out of range",
			result: lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
				Label: "abc",
				AdditionalTextEdits: []lsp318.TextEdit{{
					Range:   lsp318.Range{Start: lsp318.Position{Line: 8, Character: 0}, End: lsp318.Position{Line: 8, Character: 1}},
					NewText: "x",
				}},
			}}),
			want: ErrInvalidEdit,
		},
		{
			name: "invalid insertTextFormat",
			result: lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
				Label:            "abc",
				InsertTextFormat: &invalidFormat,
			}}),
			want: ErrInvalidEnum,
		},
		{
			name: "invalid kind",
			result: lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
				Label: "abc",
				Kind:  &invalidKind,
			}}),
			want: ErrInvalidEnum,
		},
		{
			name: "invalid tag",
			result: lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
				Label: "abc",
				Tags:  []lsp318.CompletionItemTag{invalidTag},
			}}),
			want: ErrInvalidEnum,
		},
		{
			name: "invalid insertTextMode",
			result: lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
				Label:          "abc",
				InsertTextMode: &invalidMode,
			}}),
			want: ErrInvalidEnum,
		},
		{
			name: "invalid default insertTextFormat",
			result: lsp318.NewTextDocumentCompletionResultFromCompletionList(lsp318.CompletionList{
				ItemDefaults: &lsp318.CompletionItemDefaults{InsertTextFormat: &invalidFormat},
				Items:        []lsp318.CompletionItem{{Label: "abc"}},
			}),
			want: ErrInvalidEnum,
		},
		{
			name:   "zero result",
			result: lsp318.TextDocumentCompletionResult{},
			want:   ErrInvalidResult,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, prepareErr := manager.prepareResult(snapshot, lsp318.ClientCapabilities{}, position, test.result)
			if !errors.Is(prepareErr, test.want) {
				t.Fatalf("prepareResult error = %v, want %v", prepareErr, test.want)
			}
			if !errors.Is(prepareErr, ErrInvalidCompletion) {
				t.Fatalf("prepareResult error = %v, want ErrInvalidCompletion", prepareErr)
			}
			if _, isValidationErr := errors.AsType[*ValidationError](prepareErr); !isValidationErr {
				t.Fatalf("prepareResult error = %T %v, want *ValidationError", prepareErr, prepareErr)
			}
		})
	}

	// Insert-replace edits are downgraded to plain TextEdit when unsupported
	// and preserved when the client advertises insertReplaceSupport.
	insertReplace := lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
		Label: "abc",
		TextEdit: lsp318.NewCompletionItemTextEditFromInsertReplaceEdit(lsp318.InsertReplaceEdit{
			NewText: "abc",
			Insert:  lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 2}},
			Replace: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 3}},
		}),
	}})
	unsupportedEdit, err := manager.prepareResult(snapshot, lsp318.ClientCapabilities{}, position, insertReplace)
	if err != nil {
		t.Fatalf("prepare insert-replace without capability: %v", err)
	}
	unsupportedItems := unsupportedEdit.Value.([]lsp318.CompletionItem)
	plainEdit, ok := unsupportedItems[0].TextEdit.Value.(lsp318.TextEdit)
	if !ok || plainEdit.Range != insertReplace.Value.([]lsp318.CompletionItem)[0].TextEdit.Value.(lsp318.InsertReplaceEdit).Replace {
		t.Fatalf("downgraded text edit = %#v, want TextEdit with replace range", unsupportedItems[0].TextEdit.Value)
	}
	insertSupport := true
	supportedCaps := lsp318.ClientCapabilities{
		TextDocument: &lsp318.TextDocumentClientCapabilities{
			Completion: &lsp318.CompletionClientCapabilities{
				CompletionItem: &lsp318.ClientCompletionItemOptions{InsertReplaceSupport: &insertSupport},
			},
		},
	}
	supportedEdit, err := manager.prepareResult(snapshot, supportedCaps, position, insertReplace)
	if err != nil {
		t.Fatalf("prepare insert-replace with capability: %v", err)
	}
	supportedItems := supportedEdit.Value.([]lsp318.CompletionItem)
	if _, ok := supportedItems[0].TextEdit.Value.(lsp318.InsertReplaceEdit); !ok {
		t.Fatalf("supported text edit = %T, want InsertReplaceEdit", supportedItems[0].TextEdit.Value)
	}

	// An invalid edit returned by a provider reaches the client as an internal
	// server error rather than an invalid range on the wire.
	h := startHarness(t, func(srv *server.Server) {
		if registerErr := (&Manager{
			provider: providerFunc(func(context.Context, *document.Snapshot, lsp318.CompletionParams) (lsp318.TextDocumentCompletionResult, error) {
				return lsp318.NewTextDocumentCompletionResultFromSliceCompletionItem([]lsp318.CompletionItem{{
					Label: "bad",
					TextEdit: lsp318.NewCompletionItemTextEditFromTextEdit(lsp318.TextEdit{
						Range:   lsp318.Range{Start: lsp318.Position{Line: 7, Character: 0}, End: lsp318.Position{Line: 7, Character: 1}},
						NewText: "bad",
					}),
				}}), nil
			}),
		}).Register(srv); registerErr != nil {
			t.Fatalf("Register invalid edit: %v", registerErr)
		}
	})
	h.initialize(nil)
	h.didOpen(uri, 1, "abc\n")
	if _, failure := h.complete(uri, 0, 1); failure == nil || failure.Code != -32603 {
		t.Fatalf("invalid edit failure = %+v, want internal error (-32603)", failure)
	}
}

func slicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
