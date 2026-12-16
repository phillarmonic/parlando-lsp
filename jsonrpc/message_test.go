package jsonrpc

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"github.com/concertalis/jsonetto"
)

func TestMessageRoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		wire        string
		id          string
		method      string
		params      string
		result      string
		errMessage  string
		errData     string
		unknownKey  string
		unknownJSON string
		errCode     ErrorCode
		kind        MessageKind
	}{
		{
			name:        "request with string id and unknown member",
			wire:        `{"jsonrpc":"2.0","id":"req-1","method":"workspace/ping","params":{"value":1},"vendor":{"flag":true}}`,
			kind:        KindRequest,
			id:          `"req-1"`,
			method:      "workspace/ping",
			params:      `{"value":1}`,
			unknownKey:  "vendor",
			unknownJSON: `{"flag":true}`,
		},
		{
			name:   "request with numeric id lexeme",
			wire:   `{"jsonrpc":"2.0","id":9007199254740993,"method":"$/ping","params":[1,2]}`,
			kind:   KindRequest,
			id:     `9007199254740993`,
			method: "$/ping",
			params: `[1,2]`,
		},
		{
			name:   "notification without params",
			wire:   `{"jsonrpc":"2.0","method":"initialized","trace":null}`,
			kind:   KindNotification,
			method: "initialized",

			unknownKey:  "trace",
			unknownJSON: `null`,
		},
		{
			name:        "notification with array params",
			wire:        `{"jsonrpc":"2.0","method":"custom/notify","params":["a",2],"extra":{}}`,
			kind:        KindNotification,
			method:      "custom/notify",
			params:      `["a",2]`,
			unknownKey:  "extra",
			unknownJSON: `{}`,
		},
		{
			name:        "success response with null result and unknown member",
			wire:        `{"jsonrpc":"2.0","id":7,"result":null,"serverNote":"kept"}`,
			kind:        KindResponse,
			id:          `7`,
			result:      `null`,
			unknownKey:  "serverNote",
			unknownJSON: `"kept"`,
		},
		{
			name:        "success response with object result",
			wire:        `{"jsonrpc":"2.0","id":"abc","result":{"ok":true},"nested":{"x":1.50}}`,
			kind:        KindResponse,
			id:          `"abc"`,
			result:      `{"ok":true}`,
			unknownKey:  "nested",
			unknownJSON: `{"x":1.50}`,
		},
		{
			name:        "error response with data",
			wire:        `{"jsonrpc":"2.0","id":3,"error":{"code":-32803,"message":"failed","data":{"reason":"busy"}},"traceId":"t-1"}`,
			kind:        KindResponse,
			id:          `3`,
			errCode:     RequestFailed,
			errMessage:  "failed",
			errData:     `{"reason":"busy"}`,
			unknownKey:  "traceId",
			unknownJSON: `"t-1"`,
		},
		{
			name:       "error response with null id",
			wire:       `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"parse error"}}`,
			kind:       KindResponse,
			id:         `null`,
			errCode:    ParseError,
			errMessage: "parse error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			msg, err := DecodeMessage([]byte(tc.wire))
			if err != nil {
				t.Fatalf("DecodeMessage() error = %v", err)
			}
			if msg.Kind != tc.kind {
				t.Fatalf("Kind = %v, want %v", msg.Kind, tc.kind)
			}
			if got := string(msg.ID.Raw()); got != tc.id {
				t.Fatalf("ID.Raw() = %q, want %q", got, tc.id)
			}
			if msg.Method != tc.method {
				t.Fatalf("Method = %q, want %q", msg.Method, tc.method)
			}
			if tc.params == "" {
				if msg.Params != nil {
					t.Fatalf("Params = %s, want absent", msg.Params)
				}
			} else if !jsonEqual(t, msg.Params, []byte(tc.params)) {
				t.Fatalf("Params = %s, want %s", msg.Params, tc.params)
			}
			if tc.result == "" {
				if msg.Result != nil {
					t.Fatalf("Result = %s, want absent", msg.Result)
				}
			} else if !jsonEqual(t, msg.Result, []byte(tc.result)) {
				t.Fatalf("Result = %s, want %s", msg.Result, tc.result)
			}
			if msg.Error == nil {
				if tc.errCode != 0 {
					t.Fatal("Error = nil, want error")
				}
			} else {
				if msg.Error.Code != tc.errCode {
					t.Fatalf("Error.Code = %d, want %d", msg.Error.Code, tc.errCode)
				}
				if msg.Error.Message != tc.errMessage {
					t.Fatalf("Error.Message = %q, want %q", msg.Error.Message, tc.errMessage)
				}
				if tc.errData == "" {
					if msg.Error.Data != nil {
						t.Fatalf("Error.Data = %s, want absent", msg.Error.Data)
					}
				} else if !jsonEqual(t, msg.Error.Data, []byte(tc.errData)) {
					t.Fatalf("Error.Data = %s, want %s", msg.Error.Data, tc.errData)
				}
			}
			if tc.unknownKey != "" {
				if msg.Extra == nil {
					t.Fatal("Extra = nil, want unknown member")
				}
				raw, ok := msg.Extra.Get(tc.unknownKey)
				if !ok {
					t.Fatalf("Extra missing %q", tc.unknownKey)
				}
				if !jsonEqual(t, raw, []byte(tc.unknownJSON)) {
					t.Fatalf("Extra[%q] = %s, want %s", tc.unknownKey, raw, tc.unknownJSON)
				}
			} else if msg.Extra != nil {
				t.Fatalf("Extra = %v, want nil", msg.Extra)
			}

			encoded, err := EncodeMessage(msg)
			if err != nil {
				t.Fatalf("EncodeMessage() error = %v", err)
			}
			if !jsonEqual(t, encoded, []byte(tc.wire)) {
				t.Fatalf("EncodeMessage() = %s, want wire-equivalent to %s", encoded, tc.wire)
			}
			if tc.unknownKey != "" && !bytes.Contains(encoded, []byte(tc.unknownKey)) {
				t.Fatalf("EncodeMessage() = %s, want unknown member %q preserved", encoded, tc.unknownKey)
			}

			// Round-trip through encoding/json/v2 directly, which drives the
			// Jsonetto-backed MarshalJSONTo and UnmarshalJSONFrom methods.
			viaV2, err := json.Marshal(msg)
			if err != nil {
				t.Fatalf("json.Marshal() error = %v", err)
			}
			if string(viaV2) != string(encoded) {
				t.Fatalf("json.Marshal() = %s, EncodeMessage() = %s", viaV2, encoded)
			}
			var decodedMsg Message
			if err := json.Unmarshal([]byte(tc.wire), &decodedMsg); err != nil {
				t.Fatalf("json.Unmarshal() error = %v", err)
			}
			if !decodedMsg.ID.Equal(msg.ID) {
				t.Fatalf("json.Unmarshal() ID = %s, want %s", decodedMsg.ID.Raw(), msg.ID.Raw())
			}
		})
	}
}

