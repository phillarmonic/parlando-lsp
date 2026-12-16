package navigation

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
	srv, err := server.New(server.Options{Name: "navigation-test"})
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

func (h *testHarness) locationMessage(method, uri string, line, character uint32) (map[string]jsontext.Value, *rpcFailure) {
	h.client.t.Helper()
	params := mustJSON(h.client.t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": line, "character": character},
	})
	return h.client.requestMessage(method, params)
}

func (h *testHarness) referencesMessage(uri string, line, character uint32, includeDeclaration bool) (map[string]jsontext.Value, *rpcFailure) {
	h.client.t.Helper()
	params := mustJSON(h.client.t, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": line, "character": character},
		"context":      map[string]any{"includeDeclaration": includeDeclaration},
	})
	return h.client.requestMessage(lsp318.TextDocumentReferences.Method(), params)
}

type definitionProviderFunc func(context.Context, *document.Snapshot, lsp318.DefinitionParams) (protocol.Nullable[Result], error)

func (f definitionProviderFunc) Definition(ctx context.Context, snapshot *document.Snapshot, params lsp318.DefinitionParams) (protocol.Nullable[Result], error) {
	return f(ctx, snapshot, params)
}

type declarationProviderFunc func(context.Context, *document.Snapshot, lsp318.DeclarationParams) (protocol.Nullable[Result], error)

func (f declarationProviderFunc) Declaration(ctx context.Context, snapshot *document.Snapshot, params lsp318.DeclarationParams) (protocol.Nullable[Result], error) {
	return f(ctx, snapshot, params)
}

type typeDefinitionProviderFunc func(context.Context, *document.Snapshot, lsp318.TypeDefinitionParams) (protocol.Nullable[Result], error)

func (f typeDefinitionProviderFunc) TypeDefinition(ctx context.Context, snapshot *document.Snapshot, params lsp318.TypeDefinitionParams) (protocol.Nullable[Result], error) {
	return f(ctx, snapshot, params)
}

type implementationProviderFunc func(context.Context, *document.Snapshot, lsp318.ImplementationParams) (protocol.Nullable[Result], error)

func (f implementationProviderFunc) Implementation(ctx context.Context, snapshot *document.Snapshot, params lsp318.ImplementationParams) (protocol.Nullable[Result], error) {
	return f(ctx, snapshot, params)
}

type referencesProviderFunc func(context.Context, *document.Snapshot, lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error)

func (f referencesProviderFunc) References(ctx context.Context, snapshot *document.Snapshot, params lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error) {
	return f(ctx, snapshot, params)
}

type partialNavigationProvider struct {
	definition definitionProviderFunc
	references referencesProviderFunc
}

func (p partialNavigationProvider) Definition(ctx context.Context, snapshot *document.Snapshot, params lsp318.DefinitionParams) (protocol.Nullable[Result], error) {
	return p.definition(ctx, snapshot, params)
}

func (p partialNavigationProvider) References(ctx context.Context, snapshot *document.Snapshot, params lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error) {
	return p.references(ctx, snapshot, params)
}

type fullNavigationProvider struct {
	definition     definitionProviderFunc
	declaration    declarationProviderFunc
	typeDefinition typeDefinitionProviderFunc
	implementation implementationProviderFunc
	references     referencesProviderFunc
}

func (p fullNavigationProvider) Definition(ctx context.Context, snapshot *document.Snapshot, params lsp318.DefinitionParams) (protocol.Nullable[Result], error) {
	return p.definition(ctx, snapshot, params)
}

func (p fullNavigationProvider) Declaration(ctx context.Context, snapshot *document.Snapshot, params lsp318.DeclarationParams) (protocol.Nullable[Result], error) {
	return p.declaration(ctx, snapshot, params)
}

func (p fullNavigationProvider) TypeDefinition(ctx context.Context, snapshot *document.Snapshot, params lsp318.TypeDefinitionParams) (protocol.Nullable[Result], error) {
	return p.typeDefinition(ctx, snapshot, params)
}

