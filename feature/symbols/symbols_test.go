package symbols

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
	body, marshalErr := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
	if marshalErr != nil {
		c.t.Fatalf("marshal notification: %v", marshalErr)
	}
	c.writeFrame(body)
}

func (c *testClient) requestMessage(method string, params jsontext.Value) (map[string]jsontext.Value, *rpcFailure) {
	c.t.Helper()
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	body, marshalErr := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if marshalErr != nil {
		c.t.Fatalf("marshal request: %v", marshalErr)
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
			if decodeErr := json.Unmarshal(errRaw, failure); decodeErr != nil {
				c.t.Fatalf("decode rpc error: %v", decodeErr)
			}
			return nil, failure
		}
		return message, nil
	}
}

func (c *testClient) request(method string, params jsontext.Value) (jsontext.Value, *rpcFailure) {
	c.t.Helper()
	message, failure := c.requestMessage(method, params)
	if failure != nil {
		return nil, failure
	}
	result, ok := message["result"]
	if !ok {
		c.t.Fatalf("response for %s omitted result field: %s", method, mustJSON(c.t, message))
	}
	return result, nil
}

func (c *testClient) writeServerResult(id jsontext.Value, result jsontext.Value) {
	c.t.Helper()
	body, marshalErr := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
	if marshalErr != nil {
		c.t.Fatalf("marshal server response: %v", marshalErr)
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
	srv, err := server.New(server.Options{Name: "symbols-test"})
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

func (h *testHarness) documentSymbols(uri string) (jsontext.Value, *rpcFailure) {
	h.client.t.Helper()
	return h.client.request(lsp318.TextDocumentDocumentSymbol.Method(), mustJSON(h.client.t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
	}))
}

func (h *testHarness) workspaceSymbols(query string) (jsontext.Value, *rpcFailure) {
	h.client.t.Helper()
	return h.client.request(lsp318.WorkspaceSymbolMethod.Method(), mustJSON(h.client.t, map[string]any{
		"query": query,
	}))
}

type documentProviderFunc func(context.Context, *document.Snapshot, lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error)

func (f documentProviderFunc) DocumentSymbols(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
	return f(ctx, snapshot, params)
}

type workspaceProviderFunc func(context.Context, []*document.Snapshot, lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error)

func (f workspaceProviderFunc) WorkspaceSymbols(ctx context.Context, snapshots []*document.Snapshot, params lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error) {
	return f(ctx, snapshots, params)
}

type fullSymbolsProvider struct {
	document  documentProviderFunc
	workspace workspaceProviderFunc
}

func (p fullSymbolsProvider) DocumentSymbols(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
	return p.document(ctx, snapshot, params)
}

func (p fullSymbolsProvider) WorkspaceSymbols(ctx context.Context, snapshots []*document.Snapshot, params lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error) {
	return p.workspace(ctx, snapshots, params)
}

func TestSymbolsCapabilitiesRegistrationAndErrors(t *testing.T) {
	if _, err := NewManager(nil, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(nil) error = %v, want ErrInvalidProvider", err)
	}
	plain := documentProviderFunc(func(context.Context, *document.Snapshot, lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
		return lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol(nil), nil
	})
	if _, err := NewManager(plain, Options{WorkspaceSymbols: true}); !errors.Is(err, ErrInvalidWorkspaceProvider) {
		t.Fatalf("NewManager(plain workspace) error = %v, want ErrInvalidWorkspaceProvider", err)
	}

	const uri = "file:///workspace/main.tiny"
	provider := fullSymbolsProvider{
		document: func(ctx context.Context, snapshot *document.Snapshot, params lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return lsp318.TextDocumentDocumentSymbolResult{}, ctxErr
			}
			if snapshot.Text() != "tiny\n" || params.TextDocument.URI != uri {
				t.Fatalf("document provider input = %q %+v, want tiny for %s", snapshot.Text(), params, uri)
			}
			return lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol([]lsp318.DocumentSymbol{{
				Name:           "tiny",
				Kind:           lsp318.SymbolKindFunction,
				Range:          lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}},
				SelectionRange: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}},
			}}), nil
		},
		workspace: func(_ context.Context, snapshots []*document.Snapshot, params lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error) {
			if len(snapshots) != 1 || snapshots[0].Text() != "tiny\n" || params.Query != "tiny" {
				t.Fatalf("workspace provider input = %d snapshots query %q", len(snapshots), params.Query)
			}
			return lsp318.NewWorkspaceSymbolResultFromSliceSymbolInformation(nil), nil
		},
	}
	workDone := true
	label := "tiny"
	manager, err := NewManager(provider, Options{
		WorkDoneProgress: &workDone,
		Label:            &label,
		WorkspaceSymbols: true,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	documentOptions := manager.DocumentSymbolOptions()
	if documentOptions.WorkDoneProgress == nil || !*documentOptions.WorkDoneProgress || documentOptions.Label == nil || *documentOptions.Label != "tiny" {
		t.Fatalf("DocumentSymbolOptions = %+v, want configured options", documentOptions)
	}
	workspaceOptions := manager.WorkspaceSymbolOptions()
	if workspaceOptions.WorkDoneProgress == nil || !*workspaceOptions.WorkDoneProgress {
		t.Fatalf("WorkspaceSymbolOptions = %+v, want configured workDoneProgress", workspaceOptions)
	}
	documentOptions.WorkDoneProgress = new(false)
	label = "mutated"
	again := manager.DocumentSymbolOptions()
	if again.WorkDoneProgress == nil || !*again.WorkDoneProgress || again.Label == nil || *again.Label != "tiny" {
		t.Fatalf("DocumentSymbolOptions after mutation = %+v, want independent copy", again)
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
	if registrationErr.Feature != Feature || registrationErr.Method != lsp318.TextDocumentDocumentSymbol.Method() {
		t.Fatalf("registration error = %+v, want feature symbols and method %s", registrationErr, lsp318.TextDocumentDocumentSymbol.Method())
	}
	if !errors.Is(duplicate, server.ErrDuplicateMethod) {
		t.Fatalf("duplicate Register error = %v, want server.ErrDuplicateMethod", duplicate)
	}
	if nilServerErr := manager.Register(nil); !errors.Is(nilServerErr, ErrInvalidServer) {
		t.Fatalf("Register(nil) error = %v, want ErrInvalidServer", nilServerErr)
	}

	h := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	initialized := h.initialize(nil)
	documentCapability, ok := initialized.Capabilities.DocumentSymbolProvider.Value.(lsp318.DocumentSymbolOptions)
	if !ok || documentCapability.WorkDoneProgress == nil || !*documentCapability.WorkDoneProgress || documentCapability.Label == nil || *documentCapability.Label != "tiny" {
		t.Fatalf("documentSymbolProvider = %#v, want configured DocumentSymbolOptions", initialized.Capabilities.DocumentSymbolProvider.Value)
	}
	workspaceCapability, ok := initialized.Capabilities.WorkspaceSymbolProvider.Value.(lsp318.WorkspaceSymbolOptions)
	if !ok || workspaceCapability.WorkDoneProgress == nil || !*workspaceCapability.WorkDoneProgress {
		t.Fatalf("workspaceSymbolProvider = %#v, want configured WorkspaceSymbolOptions", initialized.Capabilities.WorkspaceSymbolProvider.Value)
	}
	h.didOpen(uri, 1, "tiny\n")
	if _, failure := h.documentSymbols(uri); failure != nil {
		t.Fatalf("document symbols failed: %+v", failure)
	}
	if _, failure := h.workspaceSymbols("tiny"); failure != nil {
		t.Fatalf("workspace symbols failed: %+v", failure)
	}

	documentOnly, err := NewManager(plain, Options{})
	if err != nil {
		t.Fatalf("NewManager document-only: %v", err)
	}
	documentHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := documentOnly.Register(srv); registerErr != nil {
			t.Fatalf("Register document-only: %v", registerErr)
		}
	})
	documentInitialized := documentHarness.initialize(nil)
	if documentInitialized.Capabilities.DocumentSymbolProvider.Value != true {
		t.Fatalf("bare documentSymbolProvider = %#v, want true", documentInitialized.Capabilities.DocumentSymbolProvider.Value)
	}
	if !documentInitialized.Capabilities.WorkspaceSymbolProvider.IsZero() {
		t.Fatalf("workspaceSymbolProvider = %#v, want absent when workspace symbols are disabled", documentInitialized.Capabilities.WorkspaceSymbolProvider.Value)
	}
	if _, failure := documentHarness.workspaceSymbols("tiny"); failure == nil || failure.Code != -32601 {
		t.Fatalf("disabled workspace symbols failure = %+v, want method not found (-32601)", failure)
	}

	bareManager, err := NewManager(provider, Options{WorkspaceSymbols: true})
	if err != nil {
		t.Fatalf("NewManager bare: %v", err)
	}
	bareHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := bareManager.Register(srv); registerErr != nil {
			t.Fatalf("Register bare: %v", registerErr)
		}
	})
	bareInitialized := bareHarness.initialize(nil)
	if bareInitialized.Capabilities.DocumentSymbolProvider.Value != true || bareInitialized.Capabilities.WorkspaceSymbolProvider.Value != true {
		t.Fatalf("bare capabilities = document %#v workspace %#v, want true",
			bareInitialized.Capabilities.DocumentSymbolProvider.Value, bareInitialized.Capabilities.WorkspaceSymbolProvider.Value)
	}
}