func TestDecodeMessagePreservesSourceMemberOrder(t *testing.T) {
	t.Parallel()

	wire := []byte(`{"method":"m","z":1,"jsonrpc":"2.0","a":2,"id":"x","params":{}}`)
	msg, err := DecodeMessage(wire)
	if err != nil {
		t.Fatalf("DecodeMessage() error = %v", err)
	}
	encoded, err := EncodeMessage(msg)
	if err != nil {
		t.Fatalf("EncodeMessage() error = %v", err)
	}
	want := `{"method":"m","z":1,"jsonrpc":"2.0","a":2,"id":"x","params":{}}`
	if string(encoded) != want {
		t.Fatalf("EncodeMessage() = %s, want %s", encoded, want)
	}
}

func TestEncodeMessageDeterministic(t *testing.T) {
	t.Parallel()

	msg := NewRequest(IntegerID(42), "workspace/executeCommand", jsontext.Value(`{"command":"x"}`))
	extra := jsonetto.NewObject[jsontext.Value]()
	for _, name := range []string{"zeta", "alpha", "middle"} {
		if err := extra.Set(name, jsontext.Value(`{"n":1}`)); err != nil {
			t.Fatalf("Extra.Set(%q) error = %v", name, err)
		}
	}
	msg.Extra = extra

	first, err := EncodeMessage(msg)
	if err != nil {
		t.Fatalf("EncodeMessage() error = %v", err)
	}
	want := `{"jsonrpc":"2.0","id":42,"method":"workspace/executeCommand","params":{"command":"x"},"zeta":{"n":1},"alpha":{"n":1},"middle":{"n":1}}`
	if string(first) != want {
		t.Fatalf("EncodeMessage() = %s, want %s", first, want)
	}
	for i := range 100 {
		again, encodeErr := EncodeMessage(msg)
		if encodeErr != nil {
			t.Fatalf("EncodeMessage() iteration %d error = %v", i, encodeErr)
		}
		if !bytes.Equal(first, again) {
			t.Fatalf("EncodeMessage() iteration %d = %s, want %s", i, again, first)
		}
	}
}