func (p fullNavigationProvider) Implementation(ctx context.Context, snapshot *document.Snapshot, params lsp318.ImplementationParams) (protocol.Nullable[Result], error) {
	return p.implementation(ctx, snapshot, params)
}

func (p fullNavigationProvider) References(ctx context.Context, snapshot *document.Snapshot, params lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error) {
	return p.references(ctx, snapshot, params)
}

func TestNavigationCapabilitiesOnlyRegisteredMethods(t *testing.T) {
	if _, err := NewManager(nil, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(nil) error = %v, want ErrInvalidProvider", err)
	}
	if _, err := NewManager(struct{}{}, Options{}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("NewManager(empty) error = %v, want ErrInvalidProvider", err)
	}

	const uri = "file:///workspace/main.tiny"
	definition := definitionProviderFunc(func(ctx context.Context, snapshot *document.Snapshot, params lsp318.DefinitionParams) (protocol.Nullable[Result], error) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return protocol.NullOf[Result](), ctxErr
		}
		if snapshot.Text() != "fn tiny\n" || params.Position.Line != 0 {
			t.Fatalf("provider input = %q %+v, want fn tiny at line 0", snapshot.Text(), params.Position)
		}
		return protocol.Some(Result{Locations: []lsp318.Location{{
			URI:   uri,
			Range: lsp318.Range{Start: lsp318.Position{Line: 0, Character: 1}, End: lsp318.Position{Line: 0, Character: 3}},
		}}}), nil
	})
	references := referencesProviderFunc(func(context.Context, *document.Snapshot, lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error) {
		return protocol.Some([]lsp318.Location{}), nil
	})
	workDone := true
	manager, err := NewManager(partialNavigationProvider{definition: definition, references: references}, Options{WorkDoneProgress: &workDone})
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
	if registrationErr.Feature != Feature || registrationErr.Method != lsp318.TextDocumentDefinition.Method() {
		t.Fatalf("registration error = %+v, want feature navigation and method %s", registrationErr, lsp318.TextDocumentDefinition.Method())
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
	capabilities := initialized.Capabilities
	if capabilities.DefinitionProvider.IsZero() {
		t.Fatal("definitionProvider missing for registered Definition method")
	}
	definitionOptions, ok := capabilities.DefinitionProvider.Value.(lsp318.DefinitionOptions)
	if !ok || definitionOptions.WorkDoneProgress == nil || !*definitionOptions.WorkDoneProgress {
		t.Fatalf("definitionProvider = %#v, want DefinitionOptions with workDoneProgress true", capabilities.DefinitionProvider.Value)
	}
	if capabilities.ReferencesProvider.IsZero() {
		t.Fatal("referencesProvider missing for registered References method")
	}
	referenceOptions, ok := capabilities.ReferencesProvider.Value.(lsp318.ReferenceOptions)
	if !ok || referenceOptions.WorkDoneProgress == nil || !*referenceOptions.WorkDoneProgress {
		t.Fatalf("referencesProvider = %#v, want ReferenceOptions with workDoneProgress true", capabilities.ReferencesProvider.Value)
	}
	if !capabilities.DeclarationProvider.IsZero() || !capabilities.TypeDefinitionProvider.IsZero() || !capabilities.ImplementationProvider.IsZero() {
		t.Fatalf("unregistered capabilities were advertised: declaration=%#v typeDefinition=%#v implementation=%#v",
			capabilities.DeclarationProvider.Value, capabilities.TypeDefinitionProvider.Value, capabilities.ImplementationProvider.Value)
	}

	h.didOpen(uri, 1, "fn tiny\n")
	if _, failure := h.locationMessage(lsp318.TextDocumentDeclaration.Method(), uri, 0, 1); failure == nil || failure.Code != -32601 {
		t.Fatalf("unregistered declaration failure = %+v, want method not found (-32601)", failure)
	}
	response, failure := h.locationMessage(lsp318.TextDocumentDefinition.Method(), uri, 0, 1)
	if failure != nil {
		t.Fatalf("definition request failed: %+v", failure)
	}
	if _, present := response["result"]; !present {
		t.Fatalf("definition response = %s, want result field", mustJSON(t, response))
	}

	bareManager, err := NewManager(partialNavigationProvider{definition: definition, references: references}, Options{})
	if err != nil {
		t.Fatalf("NewManager bare: %v", err)
	}
	bareHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := bareManager.Register(srv); registerErr != nil {
			t.Fatalf("Register bare: %v", registerErr)
		}
	})
	bareInitialized := bareHarness.initialize(nil)
	if bareInitialized.Capabilities.DefinitionProvider.Value != true || bareInitialized.Capabilities.ReferencesProvider.Value != true {
		t.Fatalf("bare capabilities = definition %#v references %#v, want true",
			bareInitialized.Capabilities.DefinitionProvider.Value, bareInitialized.Capabilities.ReferencesProvider.Value)
	}
}

