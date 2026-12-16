package diagnostics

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

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

type capturedMessage struct {
	Method string
	ID     jsontext.Value
	Params jsontext.Value
}

type rpcFailure struct {
	Message string `json:"message"`
	Code    int    `json:"code"`
}

type testClient struct {
	conn          net.Conn
	t             *testing.T
	reader        *bufio.Reader
	onServerCall  func(method string, params jsontext.Value) (jsontext.Value, error)
	notifications []capturedMessage
	serverCalls   []capturedMessage
	nextID        int
	mu            sync.Mutex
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
	requestJSON, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
	if err != nil {
		c.t.Fatalf("marshal notification: %v", err)
	}
	c.writeFrame(requestJSON)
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
		if methodRaw, hasMethod := message["method"]; hasMethod {
			methodName := decodeJSONString(c.t, methodRaw)
			if idRaw, hasID := message["id"]; hasID {
				capture := capturedMessage{Method: methodName, ID: idRaw, Params: message["params"]}
				c.serverCalls = append(c.serverCalls, capture)
				result := jsontext.Value("null")
				var callErr error
				if c.onServerCall != nil {
					result, callErr = c.onServerCall(methodName, message["params"])
				}
				if callErr != nil {
					c.writeServerError(idRaw, callErr)
					continue
				}
				c.writeServerResult(idRaw, result)
				continue
			}
			c.notifications = append(c.notifications, capturedMessage{Method: methodName, Params: message["params"]})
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

func (c *testClient) writeServerError(id jsontext.Value, callErr error) {
	c.t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    -32603,
			"message": callErr.Error(),
		},
	})
	if err != nil {
		c.t.Fatalf("marshal server error response: %v", err)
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

func decodeJSONString(t *testing.T, raw jsontext.Value) string {
	t.Helper()
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("decode string %s: %v", raw, err)
	}
	return value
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
	srv, err := server.New(server.Options{Name: "diagnostics-test"})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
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

func (h *testHarness) didChangeFull(uri string, version int32, text string) {
	h.client.t.Helper()
	params := mustJSON(h.client.t, map[string]any{
		"textDocument": map[string]any{
			"uri":     uri,
			"version": version,
		},
		"contentChanges": []any{map[string]any{"text": text}},
	})
	h.client.notify("textDocument/didChange", params)
}