func TestDecodeMessageRejectsMalformedShapes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		wire string
		code ErrorCode
	}{
		{name: "malformed JSON", wire: `{"jsonrpc":"2.0"`, code: ParseError},
		{name: "empty input", wire: ``, code: ParseError},
		{name: "empty batch array", wire: `[]`, code: InvalidRequest},
		{name: "batch array", wire: `[{"jsonrpc":"2.0","id":1,"method":"m"}]`, code: InvalidRequest},
		{name: "scalar message", wire: `"hello"`, code: InvalidRequest},
		{name: "missing jsonrpc", wire: `{"id":1,"method":"m"}`, code: InvalidRequest},
		{name: "wrong jsonrpc number", wire: `{"jsonrpc":2.0,"id":1,"method":"m"}`, code: InvalidRequest},
		{name: "wrong jsonrpc version", wire: `{"jsonrpc":"1.0","id":1,"method":"m"}`, code: InvalidRequest},
		{name: "response both result and error", wire: `{"jsonrpc":"2.0","id":1,"result":1,"error":{"code":-32603,"message":"x"}}`, code: InvalidRequest},
		{name: "response neither result nor error", wire: `{"jsonrpc":"2.0","id":1}`, code: InvalidRequest},
		{name: "response missing id", wire: `{"jsonrpc":"2.0","result":1}`, code: InvalidRequest},
		{name: "response with params", wire: `{"jsonrpc":"2.0","id":1,"result":1,"params":{}}`, code: InvalidRequest},
		{name: "request null id", wire: `{"jsonrpc":"2.0","id":null,"method":"m"}`, code: InvalidRequest},
		{name: "request boolean id", wire: `{"jsonrpc":"2.0","id":true,"method":"m"}`, code: InvalidRequest},
		{name: "request object id", wire: `{"jsonrpc":"2.0","id":{},"method":"m"}`, code: InvalidRequest},
		{name: "request missing method", wire: `{"jsonrpc":"2.0","id":1}`, code: InvalidRequest},
		{name: "request non-string method", wire: `{"jsonrpc":"2.0","id":1,"method":2}`, code: InvalidRequest},
		{name: "request empty method", wire: `{"jsonrpc":"2.0","id":1,"method":""}`, code: InvalidRequest},
		{name: "request scalar params", wire: `{"jsonrpc":"2.0","id":1,"method":"m","params":1}`, code: InvalidRequest},
		{name: "request null params", wire: `{"jsonrpc":"2.0","id":1,"method":"m","params":null}`, code: InvalidRequest},
		{name: "method combined with result", wire: `{"jsonrpc":"2.0","id":1,"method":"m","result":1}`, code: InvalidRequest},
		{name: "error not object", wire: `{"jsonrpc":"2.0","id":1,"error":"bad"}`, code: InvalidRequest},
		{name: "error missing code", wire: `{"jsonrpc":"2.0","id":1,"error":{"message":"x"}}`, code: InvalidRequest},
		{name: "error fractional code", wire: `{"jsonrpc":"2.0","id":1,"error":{"code":-32600.5,"message":"x"}}`, code: InvalidRequest},
		{name: "error string code", wire: `{"jsonrpc":"2.0","id":1,"error":{"code":"-32600","message":"x"}}`, code: InvalidRequest},
		{name: "error missing message", wire: `{"jsonrpc":"2.0","id":1,"error":{"code":-32600}}`, code: InvalidRequest},
		{name: "error empty message", wire: `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":""}}`, code: InvalidRequest},
		{name: "error non-string message", wire: `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":1}}`, code: InvalidRequest},
		{name: "duplicate top-level member", wire: `{"jsonrpc":"2.0","id":1,"id":2,"method":"m"}`, code: ParseError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			msg, err := DecodeMessage([]byte(tc.wire))
			if err == nil {
				t.Fatalf("DecodeMessage() = %+v, want error", msg)
			}
			if msg != nil {
				t.Fatalf("DecodeMessage() message = %+v, want nil on error", msg)
			}
			rpcErr, ok := errors.AsType[*Error](err)
			if !ok {
				t.Fatalf("DecodeMessage() error type = %T, want *Error", err)
			}
			if rpcErr.Code != tc.code {
				t.Fatalf("error code = %d (%v), want %d", rpcErr.Code, rpcErr.Message, tc.code)
			}
			if rpcErr.Message == "" {
				t.Fatal("error message = empty, want description")
			}
		})
	}
}