func TestNavigationAllMethodsAndLinkShaping(t *testing.T) {
	const mainURI = "file:///workspace/main.tiny"
	const otherURI = "file:///workspace/other.tiny"
	originRange := lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}}
	targetRange := lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 5}}
	selectionRange := lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 3}}
	linkResult := Result{Links: []lsp318.LocationLink{{
		OriginSelectionRange: &originRange,
		TargetURI:            otherURI,
		TargetRange:          targetRange,
		TargetSelectionRange: selectionRange,
	}}}
	locationResult := Result{Locations: []lsp318.Location{{
		URI:   otherURI,
		Range: targetRange,
	}}}
	var captureMu sync.Mutex
	var capturedReferences []bool
	provider := fullNavigationProvider{
		definition: func(context.Context, *document.Snapshot, lsp318.DefinitionParams) (protocol.Nullable[Result], error) {
			return protocol.Some(linkResult), nil
		},
		declaration: func(context.Context, *document.Snapshot, lsp318.DeclarationParams) (protocol.Nullable[Result], error) {
			return protocol.Some(linkResult), nil
		},
		typeDefinition: func(context.Context, *document.Snapshot, lsp318.TypeDefinitionParams) (protocol.Nullable[Result], error) {
			return protocol.Some(linkResult), nil
		},
		implementation: func(context.Context, *document.Snapshot, lsp318.ImplementationParams) (protocol.Nullable[Result], error) {
			return protocol.Some(locationResult), nil
		},
		references: func(_ context.Context, snapshot *document.Snapshot, params lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error) {
			captureMu.Lock()
			capturedReferences = append(capturedReferences, params.Context.IncludeDeclaration)
			captureMu.Unlock()
			if snapshot.Text() != "tiny\n" {
				t.Fatalf("references snapshot text = %q, want tiny", snapshot.Text())
			}
			locations := []lsp318.Location{{URI: mainURI, Range: originRange}}
			if params.Context.IncludeDeclaration {
				locations = append(locations, lsp318.Location{URI: otherURI, Range: targetRange})
			}
			return protocol.Some(locations), nil
		},
	}
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h := startHarness(t, func(srv *server.Server) {
		if registerErr := manager.Register(srv); registerErr != nil {
			t.Fatalf("Register: %v", registerErr)
		}
	})
	initialized := h.initialize(jsontext.Value(`{
		"textDocument": {
			"definition": {"linkSupport": true},
			"declaration": {"linkSupport": false},
			"typeDefinition": {"linkSupport": true},
			"implementation": {"linkSupport": false}
		}
	}`))
	caps := initialized.Capabilities
	if caps.DefinitionProvider.Value != true || caps.DeclarationProvider.Value != true ||
		caps.TypeDefinitionProvider.Value != true || caps.ImplementationProvider.Value != true ||
		caps.ReferencesProvider.Value != true {
		t.Fatalf("all-method capabilities = %#v", caps)
	}
	h.didOpen(mainURI, 1, "tiny\n")
	h.didOpen(otherURI, 1, "other\n")

	definition, failure := h.client.request(lsp318.TextDocumentDefinition.Method(), mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": mainURI},
		"position":     map[string]any{"line": 0, "character": 1},
	}))
	if failure != nil {
		t.Fatalf("definition failed: %+v", failure)
	}
	var definitionResult lsp318.TextDocumentDefinitionResult
	if decodeErr := json.Unmarshal(definition, &definitionResult); decodeErr != nil {
		t.Fatalf("decode definition result: %v", decodeErr)
	}
	links, ok := definitionResult.Value.([]lsp318.DefinitionLink)
	if !ok || len(links) != 1 {
		t.Fatalf("definition result = %#v, want one DefinitionLink", definitionResult.Value)
	}
	if links[0].TargetURI != otherURI || links[0].TargetRange != targetRange || links[0].TargetSelectionRange != selectionRange {
		t.Fatalf("definition link = %+v, want target selection range preserved", links[0])
	}
	if links[0].OriginSelectionRange == nil || *links[0].OriginSelectionRange != originRange {
		t.Fatalf("definition originSelectionRange = %v, want %+v", links[0].OriginSelectionRange, originRange)
	}
	declaration, failure := h.client.request(lsp318.TextDocumentDeclaration.Method(), mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": mainURI},
		"position":     map[string]any{"line": 0, "character": 1},
	}))
	if failure != nil {
		t.Fatalf("declaration failed: %+v", failure)
	}
	var declarationResult lsp318.TextDocumentDeclarationResult
	if decodeErr := json.Unmarshal(declaration, &declarationResult); decodeErr != nil {
		t.Fatalf("decode declaration result: %v", decodeErr)
	}
	declarationValue, ok := declarationResult.Value.(lsp318.Declaration)
	if !ok {
		t.Fatalf("declaration result = %T, want Declaration", declarationResult.Value)
	}
	declarationLocations, ok := declarationValue.Value.([]lsp318.Location)
	if !ok || len(declarationLocations) != 1 {
		t.Fatalf("declaration locations = %#v, want one Location", declarationValue.Value)
	}
	if declarationLocations[0].URI != otherURI || declarationLocations[0].Range != selectionRange {
		t.Fatalf("declaration fallback location = %+v, want target selection range %+v", declarationLocations[0], selectionRange)
	}

	typeDefinition, failure := h.client.request(lsp318.TextDocumentTypeDefinition.Method(), mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": mainURI},
		"position":     map[string]any{"line": 0, "character": 1},
	}))
	if failure != nil {
		t.Fatalf("typeDefinition failed: %+v", failure)
	}
	var typeDefinitionResult lsp318.TextDocumentTypeDefinitionResult
	if decodeErr := json.Unmarshal(typeDefinition, &typeDefinitionResult); decodeErr != nil {
		t.Fatalf("decode typeDefinition result: %v", decodeErr)
	}
	if _, hasLinks := typeDefinitionResult.Value.([]lsp318.DefinitionLink); !hasLinks {
		t.Fatalf("typeDefinition result = %T, want []DefinitionLink", typeDefinitionResult.Value)
	}

	implementation, failure := h.client.request(lsp318.TextDocumentImplementation.Method(), mustJSON(t, map[string]any{
		"textDocument": map[string]any{"uri": mainURI},
		"position":     map[string]any{"line": 0, "character": 1},
	}))
	if failure != nil {
		t.Fatalf("implementation failed: %+v", failure)
	}
	var implementationResult lsp318.TextDocumentImplementationResult
	if decodeErr := json.Unmarshal(implementation, &implementationResult); decodeErr != nil {
		t.Fatalf("decode implementation result: %v", decodeErr)
	}
	implementationValue, ok := implementationResult.Value.(lsp318.Definition)
	if !ok {
		t.Fatalf("implementation result = %T, want Definition", implementationResult.Value)
	}
	implementationLocations, ok := implementationValue.Value.([]lsp318.Location)
	if !ok || len(implementationLocations) != 1 || implementationLocations[0].Range != targetRange {
		t.Fatalf("implementation locations = %#v, want provided Location range preserved", implementationValue.Value)
	}

	referencesAll, failure := h.referencesMessage(mainURI, 0, 1, true)
	if failure != nil {
		t.Fatalf("references includeDeclaration=true failed: %+v", failure)
	}
	var allLocations []lsp318.Location
	if decodeErr := json.Unmarshal(referencesAll["result"], &allLocations); decodeErr != nil {
		t.Fatalf("decode references result: %v", decodeErr)
	}
	if len(allLocations) != 2 {
		t.Fatalf("references includeDeclaration=true count = %d, want 2", len(allLocations))
	}
	referencesWithout, failure := h.referencesMessage(mainURI, 0, 1, false)
	if failure != nil {
		t.Fatalf("references includeDeclaration=false failed: %+v", failure)
	}
	var filteredLocations []lsp318.Location
	if decodeErr := json.Unmarshal(referencesWithout["result"], &filteredLocations); decodeErr != nil {
		t.Fatalf("decode filtered references result: %v", decodeErr)
	}
	if len(filteredLocations) != 1 {
		t.Fatalf("references includeDeclaration=false count = %d, want 1", len(filteredLocations))
	}
	captureMu.Lock()
	gotReferences := append([]bool(nil), capturedReferences...)
	captureMu.Unlock()
	if len(gotReferences) != 2 || !gotReferences[0] || gotReferences[1] {
		t.Fatalf("captured includeDeclaration = %v, want [true false]", gotReferences)
	}
}

