package hover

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

func (c *testClient) requestMessage(method string, params jsontext.Value) (map[string]jsontext.Value, *rpcFailure) {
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
		return message, nil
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
	srv, err := server.New(server.Options{Name: "hover-test"})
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

func (h *testHarness) hoverMessage(uri string, line, character uint32) (map[string]jsontext.Value, *rpcFailure) {
	h.client.t.Helper()
	params := mustJSON(h.client.t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": line, "character": character},
	})
	return h.client.requestMessage(lsp318.TextDocumentHover.Method(), params)
}

type providerFunc func(context.Context, *document.Snapshot, lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error)

func (f providerFunc) Hover(ctx context.Context, snapshot *document.Snapshot, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
	return f(ctx, snapshot, params)
}

func TestHoverMarkdownPlaintextAndNull(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	hoverRange := lsp318.Range{
		Start: lsp318.Position{Line: 0, Character: 0},
		End:   lsp318.Position{Line: 0, Character: 4},
	}
	provider := providerFunc(func(ctx context.Context, snapshot *document.Snapshot, params lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		if err := ctx.Err(); err != nil {
			return protocol.NullOf[lsp318.Hover](), err
		}
		if snapshot.Text() != "tiny\n" || params.Position.Line != 0 {
			t.Fatalf("provider snapshot/params = %q %+v, want tiny at line 0", snapshot.Text(), params.Position)
		}
		return protocol.Some(lsp318.Hover{
			Contents: lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
				Kind:  lsp318.MarkupKindMarkdown,
				Value: "# Tiny",
			}),
			Range: &hoverRange,
		}), nil
	})
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	markdownHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	markdownHarness.initialize(jsontext.Value(`{"textDocument":{"hover":{"contentFormat":["markdown","plaintext"]}}}`))
	markdownHarness.didOpen(uri, 1, "tiny\n")
	rawResult, failure := markdownHarness.client.request(lsp318.TextDocumentHover.Method(), mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": 0, "character": 1},
	}))
	if failure != nil {
		t.Fatalf("markdown hover failed: %+v", failure)
	}
	var markdownHover lsp318.Hover
	if decodeErr := json.Unmarshal(rawResult, &markdownHover); decodeErr != nil {
		t.Fatalf("decode markdown hover: %v", decodeErr)
	}
	markdownContent, ok := markdownHover.Contents.Value.(lsp318.MarkupContent)
	if !ok || markdownContent.Kind != lsp318.MarkupKindMarkdown || markdownContent.Value != "# Tiny" {
		t.Fatalf("markdown hover contents = %#v, want markdown # Tiny", markdownHover.Contents.Value)
	}
	if markdownHover.Range == nil || *markdownHover.Range != hoverRange {
		t.Fatalf("hover range = %v, want %+v", markdownHover.Range, hoverRange)
	}

	for _, test := range []struct {
		name         string
		capabilities jsontext.Value
	}{
		{name: "plaintext only", capabilities: jsontext.Value(`{"textDocument":{"hover":{"contentFormat":["plaintext"]}}}`)},
		{name: "no hover capability", capabilities: nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := startHarness(t, func(srv *server.Server) {
				if registerErr := manager.Register(srv); registerErr != nil {
					t.Fatalf("Register: %v", registerErr)
				}
			})
			h.initialize(test.capabilities)
			h.didOpen(uri, 1, "tiny\n")
			raw, requestFailure := h.client.request(lsp318.TextDocumentHover.Method(), mustJSON(t, map[string]any{
				"textDocument": map[string]any{"uri": uri},
				"position":     map[string]any{"line": 0, "character": 1},
			}))
			if requestFailure != nil {
				t.Fatalf("plaintext hover failed: %+v", requestFailure)
			}
			var plainHover lsp318.Hover
			if decodeErr := json.Unmarshal(raw, &plainHover); decodeErr != nil {
				t.Fatalf("decode plaintext hover: %v", decodeErr)
			}
			plainContent, contentTypeOK := plainHover.Contents.Value.(lsp318.MarkupContent)
			if !contentTypeOK || plainContent.Kind != lsp318.MarkupKindPlainText || plainContent.Value != "# Tiny" {
				t.Fatalf("plaintext hover contents = %#v, want plaintext # Tiny", plainHover.Contents.Value)
			}
		})
	}

	nullProvider := providerFunc(func(context.Context, *document.Snapshot, lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		return protocol.NullOf[lsp318.Hover](), nil
	})
	nullManager, err := NewManager(nullProvider, Options{})
	if err != nil {
		t.Fatalf("NewManager null: %v", err)
	}
	nullHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := nullManager.Register(srv); registerErr != nil {
			t.Fatalf("Register null: %v", registerErr)
		}
	})
	nullHarness.initialize(nil)
	nullHarness.didOpen(uri, 1, "tiny\n")
	response, failure := nullHarness.hoverMessage(uri, 0, 1)
	if failure != nil {
		t.Fatalf("null hover failed: %+v", failure)
	}
	result, present := response["result"]
	if !present {
		t.Fatal("null hover response omitted result field")
	}
	if string(bytes.TrimSpace(result)) != "null" {
		t.Fatalf("null hover result = %s, want JSON null", result)
	}
}