func TestDecodeMessageRejectsTrailingContent(t *testing.T) {
	t.Parallel()

	_, err := DecodeMessage([]byte(`{"jsonrpc":"2.0","id":1,"method":"m"} {}`))
	if err == nil {
		t.Fatal("DecodeMessage() error = nil, want ParseError")
	}
	rpcErr, ok := errors.AsType[*Error](err)
	if !ok || rpcErr.Code != ParseError {
		t.Fatalf("DecodeMessage() error = %v, want ParseError", err)
	}
}

func TestEncodeMessageValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		msg  *Message
		name string
	}{
		{name: "nil message", msg: nil},
		{name: "unknown kind", msg: &Message{Method: "m"}},
		{name: "request zero id", msg: &Message{Kind: KindRequest, Method: "m"}},
		{name: "request null id", msg: &Message{Kind: KindRequest, ID: NullID(), Method: "m"}},
		{name: "request empty method", msg: &Message{Kind: KindRequest, ID: IntegerID(1)}},
		{name: "request scalar params", msg: &Message{Kind: KindRequest, ID: IntegerID(1), Method: "m", Params: jsontext.Value(`1`)}},
		{name: "request carrying result", msg: &Message{Kind: KindRequest, ID: IntegerID(1), Method: "m", Result: jsontext.Value(`1`)}},
		{name: "notification with id", msg: &Message{Kind: KindNotification, ID: IntegerID(1), Method: "m"}},
		{name: "notification empty method", msg: &Message{Kind: KindNotification}},
		{name: "response both result and error", msg: &Message{Kind: KindResponse, ID: IntegerID(1), Result: jsontext.Value(`1`), Error: NewError(InternalError, "x", nil)}},
		{name: "response neither result nor error", msg: &Message{Kind: KindResponse, ID: IntegerID(1)}},
		{name: "response invalid result", msg: &Message{Kind: KindResponse, ID: IntegerID(1), Result: jsontext.Value(`{`)}},
		{name: "error empty message", msg: NewErrorResponse(IntegerID(1), &Error{Code: InternalError})},
		{name: "error invalid data", msg: NewErrorResponse(IntegerID(1), NewError(InternalError, "x", jsontext.Value(`{`)))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := EncodeMessage(tc.msg); err == nil {
				t.Fatal("EncodeMessage() error = nil, want error")
			}
		})
	}

	conflicting := NewRequest(IntegerID(1), "m", nil)
	conflicting.Extra = jsonetto.NewObject[jsontext.Value]()
	if err := conflicting.Extra.Set("method", jsontext.Value(`"other"`)); err != nil {
		t.Fatalf("Extra.Set() error = %v", err)
	}
	if _, err := EncodeMessage(conflicting); err == nil {
		t.Fatal("EncodeMessage() with conflicting extra error = nil, want error")
	}
}