func TestNavigationNullAnswersAndValidationErrors(t *testing.T) {
	const uri = "file:///workspace/main.tiny"
	nullProvider := partialNavigationProvider{
		definition: func(context.Context, *document.Snapshot, lsp318.DefinitionParams) (protocol.Nullable[Result], error) {
			return protocol.NullOf[Result](), nil
		},
		references: func(context.Context, *document.Snapshot, lsp318.ReferenceParams) (protocol.Nullable[[]lsp318.Location], error) {
			return protocol.NullOf[[]lsp318.Location](), nil
		},
	}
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
	for _, test := range []struct {
		call func() (map[string]jsontext.Value, *rpcFailure)
		name string
	}{
		{
			name: "definition",
			call: func() (map[string]jsontext.Value, *rpcFailure) {
				return nullHarness.locationMessage(lsp318.TextDocumentDefinition.Method(), uri, 0, 1)
			},
		},
		{
			name: "references",
			call: func() (map[string]jsontext.Value, *rpcFailure) {
				return nullHarness.referencesMessage(uri, 0, 1, true)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, failure := test.call()
			if failure != nil {
				t.Fatalf("null %s failed: %+v", test.name, failure)
			}
			result, present := response["result"]
			if !present {
				t.Fatalf("null %s response omitted result field", test.name)
			}
			if string(bytes.TrimSpace(result)) != "null" {
				t.Fatalf("null %s result = %s, want JSON null", test.name, result)
			}
		})
	}

	parsedURI, parseErr := document.ParseURI(uri)
	if parseErr != nil {
		t.Fatalf("ParseURI: %v", parseErr)
	}
	snapshot, snapErr := document.NewSnapshot(parsedURI, 1, "tiny\n", lsp318.PositionEncodingKindUTF16)
	if snapErr != nil {
		t.Fatalf("NewSnapshot: %v", snapErr)
	}
	badRange := lsp318.Range{Start: lsp318.Position{Line: 9, Character: 0}, End: lsp318.Position{Line: 9, Character: 1}}
	goodRange := lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 4}}
	badSelection := lsp318.Range{Start: lsp318.Position{Line: 0, Character: 0}, End: lsp318.Position{Line: 0, Character: 8}}

	for _, test := range []struct {
		want   error
		name   string
		field  string
		result Result
	}{
		{
			name:   "location out of document",
			result: Result{Locations: []lsp318.Location{{URI: uri, Range: badRange}}},
			want:   ErrInvalidLocation,
			field:  "locations[0]",
		},
		{
			name: "link target selection outside target range",
			result: Result{Links: []lsp318.LocationLink{{
				TargetURI:            uri,
				TargetRange:          goodRange,
				TargetSelectionRange: badSelection,
			}}},
			want:  ErrInvalidLocation,
			field: "links[0]",
		},
		{
			name: "link origin range out of document",
			result: Result{Links: []lsp318.LocationLink{{
				OriginSelectionRange: &badRange,
				TargetURI:            uri,
				TargetRange:          goodRange,
				TargetSelectionRange: goodRange,
			}}},
			want:  ErrInvalidLocation,
			field: "links[0]",
		},
		{
			name: "invalid target URI",
			result: Result{Links: []lsp318.LocationLink{{
				TargetURI:            "://bad",
				TargetRange:          goodRange,
				TargetSelectionRange: goodRange,
			}}},
			want:  ErrInvalidLocation,
			field: "links[0]",
		},
		{
			name:   "both locations and links",
			result: Result{Locations: []lsp318.Location{{URI: uri, Range: goodRange}}, Links: []lsp318.LocationLink{{TargetURI: uri, TargetRange: goodRange, TargetSelectionRange: goodRange}}},
			want:   ErrInvalidResult,
			field:  "result",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, prepareErr := prepareResult(snapshot, nil, lsp318.ClientCapabilities{}, linkDefinition, test.result)
			if prepareErr == nil {
				t.Fatal("prepareResult succeeded, want validation error")
			}
			if !errors.Is(prepareErr, ErrInvalidNavigation) || !errors.Is(prepareErr, test.want) {
				t.Fatalf("prepareResult error = %v, want ErrInvalidNavigation and %v", prepareErr, test.want)
			}
			validationErr, isValidationErr := errors.AsType[*ValidationError](prepareErr)
			if !isValidationErr || validationErr.Field != test.field {
				t.Fatalf("validation error = %#v, want field %q", validationErr, test.field)
			}
		})
	}
	if _, prepareErr := prepareResult(snapshot, nil, lsp318.ClientCapabilities{}, linkDefinition, Result{
		Locations: []lsp318.Location{{URI: uri, Range: badRange}},
	}); !errors.Is(prepareErr, document.ErrInvalidRange) {
		t.Fatalf("invalid location error = %v, want document.ErrInvalidRange", prepareErr)
	}

	badProvider := definitionProviderFunc(func(context.Context, *document.Snapshot, lsp318.DefinitionParams) (protocol.Nullable[Result], error) {
		return protocol.Some(Result{Locations: []lsp318.Location{{URI: uri, Range: badRange}}}), nil
	})
	badManager, err := NewManager(badProvider, Options{})
	if err != nil {
		t.Fatalf("NewManager bad: %v", err)
	}
	badHarness := startHarness(t, func(srv *server.Server) {
		if registerErr := badManager.Register(srv); registerErr != nil {
			t.Fatalf("Register bad: %v", registerErr)
		}
	})
	badHarness.initialize(nil)
	badHarness.didOpen(uri, 1, "tiny\n")
	if _, failure := badHarness.locationMessage(lsp318.TextDocumentDefinition.Method(), uri, 0, 1); failure == nil || failure.Code != -32603 {
		t.Fatalf("invalid location failure = %+v, want internal error (-32603)", failure)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	var nilSession *server.Session
	if _, cancelErr := managerForProvider(t, badProvider).handleDefinition(cancelCtx, nilSession, lsp318.DefinitionParams{}); !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("cancelled definition error = %v, want context.Canceled", cancelErr)
	}
	if _, sessionErr := managerForProvider(t, badProvider).handleDefinition(context.Background(), nilSession, lsp318.DefinitionParams{}); !errors.Is(sessionErr, ErrInvalidSession) {
		t.Fatalf("nil session definition error = %v, want ErrInvalidSession", sessionErr)
	}
}

func managerForProvider(t *testing.T, provider any) *Manager {
	t.Helper()
	manager, err := NewManager(provider, Options{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return manager
}