func TestHoverRegistrationOptionsAndValidation(t *testing.T) {
	if _, err := NewManager(nil, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(nil) error = %v, want ErrInvalidProvider", err)
	}
	provider := providerFunc(func(context.Context, *document.Snapshot, lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		return protocol.Some(lsp318.Hover{
			Contents: lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
				Kind:  lsp318.MarkupKindMarkdown,
				Value: "tiny",
			}),
		}), nil
	})
	workDone := true
	manager, err := NewManager(provider, Options{WorkDoneProgress: &workDone})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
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
	if registrationErr.Feature != Feature || registrationErr.Method != lsp318.TextDocumentHover.Method() {
		t.Fatalf("registration error = %+v, want feature hover and method %s", registrationErr, lsp318.TextDocumentHover.Method())
	}
	if !errors.Is(duplicate, server.ErrDuplicateMethod) {
		t.Fatalf("duplicate Register error = %v, want server.ErrDuplicateMethod", duplicate)
	}
	if registerErr := manager.Register(nil); !errors.Is(registerErr, ErrInvalidServer) {
		t.Fatalf("Register(nil) error = %v, want ErrInvalidServer", registerErr)
	}

	withOptions := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	initialized := withOptions.initialize(nil)
	hoverOptions, ok := initialized.Capabilities.HoverProvider.Value.(lsp318.HoverOptions)
	if !ok || hoverOptions.WorkDoneProgress == nil || !*hoverOptions.WorkDoneProgress {
		t.Fatalf("hoverProvider = %#v, want HoverOptions with workDoneProgress true", initialized.Capabilities.HoverProvider.Value)
	}

	bareManager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager bare: %v", err)
	}
	bareHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := bareManager.Register(srv); registerErr != nil {
			t.Fatalf("Register bare: %v", registerErr)
		}
	})
	bareInitialized := bareHarness.initialize(nil)
	if bareInitialized.Capabilities.HoverProvider.Value != true {
		t.Fatalf("bare hoverProvider = %#v, want true", bareInitialized.Capabilities.HoverProvider.Value)
	}

	const uri = "file:///workspace/main.tiny"
	badRange := &lsp318.Range{
		Start: lsp318.Position{Line: 9, Character: 0},
		End:   lsp318.Position{Line: 9, Character: 1},
	}
	invalidProvider := providerFunc(func(context.Context, *document.Snapshot, lsp318.HoverParams) (protocol.Nullable[lsp318.Hover], error) {
		return protocol.Some(lsp318.Hover{
			Contents: lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
				Kind:  lsp318.MarkupKindPlainText,
				Value: "tiny",
			}),
			Range: badRange,
		}), nil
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
	invalidHarness.didOpen(uri, 1, "tiny\n")
	if _, failure := invalidHarness.hoverMessage(uri, 0, 1); failure == nil || failure.Code != -32603 {
		t.Fatalf("invalid range failure = %+v, want internal error (-32603)", failure)
	}
}