func TestConstructorsAndAccessors(t *testing.T) {
	t.Parallel()

	request := NewRequest(StringID("id-1"), "m", jsontext.Value(`{"a":1}`))
	if !request.IsRequest() || request.IsNotification() || request.IsResponse() {
		t.Fatal("request kind accessors mismatch")
	}
	idValue, idOK := request.ID.StringValue()
	if !idOK || idValue != "id-1" || !request.ID.IsString() || request.ID.IsNumber() {
		t.Fatal("StringID accessors mismatch")
	}
	encoded, err := EncodeMessage(request)
	if err != nil {
		t.Fatalf("EncodeMessage() error = %v", err)
	}
	if string(encoded) != `{"jsonrpc":"2.0","id":"id-1","method":"m","params":{"a":1}}` {
		t.Fatalf("EncodeMessage() = %s", encoded)
	}

	notification := NewNotification("m", nil)
	if !notification.IsNotification() || notification.IsRequest() || notification.IsResponse() {
		t.Fatal("notification kind accessors mismatch")
	}
	encoded, err = EncodeMessage(notification)
	if err != nil {
		t.Fatalf("EncodeMessage(notification) error = %v", err)
	}
	if string(encoded) != `{"jsonrpc":"2.0","method":"m"}` {
		t.Fatalf("EncodeMessage(notification) = %s", encoded)
	}

	response := NewResponse(IntegerID(5), nil)
	if !response.IsResponse() || response.IsRequest() || response.IsNotification() {
		t.Fatal("response kind accessors mismatch")
	}
	encoded, err = EncodeMessage(response)
	if err != nil {
		t.Fatalf("EncodeMessage(response) error = %v", err)
	}
	if string(encoded) != `{"jsonrpc":"2.0","id":5,"result":null}` {
		t.Fatalf("EncodeMessage(response) = %s", encoded)
	}

	errorResponse := NewErrorResponse(NullID(), NewError(InvalidParams, "bad params", jsontext.Value(`{"field":"x"}`)))
	encoded, err = EncodeMessage(errorResponse)
	if err != nil {
		t.Fatalf("EncodeMessage(error response) error = %v", err)
	}
	want := `{"jsonrpc":"2.0","id":null,"error":{"code":-32602,"message":"bad params","data":{"field":"x"}}}`
	if string(encoded) != want {
		t.Fatalf("EncodeMessage(error response) = %s, want %s", encoded, want)
	}

	zeroIDResponse := &Message{Kind: KindResponse, Result: jsontext.Value(`null`)}
	encoded, err = EncodeMessage(zeroIDResponse)
	if err != nil {
		t.Fatalf("EncodeMessage(zero id response) error = %v", err)
	}
	if string(encoded) != `{"jsonrpc":"2.0","id":null,"result":null}` {
		t.Fatalf("EncodeMessage(zero id response) = %s", encoded)
	}
}

func TestIDValues(t *testing.T) {
	t.Parallel()

	quoted := StringID("a\"b\n")
	if !bytes.Contains(quoted.Raw(), []byte(`\n`)) {
		t.Fatalf("StringID().Raw() = %s, want escaped newline", quoted.Raw())
	}
	decoded, ok := quoted.StringValue()
	if !ok || decoded != "a\"b\n" {
		t.Fatalf("StringValue() = %q, %v; want a\"b\\n, true", decoded, ok)
	}

	number, err := NumberID("1.50")
	if err != nil {
		t.Fatalf("NumberID() error = %v", err)
	}
	if string(number.Raw()) != "1.50" || !number.IsNumber() || number.IsString() {
		t.Fatalf("NumberID() = %s, want lexeme 1.50", number.Raw())
	}
	if number.Equal(IntegerID(15)) {
		t.Fatal("NumberID(\"1.50\") equals IntegerID(15), want raw lexeme inequality")
	}
	for _, invalid := range []string{"", " 1", "1 ", "abc", `"1"`, "1e"} {
		if _, nErr := NumberID(invalid); nErr == nil {
			t.Fatalf("NumberID(%q) error = nil, want error", invalid)
		}
	}

	if !NullID().IsNull() || !NullID().Equal(NullID()) {
		t.Fatal("NullID() not recognized as null")
	}
	if (ID{}).IsZero() != true || (ID{}).Raw() != nil {
		t.Fatal("zero ID mismatch")
	}

	for _, data := range []string{`"id"`, `12`, `1.5`, `null`} {
		parsed, parseErr := ParseID([]byte(data))
		if parseErr != nil {
			t.Fatalf("ParseID(%s) error = %v", data, parseErr)
		}
		if string(parsed.Raw()) != data {
			t.Fatalf("ParseID(%s).Raw() = %s", data, parsed.Raw())
		}
	}
	for _, data := range []string{``, `true`, `{}`, `[]`, `01`} {
		if _, parseErr := ParseID([]byte(data)); parseErr == nil {
			t.Fatalf("ParseID(%q) error = nil, want error", data)
		}
	}

	var roundTrip ID
	if decodeErr := json.Unmarshal([]byte(`1.500`), &roundTrip); decodeErr != nil {
		t.Fatalf("json.Unmarshal(ID) error = %v", decodeErr)
	}
	if string(roundTrip.Raw()) != "1.500" {
		t.Fatalf("json.Unmarshal(ID).Raw() = %s, want 1.500", roundTrip.Raw())
	}
	encoded, err := json.Marshal(roundTrip)
	if err != nil {
		t.Fatalf("json.Marshal(ID) error = %v", err)
	}
	if string(encoded) != "1.500" {
		t.Fatalf("json.Marshal(ID) = %s, want 1.500", encoded)
	}
	if _, err := json.Marshal(ID{}); err == nil {
		t.Fatal("json.Marshal(zero ID) error = nil, want error")
	}
	if err := json.Unmarshal([]byte(`true`), &roundTrip); err == nil {
		t.Fatal("json.Unmarshal(ID true) error = nil, want error")
	}
}