func TestDocumentSymbolHierarchyFlatAndValidation(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	parentRange := lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 1, Character: 6}}
	parentSelection := lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 6}}
	childRange := lsp318.Range{Start: lsp318.Position{Line: 1, Character: 1}, End: lsp318.Position{Line: 1, Character: 6}}
	childSelection := lsp318.Range{Start: lsp318.Position{Line: 1, Character: 1}, End: lsp318.Position{Line: 1, Character: 4}}
	hierarchy := []lsp318.DocumentSymbol{{
		Name:           "parent",
		Kind:           lsp318.SymbolKindModule,
		Tags:           []lsp318.SymbolTag{lsp318.SymbolTagDeprecated},
		Range:          parentRange,
		SelectionRange: parentSelection,
		Children: []lsp318.DocumentSymbol{{
			Name:           "child",
			Kind:           lsp318.SymbolKindFunction,
			Tags:           []lsp318.SymbolTag{lsp318.SymbolTagDeprecated},
			Range:          childRange,
			SelectionRange: childSelection,
		}},
	}}
	provider := documentProviderFunc(func(context.Context, *document.Snapshot, lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
		return lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol(hierarchy), nil
	})
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	hierarchicalHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	hierarchicalHarness.initialize(jsontext.Value(`{"textDocument":{"documentSymbol":{"hierarchicalDocumentSymbolSupport":true}}}`))
	hierarchicalHarness.didOpen(uri, 1, "parent\n child\n")
	rawHierarchy, failure := hierarchicalHarness.documentSymbols(uri)
	if failure != nil {
		t.Fatalf("hierarchical document symbols failed: %+v", failure)
	}
	var hierarchyResult lsp318.TextDocumentDocumentSymbolResult
	if decodeErr := json.Unmarshal(rawHierarchy, &hierarchyResult); decodeErr != nil {
		t.Fatalf("decode hierarchy result: %v", decodeErr)
	}
	documentSymbols, ok := hierarchyResult.Value.([]lsp318.DocumentSymbol)
	if !ok || len(documentSymbols) != 1 || len(documentSymbols[0].Children) != 1 {
		t.Fatalf("hierarchical result = %#v, want one parent with one child", hierarchyResult.Value)
	}
	parent := documentSymbols[0]
	if parent.Kind != lsp318.SymbolKindModule || len(parent.Tags) != 1 || parent.Tags[0] != lsp318.SymbolTagDeprecated {
		t.Fatalf("parent enum fields = kind %d tags %v, want module/deprecated", parent.Kind, parent.Tags)
	}
	child := parent.Children[0]
	if child.Kind != lsp318.SymbolKindFunction || child.SelectionRange != childSelection {
		t.Fatalf("child = %+v, want function with preserved selection range", child)
	}
	if !bytes.Contains(rawHierarchy, []byte(`"kind":2`)) || !bytes.Contains(rawHierarchy, []byte(`"kind":12`)) || !bytes.Contains(rawHierarchy, []byte(`"tags":[1]`)) {
		t.Fatalf("hierarchical JSON = %s, want generated SymbolKind/SymbolTag numbers", rawHierarchy)
	}

	flatHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register flat: %v", registerErr)
		}
	})
	flatHarness.initialize(nil)
	flatHarness.didOpen(uri, 1, "parent\n child\n")
	rawFlat, failure := flatHarness.documentSymbols(uri)
	if failure != nil {
		t.Fatalf("flat document symbols failed: %+v", failure)
	}
	var flatResult lsp318.TextDocumentDocumentSymbolResult
	if decodeErr := json.Unmarshal(rawFlat, &flatResult); decodeErr != nil {
		t.Fatalf("decode flat result: %v", decodeErr)
	}
	flatSymbols, ok := flatResult.Value.([]lsp318.SymbolInformation)
	if !ok || len(flatSymbols) != 2 {
		t.Fatalf("flat result = %#v, want two SymbolInformation entries", flatResult.Value)
	}
	if flatSymbols[0].Name != "parent" || flatSymbols[0].ContainerName != nil || flatSymbols[0].Location.URI != uri || flatSymbols[0].Location.Range != parentRange {
		t.Fatalf("flat parent = %+v, want top-level parent range", flatSymbols[0])
	}
	if flatSymbols[1].Name != "child" || flatSymbols[1].ContainerName == nil || *flatSymbols[1].ContainerName != "parent" ||
		flatSymbols[1].Location.Range != childRange || flatSymbols[1].Kind != lsp318.SymbolKindFunction {
		t.Fatalf("flat child = %+v, want contained child with container parent", flatSymbols[1])
	}
	if !bytes.Contains(rawFlat, []byte(`"kind":2`)) || !bytes.Contains(rawFlat, []byte(`"kind":12`)) || !bytes.Contains(rawFlat, []byte(`"tags":[1]`)) {
		t.Fatalf("flat JSON = %s, want generated SymbolKind/SymbolTag numbers", rawFlat)
	}

	flatProvider := documentProviderFunc(func(context.Context, *document.Snapshot, lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
		return lsp318.NewTextDocumentDocumentSymbolResultFromSliceSymbolInformation([]lsp318.SymbolInformation{{
			Name:     "tiny",
			Kind:     lsp318.SymbolKindFunction,
			Location: lsp318.Location{URI: uri, Range: childRange},
		}}), nil
	})
	flatProviderManager, err := NewManager(flatProvider, Options{})
	if err != nil {
		t.Fatalf("NewManager flat provider: %v", err)
	}
	flatProviderHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := flatProviderManager.Register(srv); registerErr != nil {
			t.Fatalf("Register flat provider: %v", registerErr)
		}
	})
	flatProviderHarness.initialize(jsontext.Value(`{"textDocument":{"documentSymbol":{"hierarchicalDocumentSymbolSupport":true}}}`))
	flatProviderHarness.didOpen(uri, 1, "parent\n child\n")
	rawProvidedFlat, failure := flatProviderHarness.documentSymbols(uri)
	if failure != nil {
		t.Fatalf("provided flat symbols failed: %+v", failure)
	}
	var providedFlat lsp318.TextDocumentDocumentSymbolResult
	if decodeErr := json.Unmarshal(rawProvidedFlat, &providedFlat); decodeErr != nil {
		t.Fatalf("decode provided flat result: %v", decodeErr)
	}
	if flatValues, ok := providedFlat.Value.([]lsp318.SymbolInformation); !ok || len(flatValues) != 1 {
		t.Fatalf("provided flat result = %#v, want preserved SymbolInformation", providedFlat.Value)
	}

	parsedURI, parseErr := document.ParseURI(uri)
	if parseErr != nil {
		t.Fatalf("ParseURI: %v", parseErr)
	}
	snapshot, snapErr := document.NewSnapshot(parsedURI, 1, "parent\n child\n", lsp318.PositionEncodingKindUTF16)
	if snapErr != nil {
		t.Fatalf("NewSnapshot: %v", snapErr)
	}
	badRange := lsp318.Range{Start: lsp318.Position{Line: 9, Character: 0}, End: lsp318.Position{Line: 9, Character: 1}}
	invalidCases := []struct {
		name   string
		result lsp318.TextDocumentDocumentSymbolResult
		want   error
		field  string
	}{
		{
			name: "selection outside range",
			result: lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol([]lsp318.DocumentSymbol{{
				Name:           "bad",
				Kind:           lsp318.SymbolKindFunction,
				Range:          parentRange,
				SelectionRange: badRange,
			}}),
			want:  ErrInvalidSymbol,
			field: "symbols[0].selectionRange",
		},
		{
			name: "child outside parent",
			result: lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol([]lsp318.DocumentSymbol{{
				Name:           "parent",
				Kind:           lsp318.SymbolKindModule,
				Range:          parentRange,
				SelectionRange: parentSelection,
				Children: []lsp318.DocumentSymbol{{
					Name:           "outsider",
					Kind:           lsp318.SymbolKindFunction,
					Range:          badRange,
					SelectionRange: badRange,
				}},
			}}),
			want:  ErrInvalidSymbol,
			field: "symbols[0].children[0].range",
		},
		{
			name: "invalid kind",
			result: lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol([]lsp318.DocumentSymbol{{
				Name:           "bad",
				Kind:           lsp318.SymbolKind(0),
				Range:          parentRange,
				SelectionRange: parentSelection,
			}}),
			want:  ErrInvalidEnum,
			field: "symbols[0].kind",
		},
		{
			name: "invalid tag",
			result: lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol([]lsp318.DocumentSymbol{{
				Name:           "bad",
				Kind:           lsp318.SymbolKindFunction,
				Tags:           []lsp318.SymbolTag{lsp318.SymbolTag(99)},
				Range:          parentRange,
				SelectionRange: parentSelection,
			}}),
			want:  ErrInvalidEnum,
			field: "symbols[0].tags[0]",
		},
		{
			name: "flat location out of document",
			result: lsp318.NewTextDocumentDocumentSymbolResultFromSliceSymbolInformation([]lsp318.SymbolInformation{{
				Name:     "bad",
				Kind:     lsp318.SymbolKindFunction,
				Location: lsp318.Location{URI: uri, Range: badRange},
			}}),
			want:  ErrInvalidSymbol,
			field: "symbols[0].location",
		},
		{
			name:   "empty result union",
			result: lsp318.TextDocumentDocumentSymbolResult{},
			want:   ErrInvalidResult,
			field:  "result",
		},
	}
	for _, test := range invalidCases {
		t.Run(test.name, func(t *testing.T) {
			_, prepareErr := prepareDocumentSymbols(snapshot, nil, lsp318.ClientCapabilities{}, test.result)
			if prepareErr == nil {
				t.Fatal("prepareDocumentSymbols succeeded, want validation error")
			}
			if !errors.Is(prepareErr, ErrInvalidSymbolResult) || !errors.Is(prepareErr, test.want) {
				t.Fatalf("prepareDocumentSymbols error = %v, want ErrInvalidSymbolResult and %v", prepareErr, test.want)
			}
			validationErr, isValidationErr := errors.AsType[*ValidationError](prepareErr)
			if !isValidationErr || validationErr.Field != test.field {
				t.Fatalf("validation error = %#v, want field %q", validationErr, test.field)
			}
		})
	}
	if _, prepareErr := prepareDocumentSymbols(snapshot, nil, lsp318.ClientCapabilities{},
		lsp318.NewTextDocumentDocumentSymbolResultFromSliceSymbolInformation([]lsp318.SymbolInformation{{
			Name:     "bad",
			Kind:     lsp318.SymbolKindFunction,
			Location: lsp318.Location{URI: uri, Range: badRange},
		}})); !errors.Is(prepareErr, document.ErrInvalidRange) {
		t.Fatalf("flat invalid range error = %v, want document.ErrInvalidRange", prepareErr)
	}

	invalidProvider := documentProviderFunc(func(context.Context, *document.Snapshot, lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
		return lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol([]lsp318.DocumentSymbol{{
			Name:           "bad",
			Kind:           lsp318.SymbolKindFunction,
			Range:          parentRange,
			SelectionRange: badRange,
		}}), nil
	})
	invalidManager, err := NewManager(invalidProvider, Options{})
	if err != nil {
		t.Fatalf("NewManager invalid: %v", err)
	}
	invalidHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := invalidManager.Register(srv); registerErr != nil {
			t.Fatalf("Register invalid: %v", registerErr)
		}
	})
	invalidHarness.initialize(nil)
	invalidHarness.didOpen(uri, 1, "parent\n child\n")
	if _, failure := invalidHarness.documentSymbols(uri); failure == nil || failure.Code != -32603 {
		t.Fatalf("invalid symbol failure = %+v, want internal error (-32603)", failure)
	}
}