func TestHoverContentFormattingHelpers(t *testing.T) {
	capsWith := func(formats ...lsp318.MarkupKind) lsp318.ClientCapabilities {
		return lsp318.ClientCapabilities{
			TextDocument: &lsp318.TextDocumentClientCapabilities{
				Hover: &lsp318.HoverClientCapabilities{ContentFormat: formats},
			},
		}
	}
	if kind := PreferredMarkupKind(capsWith(lsp318.MarkupKindPlainText, lsp318.MarkupKindMarkdown)); kind != lsp318.MarkupKindMarkdown {
		t.Fatalf("PreferredMarkupKind with markdown offered = %q, want markdown", kind)
	}
	if kind := PreferredMarkupKind(capsWith(lsp318.MarkupKindPlainText)); kind != lsp318.MarkupKindPlainText {
		t.Fatalf("PreferredMarkupKind plaintext = %q, want plaintext", kind)
	}
	if kind := PreferredMarkupKind(lsp318.ClientCapabilities{}); kind != lsp318.MarkupKindPlainText {
		t.Fatalf("PreferredMarkupKind empty = %q, want plaintext", kind)
	}
	content := MarkupContent(capsWith(lsp318.MarkupKindMarkdown), "value")
	if content.Kind != lsp318.MarkupKindMarkdown || content.Value != "value" {
		t.Fatalf("MarkupContent = %+v, want markdown value", content)
	}

	marked := lsp318.NewMarkedStringFromString("`tiny`")
	shapedMarkdown, field, err := shapeContents(lsp318.NewHoverContentsFromMarkedString(marked), lsp318.MarkupKindMarkdown)
	if err != nil || field != "" {
		t.Fatalf("shape MarkedString markdown error = %q %v", field, err)
	}
	if value, ok := shapedMarkdown.Value.(lsp318.MarkedString); !ok || value.Value != "`tiny`" { //nolint:staticcheck // MarkedString remains a HoverContents variant.
		t.Fatalf("shaped markdown MarkedString = %#v, want preserved", shapedMarkdown.Value)
	}
	shapedPlain, field, err := shapeContents(lsp318.NewHoverContentsFromMarkedString(marked), lsp318.MarkupKindPlainText)
	if err != nil || field != "" {
		t.Fatalf("shape MarkedString plaintext error = %q %v", field, err)
	}
	plainContent, ok := shapedPlain.Value.(lsp318.MarkupContent)
	if !ok || plainContent.Kind != lsp318.MarkupKindPlainText || plainContent.Value != "`tiny`" {
		t.Fatalf("shaped plaintext MarkedString = %#v, want MarkupContent plaintext", shapedPlain.Value)
	}

	listMarked := lsp318.NewHoverContentsFromSliceMarkedString([]lsp318.MarkedString{ //nolint:staticcheck // MarkedString remains a HoverContents variant.
		lsp318.NewMarkedStringFromString("one"),
		lsp318.NewMarkedStringFromMarkedStringWithLanguage(lsp318.MarkedStringWithLanguage{Language: "txt", Value: "two"}), //nolint:staticcheck // MarkedStringWithLanguage remains a MarkedString variant.
	})
	shapedList, field, err := shapeContents(listMarked, lsp318.MarkupKindPlainText)
	if err != nil || field != "" {
		t.Fatalf("shape MarkedString list error = %q %v", field, err)
	}
	listContent, ok := shapedList.Value.(lsp318.MarkupContent)
	if !ok || listContent.Value != "one\ntwo" {
		t.Fatalf("shaped MarkedString list = %#v, want joined plaintext", shapedList.Value)
	}

	if _, contentField, contentErr := shapeContents(lsp318.HoverContents{}, lsp318.MarkupKindPlainText); contentErr == nil || contentField != "contents" || !errors.Is(contentErr, ErrInvalidHover) {
		t.Fatalf("empty contents error = %q %v, want contents ErrInvalidHover", contentField, contentErr)
	}
	if _, contentField, contentErr := shapeContents(lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
		Kind:  lsp318.MarkupKind("bogus"),
		Value: "invalid",
	}), lsp318.MarkupKindPlainText); contentErr == nil || contentField != "contents" || !errors.Is(contentErr, ErrInvalidHover) {
		t.Fatalf("invalid markup kind error = %q %v, want contents ErrInvalidHover", contentField, contentErr)
	}

	parsedURI, err := document.ParseURI("file:///workspace/main.tiny")
	if err != nil {
		t.Fatalf("ParseURI: %v", err)
	}
	snapshot, err := document.NewSnapshot(parsedURI, 1, "tiny\n", lsp318.PositionEncodingKindUTF16)
	if err != nil {
		t.Fatalf("NewSnapshot: %v", err)
	}
	badRange := &lsp318.Range{
		Start: lsp318.Position{Line: 5, Character: 0},
		End:   lsp318.Position{Line: 5, Character: 1},
	}
	_, shapeErr := shapeHover(snapshot, lsp318.ClientCapabilities{}, lsp318.Hover{
		Contents: lsp318.NewHoverContentsFromMarkupContent(lsp318.MarkupContent{
			Kind:  lsp318.MarkupKindPlainText,
			Value: "tiny",
		}),
		Range: badRange,
	})
	if !errors.Is(shapeErr, ErrInvalidHover) || !errors.Is(shapeErr, document.ErrInvalidRange) {
		t.Fatalf("shapeHover invalid range error = %v, want ErrInvalidHover and document.ErrInvalidRange", shapeErr)
	}
	if _, isValidationErr := errors.AsType[*ValidationError](shapeErr); !isValidationErr {
		t.Fatalf("shapeHover invalid range error = %T %v, want *ValidationError", shapeErr, shapeErr)
	}
}