func TestErrorValues(t *testing.T) {
	t.Parallel()

	codes := []struct {
		code ErrorCode
		want int
	}{
		{ParseError, -32700},
		{InvalidRequest, -32600},
		{MethodNotFound, -32601},
		{InvalidParams, -32602},
		{InternalError, -32603},
		{ServerNotInitialized, -32002},
		{RequestFailed, -32803},
		{ServerCancelled, -32802},
		{ContentModified, -32801},
		{RequestCancelled, -32800},
	}
	for _, tc := range codes {
		if int(tc.code) != tc.want {
			t.Fatalf("code %v = %d, want %d", tc.code.String(), int(tc.code), tc.want)
		}
	}
	if !ApplicationErrorMin.IsApplication() || !ApplicationErrorMax.IsApplication() {
		t.Fatal("application range bounds not reported as application codes")
	}
	if (ApplicationErrorMin - 1).IsApplication() || (ApplicationErrorMax + 1).IsApplication() {
		t.Fatal("application range includes out-of-range codes")
	}
	for _, reserved := range []ErrorCode{ParseError, InvalidRequest, InternalError, RequestCancelled, ServerNotInitialized} {
		if reserved.IsApplication() {
			t.Fatalf("reserved code %d reported as application code", reserved)
		}
	}

	errValue := NewError(InvalidParams, "bad params", jsontext.Value(`{"field":"name"}`))
	if errValue.Error() != "bad params" {
		t.Fatalf("Error() = %q, want bad params", errValue.Error())
	}
	var nilError *Error
	if nilError.Error() != "" {
		t.Fatalf("nil Error() = %q, want empty", nilError.Error())
	}
	if (&Error{Code: InternalError}).Error() == "" {
		t.Fatal("Error() with empty message = empty, want fallback")
	}

	encoded, err := json.Marshal(errValue)
	if err != nil {
		t.Fatalf("json.Marshal(Error) error = %v", err)
	}
	want := `{"code":-32602,"message":"bad params","data":{"field":"name"}}`
	if string(encoded) != want {
		t.Fatalf("json.Marshal(Error) = %s, want %s", encoded, want)
	}
	var decoded Error
	if decodeErr := json.Unmarshal(encoded, &decoded); decodeErr != nil {
		t.Fatalf("json.Unmarshal(Error) error = %v", decodeErr)
	}
	if decoded.Code != errValue.Code || decoded.Message != errValue.Message || !jsonEqual(t, decoded.Data, errValue.Data) {
		t.Fatalf("decoded Error = %+v, want %+v", decoded, errValue)
	}

	withNullData := NewError(InternalError, "boom", jsontext.Value(`null`))
	encoded, err = json.Marshal(withNullData)
	if err != nil {
		t.Fatalf("json.Marshal(Error with null data) error = %v", err)
	}
	if !strings.Contains(string(encoded), `"data":null`) {
		t.Fatalf("json.Marshal(Error with null data) = %s, want data:null", encoded)
	}

	var invalid Error
	for _, data := range []string{`[]`, `{"code":1.5,"message":"x"}`, `{"code":1,"message":""}`, `{"code":1}`} {
		if err := json.Unmarshal([]byte(data), &invalid); err == nil {
			t.Fatalf("json.Unmarshal(Error %s) error = nil, want error", data)
		}
	}
	if _, err := json.Marshal(Error{}); err == nil {
		t.Fatal("json.Marshal(empty Error) error = nil, want error")
	}
	if _, err := json.Marshal(NewError(InternalError, "x", jsontext.Value(`{`))); err == nil {
		t.Fatal("json.Marshal(Error invalid data) error = nil, want error")
	}
}

func jsonEqual(t *testing.T, left, right []byte) bool {
	t.Helper()
	leftCanonical, err := jsonetto.Canonicalize(left)
	if err != nil {
		t.Fatalf("Canonicalize(left %s) error = %v", left, err)
	}
	rightCanonical, err := jsonetto.Canonicalize(right)
	if err != nil {
		t.Fatalf("Canonicalize(right %s) error = %v", right, err)
	}
	return bytes.Equal(leftCanonical, rightCanonical)
}