func TestWorkspaceSymbolsShapingAndValidation(t *testing.T) {
	const mainURI = "file:///workspace/main.tiny"
	const otherURI = "file:///workspace/other.tiny"
	const closedURI = "file:///workspace/closed.tiny"
	fullRange := lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}}
	fullSymbol := lsp318.WorkspaceSymbol{
		Name:          "tiny",
		Kind:          lsp318.SymbolKindFunction,
		Tags:          []lsp318.SymbolTag{lsp318.SymbolTagDeprecated},
		ContainerName: new("main"),
		Location:      lsp318.NewWorkspaceSymbolLocationFromLocation(lsp318.Location{URI: mainURI, Range: fullRange}),
	}
	partialSymbol := lsp318.WorkspaceSymbol{
		Name:     "partial",
		Kind:     lsp318.SymbolKindVariable,
		Location: lsp318.NewWorkspaceSymbolLocationFromLocationUriOnly(lsp318.LocationUriOnly{URI: closedURI}),
	}
	var captureMu sync.Mutex
	var capturedTexts []string
	var capturedQuery string
	workspace := func(_ context.Context, snapshots []*document.Snapshot, params lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error) {
		captureMu.Lock()
		capturedTexts = capturedTexts[:0]
		for _, snapshot := range snapshots {
			capturedTexts = append(capturedTexts, snapshot.Text())
		}
		capturedQuery = params.Query
		captureMu.Unlock()
		return lsp318.NewWorkspaceSymbolResultFromSliceWorkspaceSymbol([]lsp318.WorkspaceSymbol{fullSymbol, partialSymbol}), nil
	}
	provider := fullSymbolsProvider{
		document: func(context.Context, *document.Snapshot, lsp318.DocumentSymbolParams) (lsp318.TextDocumentDocumentSymbolResult, error) {
			return lsp318.NewTextDocumentDocumentSymbolResultFromSliceDocumentSymbol(nil), nil
		},
		workspace: workspace,
	}
	manager, err := NewManager(provider, Options{WorkspaceSymbols: true})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	resolvedHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	resolvedHarness.initialize(jsontext.Value(`{"workspace":{"symbol":{"resolveSupport":{"properties":["location.range"]}}}}`))
	resolvedHarness.didOpen(mainURI, 1, "tiny\n")
	resolvedHarness.didOpen(otherURI, 1, "other\n")
	rawResolved, failure := resolvedHarness.workspaceSymbols("ti")
	if failure != nil {
		t.Fatalf("workspace symbols with resolveSupport failed: %+v", failure)
	}
	var workspaceSymbols []lsp318.WorkspaceSymbol
	if decodeErr := json.Unmarshal(rawResolved, &workspaceSymbols); decodeErr != nil {
		t.Fatalf("decode workspace result: %v", decodeErr)
	}
	if len(workspaceSymbols) != 2 {
		t.Fatalf("workspace result = %#v, want two WorkspaceSymbol entries", workspaceSymbols)
	}
	if workspaceSymbols[0].Name != "tiny" || workspaceSymbols[0].Kind != lsp318.SymbolKindFunction ||
		len(workspaceSymbols[0].Tags) != 1 || workspaceSymbols[0].Tags[0] != lsp318.SymbolTagDeprecated {
		t.Fatalf("workspace symbol enums = %+v, want function/deprecated", workspaceSymbols[0])
	}
	location, ok := workspaceSymbols[0].Location.Value.(lsp318.Location)
	if !ok || location.URI != mainURI || location.Range != fullRange {
		t.Fatalf("workspace symbol full location = %#v, want %s %+v", workspaceSymbols[0].Location.Value, mainURI, fullRange)
	}
	uriOnly, ok := workspaceSymbols[1].Location.Value.(lsp318.LocationUriOnly)
	if !ok || uriOnly.URI != closedURI {
		t.Fatalf("workspace symbol partial location = %#v, want uri-only %s", workspaceSymbols[1].Location.Value, closedURI)
	}
	if !bytes.Contains(rawResolved, []byte(`"kind":12`)) || !bytes.Contains(rawResolved, []byte(`"kind":13`)) || !bytes.Contains(rawResolved, []byte(`"tags":[1]`)) {
		t.Fatalf("workspace JSON = %s, want generated SymbolKind/SymbolTag numbers", rawResolved)
	}
	captureMu.Lock()
	texts := append([]string(nil), capturedTexts...)
	query := capturedQuery
	captureMu.Unlock()
	if len(texts) != 2 || texts[0] != "tiny\n" || texts[1] != "other\n" || query != "ti" {
		t.Fatalf("workspace provider input = snapshots %v query %q, want two open snapshots and query ti", texts, query)
	}

	downgradeProvider := fullSymbolsProvider{
		document: provider.document,
		workspace: func(context.Context, []*document.Snapshot, lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error) {
			return lsp318.NewWorkspaceSymbolResultFromSliceWorkspaceSymbol([]lsp318.WorkspaceSymbol{fullSymbol}), nil
		},
	}
	downgradeManager, err := NewManager(downgradeProvider, Options{WorkspaceSymbols: true})
	if err != nil {
		t.Fatalf("NewManager downgrade: %v", err)
	}
	downgradeHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := downgradeManager.Register(srv); registerErr != nil {
			t.Fatalf("Register downgrade: %v", registerErr)
		}
	})
	downgradeHarness.initialize(nil)
	downgradeHarness.didOpen(mainURI, 1, "tiny\n")
	rawDowngraded, failure := downgradeHarness.workspaceSymbols("ti")
	if failure != nil {
		t.Fatalf("downgraded workspace symbols failed: %+v", failure)
	}
	var flatSymbols []lsp318.SymbolInformation
	if decodeErr := json.Unmarshal(rawDowngraded, &flatSymbols); decodeErr != nil {
		t.Fatalf("decode downgraded result: %v", decodeErr)
	}
	if len(flatSymbols) != 1 {
		t.Fatalf("downgraded workspace result = %#v, want one SymbolInformation", flatSymbols)
	}
	if flatSymbols[0].Name != "tiny" || flatSymbols[0].ContainerName == nil || *flatSymbols[0].ContainerName != "main" ||
		flatSymbols[0].Location.URI != mainURI || flatSymbols[0].Location.Range != fullRange || flatSymbols[0].Kind != lsp318.SymbolKindFunction {
		t.Fatalf("downgraded workspace symbol = %+v, want preserved full location", flatSymbols[0])
	}

	if _, failure := resolvedHarness.workspaceSymbols("ti"); failure != nil {
		t.Fatalf("repeat workspace symbols with capability failed: %+v", failure)
	}
	noSupportProvider := fullSymbolsProvider{
		document:  provider.document,
		workspace: workspace,
	}
	noSupportManager, err := NewManager(noSupportProvider, Options{WorkspaceSymbols: true})
	if err != nil {
		t.Fatalf("NewManager no-support: %v", err)
	}
	noSupportHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := noSupportManager.Register(srv); registerErr != nil {
			t.Fatalf("Register no-support: %v", registerErr)
		}
	})
	noSupportHarness.initialize(nil)
	noSupportHarness.didOpen(mainURI, 1, "tiny\n")
	if _, failure := noSupportHarness.workspaceSymbols("ti"); failure == nil || failure.Code != -32603 {
		t.Fatalf("URI-only location without resolveSupport failure = %+v, want internal error (-32603)", failure)
	}

	parsedURI, parseErr := document.ParseURI(mainURI)
	if parseErr != nil {
		t.Fatalf("ParseURI: %v", parseErr)
	}
	snapshot, snapErr := document.NewSnapshot(parsedURI, 1, "tiny\n", lsp318.PositionEncodingKindUTF16)
	if snapErr != nil {
		t.Fatalf("NewSnapshot: %v", snapErr)
	}
	badRange := lsp318.Range{Start: lsp318.Position{Line: 9, Character: 0}, End: lsp318.Position{Line: 9, Character: 1}}
	invertedRange := lsp318.Range{Start: lsp318.Position{Line: 1, Character: 0}, End: lsp318.Position{Line: 0, Character: 0}}
	workspaceInvalidCases := []struct {
		name   string
		result lsp318.WorkspaceSymbolResult
		want   error
		field  string
	}{
		{
			name: "invalid kind",
			result: lsp318.NewWorkspaceSymbolResultFromSliceWorkspaceSymbol([]lsp318.WorkspaceSymbol{{
				Name:     "bad",
				Kind:     lsp318.SymbolKind(0),
				Location: lsp318.NewWorkspaceSymbolLocationFromLocation(lsp318.Location{URI: mainURI, Range: fullRange}),
			}}),
			want:  ErrInvalidEnum,
			field: "symbols[0].kind",
		},
		{
			name: "invalid tag",
			result: lsp318.NewWorkspaceSymbolResultFromSliceWorkspaceSymbol([]lsp318.WorkspaceSymbol{{
				Name:     "bad",
				Kind:     lsp318.SymbolKindFunction,
				Tags:     []lsp318.SymbolTag{lsp318.SymbolTag(99)},
				Location: lsp318.NewWorkspaceSymbolLocationFromLocation(lsp318.Location{URI: mainURI, Range: fullRange}),
			}}),
			want:  ErrInvalidEnum,
			field: "symbols[0].tags[0]",
		},
		{
			name: "closed document inverted range",
			result: lsp318.NewWorkspaceSymbolResultFromSliceWorkspaceSymbol([]lsp318.WorkspaceSymbol{{
				Name:     "bad",
				Kind:     lsp318.SymbolKindFunction,
				Location: lsp318.NewWorkspaceSymbolLocationFromLocation(lsp318.Location{URI: closedURI, Range: invertedRange}),
			}}),
			want:  ErrInvalidSymbol,
			field: "symbols[0].location",
		},
		{
			name: "invalid URI",
			result: lsp318.NewWorkspaceSymbolResultFromSliceWorkspaceSymbol([]lsp318.WorkspaceSymbol{{
				Name:     "bad",
				Kind:     lsp318.SymbolKindFunction,
				Location: lsp318.NewWorkspaceSymbolLocationFromLocationUriOnly(lsp318.LocationUriOnly{URI: "://bad"}),
			}}),
			want:  ErrInvalidSymbol,
			field: "symbols[0].location.uri",
		},
		{
			name:   "empty result union",
			result: lsp318.WorkspaceSymbolResult{},
			want:   ErrInvalidResult,
			field:  "result",
		},
	}
	for _, test := range workspaceInvalidCases {
		t.Run(test.name, func(t *testing.T) {
			_, prepareErr := prepareWorkspaceSymbols(nil, lsp318.ClientCapabilities{}, test.result)
			if prepareErr == nil {
				t.Fatal("prepareWorkspaceSymbols succeeded, want validation error")
			}
			if !errors.Is(prepareErr, ErrInvalidSymbolResult) || !errors.Is(prepareErr, test.want) {
				t.Fatalf("prepareWorkspaceSymbols error = %v, want ErrInvalidSymbolResult and %v", prepareErr, test.want)
			}
			validationErr, isValidationErr := errors.AsType[*ValidationError](prepareErr)
			if !isValidationErr || validationErr.Field != test.field {
				t.Fatalf("validation error = %#v, want field %q", validationErr, test.field)
			}
		})
	}
	if locationErr := validateSymbolLocation(snapshot, nil, lsp318.Location{URI: mainURI, Range: badRange}); !errors.Is(locationErr, ErrInvalidSymbol) || !errors.Is(locationErr, document.ErrInvalidRange) {
		t.Fatalf("open-document location validation error = %v, want ErrInvalidSymbol and document.ErrInvalidRange", locationErr)
	}

	closedProvider := fullSymbolsProvider{
		document: provider.document,
		workspace: func(context.Context, []*document.Snapshot, lsp318.WorkspaceSymbolParams) (lsp318.WorkspaceSymbolResult, error) {
			return lsp318.NewWorkspaceSymbolResultFromSliceWorkspaceSymbol([]lsp318.WorkspaceSymbol{{
				Name:     "external",
				Kind:     lsp318.SymbolKindConstant,
				Location: lsp318.NewWorkspaceSymbolLocationFromLocation(lsp318.Location{URI: closedURI, Range: fullRange}),
			}}), nil
		},
	}
	closedManager, err := NewManager(closedProvider, Options{WorkspaceSymbols: true})
	if err != nil {
		t.Fatalf("NewManager closed: %v", err)
	}
	closedHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := closedManager.Register(srv); registerErr != nil {
			t.Fatalf("Register closed: %v", registerErr)
		}
	})
	closedHarness.initialize(nil)
	closedHarness.didOpen(mainURI, 1, "tiny\n")
	if _, failure := closedHarness.workspaceSymbols("ex"); failure != nil {
		t.Fatalf("valid closed-document workspace location failed: %+v", failure)
	}
}
